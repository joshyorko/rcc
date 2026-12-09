package conda

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/fail"
	"github.com/joshyorko/rcc/pathlib"
	"github.com/joshyorko/rcc/pretty"
	"github.com/joshyorko/rcc/shell"
	"gopkg.in/yaml.v2"
)

type dependency struct {
	Name    string `yaml:"name"    json:"name"`
	Version string `yaml:"version" json:"version"`
	Origin  string `yaml:"origin"  json:"channel"`
}

func (it *dependency) AsKey() string {
	return fmt.Sprintf("%-50s  %-20s", it.Name, it.Origin)
}

type dependencies []*dependency

func (it dependencies) sorted() dependencies {
	sort.SliceStable(it, func(left, right int) bool {
		lefty := strings.ToLower(it[left].Name)
		righty := strings.ToLower(it[right].Name)
		if lefty == righty {
			return it[left].Origin < it[right].Origin
		}
		return lefty < righty
	})
	return it
}

func (it dependencies) WarnVulnerability(url, severity, name string, versions ...string) {
	found, ok := it.Lookup(name, false)
	if !ok {
		found, ok = it.Lookup(name, true)
	}
	if !ok {
		return
	}
	for _, version := range versions {
		if found.Version == version {
			pretty.Highlight("Dependency with %s severity vulnerability detected: %s %s. For more information see %s", severity, name, found.Version, url)
		}
	}
}

func (it dependencies) Lookup(name string, pypi bool) (*dependency, bool) {
	for _, entry := range it {
		if pypi && entry.Origin != "pypi" {
			continue
		}
		if !pypi && entry.Origin == "pypi" {
			continue
		}
		if entry.Name == name {
			return entry, true
		}
	}
	return nil, false
}

// parseDependencies accepts legacy package arrays and micromamba's wrapped listing.
func parseDependencies(origin string, output []byte) (dependencies, error) {
	result := make(dependencies, 0, 100)
	if origin == "mamba" && bytes.HasPrefix(bytes.TrimSpace(output), []byte("{")) {
		var listing struct {
			Packages *dependencies `json:"packages"`
		}
		if err := json.Unmarshal(output, &listing); err != nil {
			return nil, err
		}
		if listing.Packages == nil {
			return nil, fmt.Errorf("micromamba list JSON is missing a packages array")
		}
		result = *listing.Packages
	} else {
		if err := json.Unmarshal(output, &result); err != nil {
			return nil, err
		}
	}
	if len(origin) == 0 {
		return result, nil
	}
	for _, here := range result {
		if len(here.Origin) == 0 {
			here.Origin = origin
		}
	}
	return result, nil
}

func listDependencies(context, targetFolder string, command ...string) (_ dependencies, err error) {
	defer fail.Around(&err)

	task, err := livePrepare(targetFolder, command...)
	fail.On(err != nil, "%v", err)
	out, _, err := task.CaptureOutput()
	fail.On(err != nil, "%v", err)
	return parseDependencies(context, []byte(out))
}

func fillDependencies(context, targetFolder string, seen map[string]string, collector dependencies, command ...string) (_ dependencies, err error) {
	defer fail.Around(&err)

	listing, err := listDependencies(context, targetFolder, command...)
	fail.On(err != nil, "%v", err)
	for _, entry := range listing {
		found, ok := seen[strings.ToLower(entry.Name)]
		if ok && found == entry.Version {
			continue
		}
		collector = append(collector, entry)
		seen[strings.ToLower(entry.Name)] = entry.Version
	}
	return collector, nil
}

func providerLayerInventoryPath(prefix string, layer int) string {
	return filepath.Join(prefix, fmt.Sprintf("rcc-provider-pypi-layer-%d.json", layer))
}

