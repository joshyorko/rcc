package conda

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/joshyorko/rcc/common"
)

type dependencyRequest struct {
	name, constraint, provider   string
	pypi, skipped, unknownMarker bool
}

type dependencyComparison struct {
	name, constraint, provider string
	installed                  *dependency
	installedProvider          string
	status                     string
}

func comparisonEnvironment(goldenfile, manifest string) (*Environment, error) {
	identity := filepath.Join(filepath.Dir(goldenfile), "identity.yaml")
	isPackage := strings.EqualFold(filepath.Base(manifest), "package.yaml")
	dev := common.DevDependencies && isPackage
	recorded, err := os.ReadFile(identity)
	if os.IsNotExist(err) {
		return ReadPackageCondaYaml(manifest, dev)
	}
	if err != nil {
		return nil, err
	}
	if env, explicit, err := parseExplicitProviderEnvironment(recorded, false, false, false); explicit {
		return env, err
	}
	// Legacy blueprints discard duplicate constraints. Use the declarations
	// from the effective manifest only when it produces this exact blueprint.
	if source, err := os.ReadFile(manifest); err == nil {
		selections := []bool{dev}
		if isPackage {
			// The saved environment may have used a different --devdeps flag.
			selections = append(selections, !dev)
		}
		identityYaml := strings.TrimSpace(string(recorded))
		for _, includeDev := range selections {
			env, err := ReadPackageCondaYamlFromContents(source, manifest, includeDev)
			if err != nil || env.ProviderPlan != nil {
				continue
			}
			if blueprint, err := env.AsYaml(); err == nil && strings.TrimSpace(blueprint) == identityYaml {
				return env, nil
			}
		}
	}
	return CondaYamlFrom(recorded)
}

func dependencyRequests(env *Environment) []dependencyRequest {
	var requests []dependencyRequest
	push := func(raw, provider string, pypi bool) {
		spec := raw
		skipped := false
		unknownMarker := false
		if pypi {
			if head, marker, hasMarker := strings.Cut(raw, ";"); hasMarker {
				spec = strings.TrimSpace(head)
				applies, known := markerAppliesOnPlatform(marker, runtime.GOOS, runtime.GOARCH)
				if !known {
					unknownMarker = true
				} else if !applies {
					skipped = true
				}
			}
		}
		dep := AsDependency(spec)
		if dep == nil || strings.HasPrefix(dep.Name, "-") {
			return
		}
		name := strings.ToLower(dep.Name)
		if pypi {
			name = providerPackageName(strings.SplitN(name, "[", 2)[0])
		} else if _, pkg, qualified := strings.Cut(name, "::"); qualified {
			name = pkg
		}
		candidate := dependencyRequest{name, dep.Qualifier + dep.Versions, provider, pypi, skipped, unknownMarker}
		for _, seen := range requests {
			if seen == candidate {
				return
			}
		}
		requests = append(requests, candidate)
	}
	if env.ProviderPlan != nil {
		for i, layer := range env.ProviderPlan.Layers {
			for _, raw := range layer.Packages {
				push(raw, fmt.Sprintf("%s[%d]", layer.Provider, i), layer.Provider == "pip" || layer.Provider == "uv")
			}
		}
	} else {
		conda, pip := env.requestedConda(), env.requestedPip()
		condaProvider, pipProvider := legacyProviders(env)
		for _, dep := range conda {
			// The uv tool pin selects the installer; it is not a package.
			if env.IsUvNative() && dep.Match("uv") {
				continue
			}
			push(dep.Original, condaProvider, false)
		}
		for _, dep := range pip {
			push(dep.Original, pipProvider, true)
		}
	}
	return requests
}

func legacyProviders(env *Environment) (string, string) {
	if env.IsUvNative() {
		return "uv-runtime", "uv"
	}
	return "micromamba", "pip"
}

func sameRequestedPackage(a, b dependencyRequest) bool { return a.name == b.name && a.pypi == b.pypi }

// conflictingRequests reports whether the requests that apply on this
// platform for the same package admit no common version.
func conflictingRequests(requests []dependencyRequest, request dependencyRequest) bool {
	var interval diagnosticInterval
	for _, other := range requests {
		if !other.skipped && !other.unknownMarker && sameRequestedPackage(request, other) {
			addition := interval
			if addDiagnosticConstraints(&addition, other.constraint, other.pypi) {
				interval = addition
			}
		}
	}
	return interval.empty()
}

