package conda

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/joshyorko/rcc/common"
)

type dependencyRequest struct {
	name, constraint, provider string
	pypi                       bool
}

type dependencyComparison struct {
	name, constraint, provider string
	installed                  *dependency
	installedProvider          string
	status                     string
}

// The effective prefix identity already includes selected dev requirements and
// canonical provider ordering. A manifest fallback also supports old prefixes.
func comparisonEnvironment(goldenfile, manifest string) (*Environment, error) {
	identity := filepath.Join(filepath.Dir(goldenfile), "identity.yaml")
	if _, err := os.Stat(identity); err == nil {
		return ReadPackageCondaYaml(identity, false)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return ReadPackageCondaYaml(manifest, common.DevDependencies && strings.EqualFold(filepath.Base(manifest), "package.yaml"))
}

func dependencyRequests(env *Environment) []dependencyRequest {
	var requests []dependencyRequest
	push := func(raw, provider string, pypi bool) {
		dep := AsDependency(raw)
		if dep == nil || strings.HasPrefix(dep.Name, "-") {
			return
		}
		name := strings.ToLower(dep.Name)
		if pypi {
			name = providerPackageName(strings.SplitN(name, "[", 2)[0])
		}
		candidate := dependencyRequest{name, dep.Qualifier + dep.Versions, provider, pypi}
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
		for _, dep := range env.Conda {
			push(dep.Original, "micromamba", false)
		}
		for _, dep := range env.Pip {
			push(dep.Original, "pip", true)
		}
	}
	return requests
}

func sameRequestedPackage(a, b dependencyRequest) bool { return a.name == b.name && a.pypi == b.pypi }

func comparisonRows(env *Environment, gold dependencies, owners map[string]int) []dependencyComparison {
	requests := dependencyRequests(env)
	used := make(map[*dependency]bool)
	var rows []dependencyComparison
	installedProvider := func(dep *dependency) string {
		if env.ProviderPlan == nil {
			if dep.Origin == "pypi" {
				return "pip"
			}
			return "micromamba"
		}
		if dep.Origin != "pypi" {
			return env.ProviderPlan.Layers[0].Provider + "[0]"
		}
		if index, ok := owners[providerPackageName(dep.Name)]; ok && index >= 0 && index < len(env.ProviderPlan.Layers) {
			return fmt.Sprintf("%s[%d]", env.ProviderPlan.Layers[index].Provider, index)
		}
		return "unknown" // A request does not prove which installer supplied a package.
	}
	for _, request := range requests {
		row := dependencyComparison{name: request.name, constraint: request.constraint, provider: request.provider, status: "Missing"}
		for _, installed := range gold {
			name := strings.ToLower(installed.Name)
			if request.pypi {
				name = providerPackageName(name)
			}
			if name != request.name || !request.pypi && installed.Origin == "pypi" {
				continue
			}
			// Prefer the Python distribution listing, retaining the Conda inventory
			// fallback because golden-ee deduplicates matching names and versions.
			if row.installed == nil || installed.Origin == "pypi" {
				row.installed = installed
			}
		}
		if row.installed != nil {
			used[row.installed] = true
			row.installedProvider = installedProvider(row.installed)
			satisfied, known := diagnosticSatisfaction(request.constraint, row.installed.Version, request.pypi)
			row.status = "Unknown"
			if known {
				row.status = "Drifted"
				if satisfied {
					row.status = "Satisfied"
				}
			}
		}
		var interval diagnosticInterval
		for _, other := range requests {
			if sameRequestedPackage(request, other) {
				// Unsupported syntax cannot prove a conflict, but constraints we do
				// understand may independently prove that the intersection is empty.
				addition := interval
				if addDiagnosticConstraints(&addition, other.constraint, other.pypi) {
					interval = addition
				}
			}
		}
		if interval.empty() {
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
	owners := make(map[string]int)
	if env.ProviderPlan != nil {
		for index := range env.ProviderPlan.Layers {
			body, err := os.ReadFile(providerLayerInventoryPath(filepath.Dir(goldenfile), index))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			var names []string
			if err := json.Unmarshal(body, &names); err != nil {
				return err
			}
			for _, name := range names {
				name = providerPackageName(name)
				if previous, exists := owners[name]; exists && previous != index {
					return fmt.Errorf("multiple provider layers claim %q", name)
				}
				owners[name] = index
			}
		}
	}
	common.WaitLogs()
	tabbed := tabwriter.NewWriter(os.Stderr, 2, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tabbed, "Wanted\tConstraint\tProvider\t|\tAvailable\tVersion\tOrigin\tProvider\t|\tStatus"); err != nil {
		return err
	}
	for _, row := range comparisonRows(env, gold, owners) {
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
	if len(gold) == 0 {
		return fmt.Errorf("running against old environment, which does not have 'golden-ee.yaml' file")
	}
	return nil
}

func declaredDependenciesSatisfied(env *Environment, fixed dependencies) bool {
	for _, row := range comparisonRows(env, fixed, nil) {
		if row.provider != "" && row.status != "Satisfied" {
			return false
		}
	}
	return true
}

func (it *Environment) diagnoseProviderDependencies(target *common.DiagnosticStatus, production bool) {
	diagnose := target.Diagnose("Package providers")
	requests := dependencyRequests(it)
	seen := make(map[string]bool)
	for _, request := range requests {
		key := fmt.Sprintf("%t:%s", request.pypi, request.name)
		if !seen[key] {
			seen[key] = true
			var interval diagnosticInterval
			for _, other := range requests {
				if sameRequestedPackage(request, other) {
					candidate := interval
					if addDiagnosticConstraints(&candidate, other.constraint, other.pypi) {
						interval = candidate
					}
				}
			}
			if interval.empty() {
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
		// Ranges are supported installer input, while exact pins are still the
		// recommended production/cache policy. Do not reject accepted syntax.
		isExact := (strings.HasPrefix(request.constraint, "==") && !strings.Contains(request.constraint, "*")) ||
			(strings.HasPrefix(request.constraint, "=") && !strings.ContainsAny(request.constraint, ",*"))
		if request.constraint == "" || !isExact {
			notice := diagnose.Warning
			if production {
				notice = diagnose.Fail
			}
			notice(0, "", "Floating %s dependency %q should be bound to an exact version before production.", request.provider, dependency.Original)
		}
	}
}