// Record the installer that added each distribution before publishing its layer.
// Exclusive creation protects files already supplied by a package.
func recordPyPILayer(prefix string, index int, names []string) error {
	f, err := os.OpenFile(providerLayerInventoryPath(prefix, index), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(names)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (it *Environment) FreezeInstalledDependencies(prefix string, fixed dependencies) (*Environment, error) {
	owners, err := loadProviderPyPIOwners(prefix, it)
	if err != nil {
		return nil, err
	}
	frozen := it.freezeDependencies(fixed, owners)
	return frozen, frozen.freezeError
}

// loadProviderPyPIOwners maps each recorded Python distribution to the provider
// layer that installed it. A nil map means no per-layer provenance exists.
func loadProviderPyPIOwners(prefix string, env *Environment) (map[string]int, error) {
	if env == nil || env.ProviderPlan == nil {
		return nil, nil
	}
	var owners map[string]int
	hasOwnerRecord := false
	for index := range env.ProviderPlan.Layers {
		body, err := os.ReadFile(providerLayerInventoryPath(prefix, index))
		if os.IsNotExist(err) && !hasOwnerRecord {
			continue // Older prefixes have no per-layer provenance.
		}
		if err != nil {
			return nil, err
		}
		var names []string
		if err := json.Unmarshal(body, &names); err != nil {
			return nil, err
		}
		if owners == nil {
			owners = make(map[string]int)
		}
		hasOwnerRecord = hasOwnerRecord || index == 0
		for _, name := range names {
			name = providerPackageName(name)
			if previous, exists := owners[name]; exists && previous != index {
				return nil, fmt.Errorf("multiple provider layers claim %q", name)
			}
			owners[name] = index
		}
	}
	return owners, nil
}

func GoldenMasterFilename(targetFolder string) string {
	return filepath.Join(targetFolder, "golden-ee.yaml")
}

func goldenMaster(targetFolder string, pipUsed bool) (err error) {
	return goldenMasterWithMicromamba(targetFolder, pipUsed, BinMicromamba())
}

func goldenMasterWithMicromamba(targetFolder string, pipUsed bool, micromamba string) error {
	return goldenMasterWithCondaCommand(targetFolder, pipUsed, micromamba, "list", "--json")
}
func goldenMasterWithCondaCommand(targetFolder string, pipUsed bool, command ...string) (err error) {
	return goldenMasterWithCondaAndUV(targetFolder, pipUsed, "", "", command...)
}

func goldenMasterWithCondaAndUV(targetFolder string, pipUsed bool, uv, python string, command ...string) (err error) {
	return goldenMasterWithOwners(targetFolder, pipUsed, uv, python, nil, command...)
}

// goldenMasterWithOwners keeps a Python distribution that shares a Conda
// package's name and version when a Python provider layer recorded it.
func goldenMasterWithOwners(targetFolder string, pipUsed bool, uv, python string, env *Environment, command ...string) (err error) {
	defer fail.Around(&err)

	owners, err := loadProviderPyPIOwners(targetFolder, env)
	fail.On(err != nil, "Failed to load provider layer records, reason: %v", err)
	seen := make(map[string]string)
	collector := make(dependencies, 0, 100)
	collector, err = fillDependencies("mamba", targetFolder, seen, collector, command...)
	fail.On(err != nil, "Failed to list Conda dependencies, reason: %v", err)
	var listing dependencies
	if uv != "" {
		environment := uvCommandEnvironment(CondaExecutionEnvironment(targetFolder, nil, true), "UV_PYTHON_DOWNLOADS=never")
		task := shell.New(environment, ".", uvPipListCommand(uv, python, targetFolder)...)
		out, _, captureErr := task.CaptureOutput()
		fail.On(captureErr != nil, "Failed to list uv dependencies, reason: %v", captureErr)
		listing, err = parseDependencies("pypi", []byte(out))
		fail.On(err != nil, "Failed to parse uv dependencies, reason: %v", err)
	} else if pipUsed {
		listing, err = listDependencies("pypi", targetFolder, "pip", "list", "--isolated", "--local", "--format", "json")
		fail.On(err != nil, "Failed to list pip dependencies, reason: %v", err)
	}
	for _, entry := range listing {
		key := strings.ToLower(entry.Name)
		if seen[key] != entry.Version || owners[providerPackageName(entry.Name)] > 0 {
			collector = append(collector, entry)
			seen[key] = entry.Version
		}
	}
	body, err := yaml.Marshal(collector.sorted())
	fail.On(err != nil, "Failed to make yaml, reason: %v", err)
	goldenfile := GoldenMasterFilename(targetFolder)
	common.Debug("%sGolden EE file at: %v%s", pretty.Yellow, goldenfile, pretty.Reset)
	return pathlib.WriteFile(goldenfile, body, 0644)
}

func goldenMasterUvNative(targetFolder, uvBinary, python string) (err error) {
	defer fail.Around(&err)

	seen := make(map[string]string)
	collector := make(dependencies, 0, 100)
	command := uvPipListCommand(uvBinary, python, targetFolder)
	environment := uvCommandEnvironment(
		CondaExecutionEnvironment(targetFolder, nil, true),
		"UV_PYTHON_DOWNLOADS=never",
	)
	runtimeVersion, _, probeErr := shell.New(environment, ".", python, "-I", "-c", "import platform; print(platform.python_version())").CaptureOutput()
	fail.On(probeErr != nil, "Failed to inspect uv-native Python runtime, reason: %v", probeErr)
	runtimeVersion = strings.TrimSpace(runtimeVersion)
	fail.On(runtimeVersion == "", "Empty uv-native Python runtime version")
	collector = append(collector, &dependency{Name: "python", Version: runtimeVersion, Origin: "uv-runtime"})
	seen["python"] = runtimeVersion
	task := shell.New(environment, ".", command...)
	out, _, err := task.CaptureOutput()
	fail.On(err != nil, "Failed to list uv-native dependencies, reason: %v", err)
	listing, err := parseDependencies("pypi", []byte(out))
	fail.On(err != nil, "Failed to parse uv-native dependencies, reason: %v", err)
	for _, entry := range listing {
		found, ok := seen[strings.ToLower(entry.Name)]
		if ok && found == entry.Version {
			continue
		}
		collector = append(collector, entry)
		seen[strings.ToLower(entry.Name)] = entry.Version
	}
	body, err := yaml.Marshal(collector.sorted())
	fail.On(err != nil, "Failed to make yaml, reason: %v", err)
	goldenfile := GoldenMasterFilename(targetFolder)
	common.Debug("%sGolden EE (uv-native) file at: %v%s", pretty.Yellow, goldenfile, pretty.Reset)
	return pathlib.WriteFile(goldenfile, body, 0644)
}

func loadWantedSnapshot(filename string) (dependencies, bool) {
	body, err := os.ReadFile(filename)
	if err != nil {
		return dependencies{}, false
	}
	result := make(dependencies, 0, 100)
	if err := yaml.Unmarshal(body, &result); err != nil {
		return dependencies{}, false
	}
	return result.sorted(), true
}

func LoadWantedDependencies(filename string) dependencies {
	result, _ := loadWantedSnapshot(filename)
	return result
}

func SideBySideViewOfDependencies(goldenfile, wantedfile string, manifest ...string) (err error) {
	defer fail.Around(&err)

	gold := LoadWantedDependencies(goldenfile)
	want, isSnapshot := loadWantedSnapshot(wantedfile)
	if len(want) == 0 && !isSnapshot {
		requested := wantedfile
		if len(manifest) > 0 {
			requested = manifest[0]
		}
		if _, identityErr := os.Stat(filepath.Join(filepath.Dir(goldenfile), "identity.yaml")); identityErr == nil || pathlib.IsFile(requested) {
			env, loadErr := comparisonEnvironment(goldenfile, requested)
			if loadErr != nil {
				return loadErr
			}
			return showRequestedDependencies(goldenfile, env, gold)
		}
	}

	if len(gold) == 0 && len(want) == 0 {
		return fmt.Errorf("Running against old environment, and no dependencies.yaml.")
	}

	diffmap := make(map[string][2]int)
	injectDiffmap(diffmap, want, 0)
	injectDiffmap(diffmap, gold, 1)
	keyset := make([]string, 0, len(diffmap))
	for key := range diffmap {
		keyset = append(keyset, key)
	}
	sort.Strings(keyset)

	common.WaitLogs()
	hasgold := false
	unknown := fmt.Sprintf("%sUnknown%s", pretty.Grey, pretty.Reset)
	same := fmt.Sprintf("%sSame%s", pretty.Cyan, pretty.Reset)
	drifted := fmt.Sprintf("%sDrifted%s", pretty.Yellow, pretty.Reset)
	missing := fmt.Sprintf("%sN/A%s", pretty.Grey, pretty.Reset)
	tabbed := tabwriter.NewWriter(os.Stderr, 2, 4, 2, ' ', 0)
	tabbed.Write([]byte("Wanted\tVersion\tOrigin\t|\tNo.\t|\tAvailable\tVersion\tOrigin\t|\tStatus\n"))
	tabbed.Write([]byte("------\t-------\t------\t+\t---\t+\t---------\t-------\t------\t+\t------\n"))
	for at, key := range keyset {
		left, right, status := "-\t-\t-\t", "\t-\t-\t-", unknown
		sides := diffmap[key]
		if sides[0] < 0 || sides[1] < 0 {
			status = missing
		} else {
			left, right := want[sides[0]], gold[sides[1]]
			if left.Version == right.Version {
				status = same
			} else {
				status = drifted
			}
		}
		if sides[0] > -1 {
			entry := want[sides[0]]
			left = fmt.Sprintf("%s\t%s\t%s\t", entry.Name, entry.Version, entry.Origin)
		}
		if sides[1] > -1 {
			entry := gold[sides[1]]
			right = fmt.Sprintf("\t%s\t%s\t%s", entry.Name, entry.Version, entry.Origin)
			hasgold = true
		}
		data := fmt.Sprintf("%s|\t%3d\t|%s\t|\t%s\n", left, at+1, right, status)
		tabbed.Write([]byte(data))
	}
	tabbed.Write([]byte("------\t-------\t------\t+\t---\t+\t---------\t-------\t------\t+\t------\n"))
	tabbed.Write([]byte("Wanted\tVersion\tOrigin\t|\tNo.\t|\tAvailable\tVersion\tOrigin\t|\tStatus\n"))
	tabbed.Write([]byte("\n"))
	tabbed.Flush()
	if !hasgold {
		return fmt.Errorf("Running against old environment, which does not have 'golden-ee.yaml' file.")
	}
	return nil
}

func injectDiffmap(diffmap map[string][2]int, deps dependencies, side int) {
	for at, entry := range deps {
		key := entry.AsKey()
		found, ok := diffmap[key]
		if !ok {
			found = [2]int{-1, -1}
		}
		found[side] = at
		diffmap[key] = found
	}
}