func comparisonRows(env *Environment, gold dependencies, owners map[string]int) []dependencyComparison {
	requests := dependencyRequests(env)
	used := make(map[*dependency]bool)
	var rows []dependencyComparison
	installedProvider := func(dep *dependency) string {
		if env.ProviderPlan == nil {
			condaProvider, pipProvider := legacyProviders(env)
			if dep.Origin == "pypi" {
				return pipProvider
			}
			return condaProvider
		}
		if dep.Origin != "pypi" {
			return env.ProviderPlan.Layers[0].Provider + "[0]"
		}
		if index, ok := owners[providerPackageName(dep.Name)]; ok && index >= 0 && index < len(env.ProviderPlan.Layers) {
			return fmt.Sprintf("%s[%d]", env.ProviderPlan.Layers[index].Provider, index)
		}
		return "unknown"
	}
	for _, request := range requests {
		if request.skipped {
			rows = append(rows, dependencyComparison{name: request.name, constraint: request.constraint, provider: request.provider, status: "Skipped"})
			continue
		}
		row := dependencyComparison{name: request.name, constraint: request.constraint, provider: request.provider, status: "Missing"}
		if request.unknownMarker {
			row.status = "Unknown"
		}
		unprovenCondaFallback := false
		for _, installed := range gold {
			name := strings.ToLower(installed.Name)
			if request.pypi {
				name = providerPackageName(name)
			}
			if name != request.name || !request.pypi && installed.Origin == "pypi" {
				continue
			}
			if request.pypi && installed.Origin != "pypi" {
				if owners != nil {
					if _, owned := owners[request.name]; !owned {
						continue
					}
				} else if row.installed == nil {
					row.installed = installed
					unprovenCondaFallback = true
					continue
				}
			}
			if row.installed == nil || installed.Origin == "pypi" {
				row.installed = installed
				unprovenCondaFallback = false
			}
		}
		if row.installed != nil {
			used[row.installed] = true
			if request.pypi && row.installed.Origin != "pypi" && owners != nil {
				if index, ok := owners[request.name]; ok && env.ProviderPlan != nil && index >= 0 && index < len(env.ProviderPlan.Layers) {
					row.installedProvider = fmt.Sprintf("%s[%d]", env.ProviderPlan.Layers[index].Provider, index)
				} else {
					row.installedProvider = installedProvider(row.installed)
				}
			} else {
				row.installedProvider = installedProvider(row.installed)
			}
			if unprovenCondaFallback || request.unknownMarker {
				row.status = "Unknown"
			} else {
				satisfied, known := diagnosticSatisfaction(request.constraint, row.installed.Version, request.pypi)
				row.status = "Unknown"
				if known {
					row.status = "Drifted"
					if satisfied {
						row.status = "Satisfied"
					}
				}
			}
		}
		if !request.unknownMarker && conflictingRequests(requests, request) {
			row.status = "Conflict"
		}
		rows = append(rows, row)
	}
	for _, installed := range gold {
		if !used[installed] {
			rows = append(rows, dependencyComparison{name: installed.Name, installed: installed, installedProvider: installedProvider(installed), status: "Transitive"})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].name != rows[j].name {
			return rows[i].name < rows[j].name
		}
		if rows[i].provider != rows[j].provider {
			return rows[i].provider < rows[j].provider
		}
		return rows[i].constraint < rows[j].constraint
	})
	return rows
}

func showRequestedDependencies(goldenfile string, env *Environment, gold dependencies) error {
	if len(gold) == 0 {
		return fmt.Errorf("running against old environment, which does not have 'golden-ee.yaml' file")
	}
	owners, err := loadProviderPyPIOwners(filepath.Dir(goldenfile), env)
	if err != nil {
		return err
	}
	rows := comparisonRows(env, gold, owners)
	if uvRuntimeMissingInventory(goldenfile, env, gold) {
		for i := range rows {
			if rows[i].name == "python" && !rows[i].installedOrEmpty() && rows[i].status == "Missing" {
				rows[i].status = "Unknown"
			}
		}
	}
	common.WaitLogs()
	tabbed := tabwriter.NewWriter(os.Stderr, 2, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tabbed, "Wanted\tConstraint\tProvider\t|\tAvailable\tVersion\tOrigin\tProvider\t|\tStatus"); err != nil {
		return err
	}
	for _, row := range rows {
		name, constraint, provider := row.name, row.constraint, row.provider
		if provider == "" {
			name, constraint, provider = "-", "-", "-"
		} else if constraint == "" {
			constraint = "any"
		}
		available, version, origin, owner := "-", "-", "-", "-"
		if row.installed != nil {
			available, version, origin, owner = row.installed.Name, row.installed.Version, row.installed.Origin, row.installedProvider
		}
		if _, err := fmt.Fprintf(tabbed, "%s\t%s\t%s\t|\t%s\t%s\t%s\t%s\t|\t%s\n", name, constraint, provider, available, version, origin, owner, row.status); err != nil {
			return err
		}
	}
	if err := tabbed.Flush(); err != nil {
		return err
	}
	return nil
}

func (it dependencyComparison) installedOrEmpty() bool {
	return it.installed != nil
}

func uvRuntimeMissingInventory(goldenfile string, env *Environment, gold dependencies) bool {
	isUVRuntime := env.IsUvNative() || (env.ProviderPlan != nil && len(env.ProviderPlan.Layers) > 0 && env.ProviderPlan.Layers[0].Provider == "uv-runtime")
	if !isUVRuntime {
		return false
	}
	if _, found := gold.Lookup("python", false); found {
		return false
	}
	_, hasPython := FindPython(filepath.Dir(goldenfile))
	return hasPython
}

func declaredDependenciesSatisfied(env *Environment, fixed dependencies) bool {
	prePRUVRuntime := env.IsUvNative() || (env.ProviderPlan != nil && len(env.ProviderPlan.Layers) > 0 && env.ProviderPlan.Layers[0].Provider == "uv-runtime")
	if prePRUVRuntime {
		_, hasPython := fixed.Lookup("python", false)
		prePRUVRuntime = !hasPython
	}
	for _, row := range comparisonRows(env, fixed, nil) {
		if prePRUVRuntime && row.name == "python" && row.status == "Missing" {
			continue
		}
		if row.provider != "" && (row.status == "Missing" || row.status == "Drifted" || row.status == "Conflict") {
			return false
		}
	}
	return true
}

func exactDiagnosticPin(request dependencyRequest) bool {
	constraint := request.constraint
	if constraint == "" || strings.ContainsAny(constraint, ",*") {
		return false
	}
	if strings.HasPrefix(constraint, "==") {
		return true
	}
	return strings.HasPrefix(request.provider, "uv-runtime") && strings.HasPrefix(constraint, "=")
}

func markerAppliesOnPlatform(marker, goos, goarch string) (bool, bool) {
	marker = strings.TrimSpace(marker)
	if marker == "" || strings.ContainsAny(marker, "()") {
		return true, false
	}
	orParts := strings.Split(marker, " or ")
	anyTrue := false
	for _, orPart := range orParts {
		andParts := strings.Split(orPart, " and ")
		allTrue := true
		for _, clause := range andParts {
			ok, known := evalSimplePlatformClause(clause, goos, goarch)
			if !known {
				return true, false
			}
			if !ok {
				allTrue = false
			}
		}
		if allTrue {
			anyTrue = true
		}
	}
	return anyTrue, true
}

func evalSimplePlatformClause(clause, goos, goarch string) (bool, bool) {
	clause = strings.TrimSpace(clause)
	op := "=="
	left, right, found := strings.Cut(clause, "==")
	if !found {
		op = "!="
		left, right, found = strings.Cut(clause, "!=")
	}
	if !found {
		return true, false
	}
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if len(right) < 2 || (right[0] != '"' && right[0] != '\'') || right[len(right)-1] != right[0] {
		return true, false
	}
	want := right[1 : len(right)-1]
	actual, ok := markerPlatformValue(left, goos, goarch)
	if !ok {
		return true, false
	}
	matched := actual == want
	if left == "platform_machine" {
		matched = strings.EqualFold(actual, want)
	}
	if op == "!=" {
		return !matched, true
	}
	return matched, true
}

func markerPlatformValue(variable, goos, goarch string) (string, bool) {
	switch variable {
	case "sys_platform":
		switch goos {
		case "windows":
			return "win32", true
		case "linux", "darwin":
			return goos, true
		}
	case "os_name":
		if goos == "windows" {
			return "nt", true
		}
		if goos == "linux" || goos == "darwin" {
			return "posix", true
		}
	case "platform_system":
		switch goos {
		case "windows":
			return "Windows", true
		case "linux":
			return "Linux", true
		case "darwin":
			return "Darwin", true
		}
	case "platform_machine":
		switch goarch {
		case "amd64":
			if goos == "windows" {
				return "AMD64", true
			}
			return "x86_64", true
		case "arm64":
			if goos == "darwin" {
				return "arm64", true
			}
			return "aarch64", true
		}
	}
	return "", false
}

func (it *Environment) diagnoseProviderDependencies(target *common.DiagnosticStatus, production bool) {
	diagnose := target.Diagnose("Package providers")
	requests := dependencyRequests(it)
	seen := make(map[string]bool)
	for _, request := range requests {
		key := fmt.Sprintf("%t:%s", request.pypi, request.name)
		if !seen[key] {
			seen[key] = true
			if conflictingRequests(requests, request) {
				diagnose.Fail(0, "", "Conflicting provider requirements for %q.", request.name)
			}
		}
		dependency := AsDependency(request.name + request.constraint)
		if dependency == nil {
			continue
		}
		if !dependency.IsCacheable() {
			diagnose.Warning(common.CategoryEnvironmentCache, "", "%s dependency %q is not publicly cacheable.", request.provider, dependency.Original)
		}
		if !exactDiagnosticPin(request) {
			notice := diagnose.Warning
			if production {
				notice = diagnose.Fail
			}
			notice(0, "", "Floating %s dependency %q should be bound to an exact version before production.", request.provider, dependency.Original)
		}
	}
}
