package conda

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/pathlib"

	"gopkg.in/yaml.v2"
)

const (
	useFeatureTruststore = `--use-feature=truststore`
	alternative          = `|`
	reject_chars         = `(?:[][(){}%/:,;@*<=>!]+)`
	and_or               = `\b(?:or|and)\b`
	dash_start           = `^-+`
	uncacheableForm      = reject_chars + alternative + and_or + alternative + dash_start
)

var (
	dependencyPattern  = regexp.MustCompile("^([^<=~!> ]+)\\s*(?:([<=~!>]*)\\s*(\\S+.*?))?$")
	uncacheablePattern = regexp.MustCompile(uncacheableForm)
)

type internalEnvironment struct {
	Name         string        `yaml:"name,omitempty"`
	Channels     []string      `yaml:"channels"`
	Dependencies []interface{} `yaml:"dependencies"`
	Prefix       string        `yaml:"prefix,omitempty"`
	PostInstall  []string      `yaml:"rccPostInstall,omitempty"`
}

type Environment struct {
	Name         string
	Prefix       string
	Channels     []string
	Conda        []*Dependency
	Pip          []*Dependency
	PostInstall  []string
	ProviderPlan *ProviderPlan
	freezeError  error
	// declared keeps legacy requests that normalization may drop, so
	// diagnostics can report conflicts without changing legacy identity.
	declaredConda []*Dependency
	declaredPip   []*Dependency
}

// ProviderPlan is the canonical ordered package installation plan. A nil plan
// preserves the historical implicit micromamba/pip behavior.
type ProviderPlan struct {
	Layers []ProviderLayer
}

type ProviderLayer struct {
	Policy        string
	ToolLock      *UVToolLock
	NativeToolPin *NativeToolPin
	Provider      string
	Version       string
	Channels      []string
	Packages      []string
}

type Dependency struct {
	Original  string
	Name      string
	Qualifier string
	Versions  string
}

func AsDependency(value string) *Dependency {
	trimmed := strings.TrimSpace(value)
	parts := dependencyPattern.FindStringSubmatch(trimmed)
	if len(parts) != 4 {
		return nil
	}
	return &Dependency{
		Original:  parts[0],
		Name:      parts[1],
		Qualifier: parts[2],
		Versions:  parts[3],
	}
}

func IsSpecialCacheable(name, version string) bool {
	flat := fmt.Sprintf("%s=%s", strings.TrimSpace(name), strings.TrimSpace(version))
	return strings.EqualFold(flat, useFeatureTruststore)
}

func IsCacheable(text string) bool {
	flat := strings.TrimSpace(text)
	return !uncacheablePattern.MatchString(flat)
}

func (it *Dependency) Representation() string {
	parts := strings.SplitN(strings.ToLower(it.Name), "[", 2)
	return parts[0]
}

func (it *Dependency) IsCacheable() bool {
	if IsSpecialCacheable(it.Name, it.Versions) {
		return true
	}
	if !it.IsExact() {
		return false
	}
	if !IsCacheable(it.Name) {
		return false
	}
	if !IsCacheable(it.Versions) {
		return false
	}
	return true
}

func (it *Dependency) Match(name string) bool {
	return strings.EqualFold(name, it.Name)
}

func (it *Dependency) IsExact() bool {
	return len(it.Qualifier)+len(it.Versions) > 0
}

func (it *Dependency) SameAs(right *Dependency) bool {
	return !strings.HasPrefix(it.Name, "-") && it.Name == right.Name
}

func (it *Dependency) ExactlySame(right *Dependency) bool {
	return it.Name == right.Name && it.Qualifier == right.Qualifier && it.Versions == right.Versions
}

func (it *Dependency) ChooseSpecific(right *Dependency) (*Dependency, error) {
	if !it.SameAs(right) {
		return nil, fmt.Errorf("Not same component: %v vs. %v", it.Name, right.Name)
	}
	if it.IsExact() && !right.IsExact() {
		return it, nil
	}
	if !it.IsExact() && right.IsExact() {
		return right, nil
	}
	if it.ExactlySame(right) {
		return it, nil
	}
	return nil, fmt.Errorf("Wont choose between dependencies: %v vs. %v", it.Original, right.Original)
}

func (it *Dependency) Index(others []*Dependency) int {
	for index, other := range others {
		if it.SameAs(other) {
			return index
		}
	}
	return -1
}

func (it *internalEnvironment) AsEnvironment() *Environment {
	result := &Environment{
		Name:        it.Name,
		Prefix:      it.Prefix,
		PostInstall: []string{},
	}
	seenScripts := make(map[string]bool)
	result.PostInstall = addItem(seenScripts, it.PostInstall, result.PostInstall)
	channel, ok := LocalChannel()
	if ok {
		pushChannels(result, []string{channel})
		common.Debug("Using local conda channel from: %v", channel)
	}
	pushChannels(result, it.Channels)
	result.pushLegacy(it.condaDependencies(), it.pipDependencies())
	_ = result.pipPromote()
	return result
}

// pushLegacy preserves historical normalization: a contradictory request
// stops that list instead of failing the load.
func (it *Environment) pushLegacy(conda, pip []*Dependency) {
	it.declaredConda = append(it.declaredConda, conda...)
	it.declaredPip = append(it.declaredPip, pip...)
	_ = pushConda(it, conda)
	_ = pushPip(it, pip)
}

func (it *Environment) requestedConda() []*Dependency {
	if it.declaredConda != nil || it.declaredPip != nil {
		return it.declaredConda
	}
	return it.Conda
}

func (it *Environment) requestedPip() []*Dependency {
	if it.declaredConda != nil || it.declaredPip != nil {
		return it.declaredPip
	}
	return it.Pip
}

func remove(index int, target []*Dependency) []*Dependency {
	return append(target[:index], target[index+1:]...)
}

func SummonEnvironment(filename string, devDependencies bool) *Environment {
	if pathlib.IsFile(filename) {
		result, err := ReadPackageCondaYaml(filename, devDependencies)
		if err == nil {
			return result
		}
	}
	return &Environment{
		Channels: []string{"conda-forge"},
		Conda:    []*Dependency{},
		Pip:      []*Dependency{},
	}
}

func (it *Environment) HasCondaDependency(name string) bool {
	for _, dependency := range it.Conda {
		if dependency.Match(name) {
			return true
		}
	}
	return false
}

func (it *Environment) CondaDependencyVersion(name string) string {
	for _, dependency := range it.Conda {
		if dependency.Match(name) {
			return dependency.Versions
		}
	}
	return ""
}

func (it *Environment) IsUvNative() bool {
	return len(it.Channels) == 0 &&
		it.HasCondaDependency("python") &&
		it.HasCondaDependency("uv")
}

func (it *Environment) ValidateUvNative() error {
	pythonVersion := it.CondaDependencyVersion("python")
	if len(pythonVersion) == 0 {
		return fmt.Errorf("uv-native mode requires an exact python version (e.g., python=3.10.12), but no version was specified")
	}
	uvVersion := it.CondaDependencyVersion("uv")
	if len(uvVersion) == 0 {
		return fmt.Errorf("uv-native mode requires an exact uv version (e.g., uv=0.5.1), but no version was specified")
	}
	for _, dependency := range it.Conda {
		if !dependency.Match("python") && !dependency.Match("uv") {
			return fmt.Errorf("uv-native mode (no channels) only supports python and uv as conda dependencies, but found %q -- add channels: [conda-forge] if you need conda packages", dependency.Original)
		}
	}
	return nil
}

func (it *Environment) IsCacheable() bool {
	if it.ProviderPlan != nil {
		return false
	}
	for _, dependency := range it.Conda {
		if !dependency.IsCacheable() {
			return false
		}
	}
	for _, dependency := range it.Pip {
		if !dependency.IsCacheable() {
			return false
		}
	}
	return true
}

func (it *Environment) FreezeDependencies(fixed dependencies) *Environment {
	return it.freezeDependencies(fixed, nil)
}

func (it *Environment) freezeDependencies(fixed dependencies, owners map[string]int) *Environment {
	result := &Environment{
		Name:         it.Name,
		Prefix:       it.Prefix,
		Channels:     it.Channels,
		Conda:        []*Dependency{},
		Pip:          []*Dependency{},
		PostInstall:  it.PostInstall,
		ProviderPlan: it.ProviderPlan,
	}
	if it.ProviderPlan != nil {
		result.ProviderPlan, _ = freezeProviderPlan(it.ProviderPlan, fixed)
		result.freezeError = addProviderInventory(result.ProviderPlan, fixed, owners)
		return result
	}
	used := make(map[string]bool)
	for _, dependency := range fixed {
		if dependency.Origin == "pypi" {
			continue
		}
		if used[dependency.Name] {
			continue
		}
		used[dependency.Name] = true
		result.Conda = append(result.Conda, &Dependency{
			Original:  fmt.Sprintf("%s=%s", dependency.Name, dependency.Version),
			Name:      dependency.Name,
			Qualifier: "=",
			Versions:  dependency.Version,
		})
	}
	for _, dependency := range fixed {
		if dependency.Origin != "pypi" {
			continue
		}
		if used[dependency.Name] {
			continue
		}
		used[dependency.Name] = true
		result.Pip = append(result.Pip, &Dependency{
			Original:  fmt.Sprintf("%s==%s", dependency.Name, dependency.Version),
			Name:      dependency.Name,
			Qualifier: "==",
			Versions:  dependency.Version,
		})
	}
	return result
}

// addProviderInventory is only used for the installed listing. FromDependencies
// checks requested packages and must not turn its input into an install plan.
func addProviderInventory(plan *ProviderPlan, fixed dependencies, owners map[string]int) error {
	if len(plan.Layers) == 0 {
		return fmt.Errorf("cannot freeze inventory without a provider owner")
	}
	condaNames := map[string]bool{}
	pypiNames := map[string]bool{}
	singlePyPI := -1
	pypiCount := 0
	for i, layer := range plan.Layers {
		pypi := layer.Provider == "pip" || layer.Provider == "uv"
		if pypi {
			singlePyPI = i
			pypiCount++
		}
		for _, pkg := range layer.Packages {
			if dep := AsDependency(pkg); dep != nil {
				if pypi {
					pypiNames[providerPackageName(dep.Name)] = true
				} else {
					condaNames[strings.ToLower(dep.Name)] = true
				}
			}
		}
	}
	for _, dep := range fixed {
		if dep.Origin == "pypi" {
			continue
		}
		name := strings.ToLower(dep.Name)
		if owners == nil || owners[providerPackageName(name)] == 0 {
			pypiNames[providerPackageName(name)] = true
		}
		if condaNames[name] {
			continue
		}
		if plan.Layers[0].Provider == "uv-runtime" {
			return fmt.Errorf("cannot freeze conda package %q in uv-runtime", dep.Name)
		}
		plan.Layers[0].Packages = append(plan.Layers[0].Packages, dep.Name+"="+dep.Version)
		condaNames[name] = true
	}
	for _, dep := range fixed {
		if dep.Origin != "pypi" {
			continue
		}
		name := providerPackageName(dep.Name)
		if pypiNames[name] {
			continue
		}
		index, recorded := owners[name]
		if recorded && index == 0 {
			continue // Recreated by the pinned runtime or the owning Conda package.
		}
		if !recorded {
			if owners != nil || pypiCount != 1 {
				return fmt.Errorf("cannot identify the installing layer for PyPI package %q", dep.Name)
			}
			index = singlePyPI
		}
		plan.Layers[index].Packages = append(plan.Layers[index].Packages, dep.Name+"=="+dep.Version)
		pypiNames[name] = true
	}
	return nil
}

func (it *Environment) FromDependencies(fixed dependencies) (*Environment, bool) {
	result := &Environment{
		Name:         it.Name,
		Prefix:       it.Prefix,
		Channels:     it.Channels,
		Conda:        []*Dependency{},
		Pip:          []*Dependency{},
		PostInstall:  it.PostInstall,
		ProviderPlan: it.ProviderPlan,
	}
	if it.ProviderPlan != nil {
		var same bool
		result.ProviderPlan, same = freezeProviderPlan(it.ProviderPlan, fixed)
		return result, same && declaredDependenciesSatisfied(it, fixed)
	}
	same := true
	for _, dependency := range it.Conda {
		found, ok := fixed.Lookup(dependency.Name, false)
		if !ok {
			result.Conda = append(result.Conda, dependency)
			same = false
			common.Debug("Could not fix version for dependency %q from conda.", dependency.Name)
			continue
		}
		result.Conda = append(result.Conda, &Dependency{
			Original:  fmt.Sprintf("%s=%s", dependency.Name, found.Version),
			Name:      dependency.Name,
			Qualifier: "=",
			Versions:  found.Version,
		})
	}
	for _, dependency := range it.Pip {
		found, ok := fixed.Lookup(dependency.Name, true)
		if !ok {
			result.Conda = append(result.Pip, dependency)
			same = false
			common.Debug("Could not fix version for dependency %q from pypi.", dependency.Name)
			continue
		}
		result.Pip = append(result.Pip, &Dependency{
			Original:  fmt.Sprintf("%s==%s", dependency.Name, found.Version),
			Name:      dependency.Name,
			Qualifier: "==",
			Versions:  found.Version,
		})
	}
	return result, same && declaredDependenciesSatisfied(it, fixed)
}

func freezeProviderPlan(plan *ProviderPlan, fixed dependencies) (*ProviderPlan, bool) {
	result := &ProviderPlan{Layers: make([]ProviderLayer, len(plan.Layers))}
	pypiVersions := make(map[string]string)
	for _, installed := range fixed {
		if installed.Origin == "pypi" {
			pypiVersions[providerPackageName(installed.Name)] = installed.Version
		}
	}
	same := true
	for i, layer := range plan.Layers {
		result.Layers[i] = layer
		// Resolution policy is internal cache identity, not user-authored
		// environment configuration. Frozen output must resolve it again.
		result.Layers[i].Policy = ""
		result.Layers[i].Packages = append([]string(nil), layer.Packages...)
		pypi := layer.Provider == "pip" || layer.Provider == "uv"
		for j, pkg := range layer.Packages {
			dep := AsDependency(pkg)
			if dep == nil {
				same = false
				continue
			}
			version := ""
			separator := "="
			if layer.Provider == "uv-runtime" && providerPackageName(dep.Name) == "python" {
				version = dep.Versions
			} else if pypi {
				version = pypiVersions[providerPackageName(dep.Name)]
				separator = "=="
			} else {
				for _, found := range fixed {
					if found.Origin != "pypi" && strings.EqualFold(found.Name, dep.Name) {
						version = found.Version
						break
					}
				}
			}
			if version == "" {
				same = false
				continue
			}
			result.Layers[i].Packages[j] = dep.Name + separator + version
		}
	}
	return result, same
}

func (it *Environment) pipPromote() error {
	removed := make([]int, 0, len(it.Pip))

	for pindex, pip := range it.Pip {
		for cindex, conda := range it.Conda {
			if pip.SameAs(conda) {
				removed = append(removed, pindex)
				chosen, err := conda.ChooseSpecific(pip)
				if err != nil {
					return err
				}
				it.Conda[cindex] = chosen
			}
		}
	}

	for index, value := range removed {
		it.Pip = remove(value-index, it.Pip)
	}

	return nil
}

func (it *internalEnvironment) pipDependencies() []*Dependency {
	result := make([]*Dependency, 0, len(it.Dependencies))
	for _, item := range it.Dependencies {
		group, ok := item.(map[interface{}]interface{})
		if !ok {
			continue
		}
		for key, value := range group {
			if key != "pip" {
				continue
			}
			result = pipContent(result, value)
		}
	}
	return result
}

func (it *internalEnvironment) condaDependencies() []*Dependency {
	result := make([]*Dependency, 0, len(it.Dependencies))
	for _, item := range it.Dependencies {
		value, ok := item.(string)
		if !ok {
			continue
		}
		dependency := AsDependency(value)
		if dependency != nil {
			result = append(result, dependency)
		}
	}
	return result
}

func addItem(seen map[string]bool, source, target []string) []string {
	for _, item := range source {
		found := seen[item]
		if !found {
			seen[item] = true
			target = append(target, item)
		}
	}
	return target
}

func pushChannels(target *Environment, channels []string) {
	for _, channel := range channels {
		target.PushChannel(channel)
	}
}

func pushConda(target *Environment, dependencies []*Dependency) error {
	for _, dependency := range dependencies {
		err := target.PushConda(dependency)
		if err != nil {
			return err
		}
	}
	return nil
}

func pushPip(target *Environment, dependencies []*Dependency) error {
	for _, dependency := range dependencies {
		err := target.PushPip(dependency)
		if err != nil {
			return err
		}
	}
	return nil
}

func (it *Environment) Merge(right *Environment) (*Environment, error) {
	result := new(Environment)
	if len(it.Name) > 0 || len(right.Name) > 0 {
		result.Name = it.Name + "+" + right.Name
	}

	seenChannels := make(map[string]bool)
	result.Channels = addItem(seenChannels, it.Channels, result.Channels)
	result.Channels = addItem(seenChannels, right.Channels, result.Channels)

	seenScripts := make(map[string]bool)
	result.PostInstall = addItem(seenScripts, it.PostInstall, result.PostInstall)
	result.PostInstall = addItem(seenScripts, right.PostInstall, result.PostInstall)

	result.declaredConda = append(append([]*Dependency{}, it.requestedConda()...), right.requestedConda()...)
	result.declaredPip = append(append([]*Dependency{}, it.requestedPip()...), right.requestedPip()...)
	err := pushConda(result, it.Conda)
	if err != nil {
		return nil, err
	}
	err = pushConda(result, right.Conda)
	if err != nil {
		return nil, err
	}
	err = pushPip(result, it.Pip)
	if err != nil {
		return nil, err
	}
	err = pushPip(result, right.Pip)
	if err != nil {
		return nil, err
	}
	err = result.pipPromote()
	if err != nil {
		return nil, err
	}
	if it.ProviderPlan != nil || right.ProviderPlan != nil {
		return nil, fmt.Errorf("cannot merge an explicit provider plan with another blueprint")
	}
	return result, nil
}

func semiSmartPush(target []*Dependency, candidate *Dependency) ([]*Dependency, error) {
	for index, value := range target {
		if value.SameAs(candidate) {
			chosen, err := value.ChooseSpecific(candidate)
			if err != nil {
				return nil, err
			}
			target[index] = chosen
			return target, nil
		}
	}
	target = append(target, candidate)
	return target, nil
}

func (it *Environment) PushChannel(channel string) {
	for _, existing := range it.Channels {
		if channel == existing {
			return
		}
	}
	it.Channels = append(it.Channels, channel)
}

func (it *Environment) PushConda(dependency *Dependency) error {
	result, err := semiSmartPush(it.Conda, dependency)
	if err != nil {
		return err
	}
	it.Conda = result
	return nil
}

func (it *Environment) PushPip(dependency *Dependency) error {
	result, err := semiSmartPush(it.Pip, dependency)
	if err != nil {
		return err
	}
	it.Pip = result
	return nil
}

func asList(source []*Dependency) []interface{} {
	result := make([]interface{}, 0, len(source)+1)
	for _, value := range source {
		result = append(result, value.Original)
	}
	return result
}

func (it *Environment) CondaList() []interface{} {
	return asList(it.Conda)
}

func (it *Environment) PipList() []interface{} {
	return asList(it.Pip)
}

func (it *Environment) PipMap() map[interface{}]interface{} {
	result := make(map[interface{}]interface{})
	result["pip"] = it.PipList()
	return result
}

func (it *Environment) AsPureConda() *Environment {
	return &Environment{
		Name:         it.Name,
		Prefix:       it.Prefix,
		Channels:     it.Channels,
		Conda:        it.Conda,
		Pip:          []*Dependency{},
		PostInstall:  []string{},
		ProviderPlan: it.ProviderPlan,
	}
}

func (it *Environment) WithoutPostInstall() *Environment {
	return &Environment{
		Name:         it.Name,
		Prefix:       it.Prefix,
		Channels:     it.Channels,
		Conda:        it.Conda,
		Pip:          it.Pip,
		PostInstall:  []string{},
		ProviderPlan: it.ProviderPlan,
	}
}

func (it *Environment) SaveAs(filename string) error {
	content, err := it.AsYaml()
	if err != nil {
		return err
	}
	common.Trace("FINAL conda environment file as %v:\n---\n%v---", filename, content)
	return pathlib.WriteFile(filename, []byte(content), 0o640)
}

func (it *Environment) SaveAsRequirements(filename string) error {
	content := it.AsRequirementsText()
	common.Trace("FINAL pip requirements as %v:\n---\n%v\n---", filename, content)
	return pathlib.WriteFile(filename, []byte(content), 0o640)
}

func (it *Environment) AsYaml() (string, error) {
	if it.freezeError != nil {
		return "", it.freezeError
	}
	result := new(internalEnvironment)
	result.Name = it.Name
	result.Prefix = it.Prefix
	result.Channels = it.Channels
	result.Dependencies = it.CondaList()
	seenScripts := make(map[string]bool)
	result.PostInstall = addItem(seenScripts, it.PostInstall, result.PostInstall)
	if it.ProviderPlan != nil {
		body, err := yaml.Marshal(providerManifest{Dependencies: providerPlanMarker, RCC: providerPlanFrom(it.ProviderPlan), PostInstall: it.PostInstall})
		return string(body), err
	}
	if len(it.Pip) > 0 {
		result.Dependencies = append(result.Dependencies, it.PipMap())
	}
	content, err := yaml.Marshal(result)
	if err != nil {
		return "", err
	}
	// Bust legacy-uv blueprints and pip-layer cache keys once so existing
	// environments cannot reuse a layer produced with an ambient UV_PYTHON.
	if len(it.Pip) > 0 && it.HasCondaDependency("uv") && !it.IsUvNative() {
		return string(content) + "\n# RCC legacy uv target-python cache epoch: 1\n", nil
	}
	return string(content), nil
}

func (it *Environment) AsRequirementsText() string {
	lines := make([]string, 0, len(it.Pip))
	for _, entry := range it.Pip {
		lines = append(lines, entry.Original)
	}
	return strings.Join(lines, Newline)
}

func (it *Environment) AsLayers() [3]string {
	conda, _ := it.AsPureConda().AsYaml()
	pip, _ := it.WithoutPostInstall().AsYaml()
	full, _ := it.AsYaml()
	return [3]string{
		strings.TrimSpace(conda),
		strings.TrimSpace(pip),
		strings.TrimSpace(full),
	}
}

func (it *Environment) FingerprintLayers() [3]string {
	layers := it.AsLayers()
	return [3]string{
		common.BlueprintHash([]byte(layers[0])),
		common.BlueprintHash([]byte(layers[1])),
		common.BlueprintHash([]byte(layers[2])),
	}
}

// CatalogFingerprints returns the identities recorded during a successful build.
func (it *Environment) CatalogFingerprints() ([]string, error) {
	if it.ProviderPlan == nil {
		layers := it.FingerprintLayers()
		return layers[:], nil
	}
	keys, err := it.ProviderLayerKeys()
	if err != nil {
		return nil, err
	}
	full, err := it.AsYaml()
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(keys)+1)
	for i, key := range keys {
		if i+1 < len(keys) || len(it.PostInstall) > 0 {
			hashes = append(hashes, common.BlueprintHash([]byte("rcc-provider-layer-v1:"+key)))
		}
	}
	return append(hashes, common.BlueprintHash([]byte(strings.TrimSpace(full)))), nil
}

// ProviderLayerKeys returns cumulative restore keys in plan order. Each key
// includes all preceding layers, matching RCC's cumulative snapshot semantics.
func (it *Environment) ProviderLayerKeys() ([]string, error) {
	if it == nil || it.ProviderPlan == nil {
		return nil, fmt.Errorf("environment has no provider plan")
	}
	keys := make([]string, 0, len(it.ProviderPlan.Layers))
	var canonical strings.Builder
	fmt.Fprintf(&canonical, "rcc-provider-plan-v1/%s/%s\n", runtime.GOOS, runtime.GOARCH)
	for i, layer := range it.ProviderPlan.Layers {
		if strings.TrimSpace(layer.Provider) == "" || strings.TrimSpace(layer.Version) == "" {
			return nil, fmt.Errorf("provider layer %d requires provider and version", i)
		}
		lock := ""
		if layer.ToolLock != nil {
			lock = fmt.Sprintf("%+v", *layer.ToolLock)
		}
		native := ""
		if layer.NativeToolPin != nil {
			native = fmt.Sprintf("%+v", *layer.NativeToolPin)
		}
		fmt.Fprintf(&canonical, "%d:%s:%s:%q:%q:%q:%q\n", i, layer.Provider, layer.Version+"@"+layer.Policy, layer.Channels, layer.Packages, lock, native)
		keys = append(keys, common.BlueprintHash([]byte(canonical.String())))
	}
	return keys, nil
}

func (it *Environment) Diagnostics(target *common.DiagnosticStatus, production bool) {
	target.Details["cacheable-environment-configuration"] = fmt.Sprintf("%v", it.IsCacheable())
	if it.ProviderPlan != nil {
		it.diagnoseProviderDependencies(target, production)
		return
	}
	it.diagnoseDependencies(target, production)
}

func (it *Environment) diagnoseDependencies(target *common.DiagnosticStatus, production bool) {
	diagnose := target.Diagnose("Conda")
	notice := diagnose.Warning
	if production {
		notice = diagnose.Fail
	}
	packages := make(map[string]bool)
	countChannels := len(it.Channels)
	defaultsPostion := -1
	floating := false
	ok := true
	for index, channel := range it.Channels {
		if channel == "defaults" {
			defaultsPostion = index
			diagnose.Warning(0, "", "Try to avoid defaults channel, and prefer using conda-forge instead.")
			ok = false
		}
	}
	if defaultsPostion == 0 && countChannels > 1 {
		diagnose.Warning(0, "", "Try to avoid putting defaults channel as first channel.")
		ok = false
	}
	if countChannels > 1 {
		diagnose.Warning(0, "", "Try to avoid multiple channel. They may cause problems with code compatibility.")
		ok = false
	}
	if ok {
		diagnose.Ok(0, "Channels in conda.yaml are ok.")
	}
	ok = true
	for _, dependency := range it.Conda {
		presentation := dependency.Representation()
		if packages[presentation] {
			notice(0, "", "Dependency %q seems to be duplicate of previous dependency.", dependency.Original)
		}
		packages[presentation] = true
		if !dependency.IsCacheable() {
			diagnose.Warning(common.CategoryEnvironmentCache, "", "Conda dependency %q is not publicly cacheable.", dependency.Original)
			ok = false
		}
		if strings.Contains(dependency.Versions, "*") || len(dependency.Qualifier) == 0 || len(dependency.Versions) == 0 {
			notice(0, "", "Floating conda dependency %q should be bound to exact version before taking robot into production.", dependency.Original)
			ok = false
			floating = true
		}
		if len(dependency.Qualifier) > 0 && !(dependency.Qualifier == "==" || dependency.Qualifier == "=") {
			diagnose.Fail(0, "", "Conda dependency %q must use '==' or '=' for version declaration.", dependency.Original)
			ok = false
			floating = true
		}
	}
	if ok {
		diagnose.Ok(0, "Conda dependencies in conda.yaml are ok.")
	}
	ok = true
	for _, dependency := range it.Pip {
		if IsSpecialCacheable(dependency.Name, dependency.Versions) {
			continue
		}
		presentation := dependency.Representation()
		if packages[presentation] {
			notice(0, "", "Dependency %q seems to be duplicate of previous dependency.", dependency.Original)
		}
		packages[presentation] = true
		if !dependency.IsCacheable() {
			diagnose.Warning(common.CategoryEnvironmentCache, "", "Pip dependency %q is not publicly cacheable.", dependency.Original)
			ok = false
		}
		if strings.Contains(dependency.Versions, "*") || len(dependency.Qualifier) == 0 || len(dependency.Versions) == 0 {
			notice(0, "", "Floating pip dependency %q should be bound to exact version before taking robot into production.", dependency.Original)
			ok = false
			floating = true
		}
		if len(dependency.Qualifier) > 0 && dependency.Qualifier != "==" {
			diagnose.Fail(0, "", "Pip dependency %q must use '==' for version declaration.", dependency.Original)
			ok = false
			floating = true
		}
	}
	if ok {
		diagnose.Ok(0, "Pip dependencies in conda.yaml are ok.")
	}
	if floating {
		diagnose.Warning(0, "", "Floating dependencies in %s Cloud containers will be slow, because floating environments cannot be cached.", common.Product.Name())
	}
}

func CondaYamlFrom(content []byte) (*Environment, error) {
	result := new(internalEnvironment)
	if env, handled, err := explicitProviderEnvironment(content, false, false); handled {
		return env, err
	}
	err := yaml.Unmarshal(content, result)
	if err != nil {
		return nil, err
	}
	return result.AsEnvironment(), nil
}

func pipContent(result []*Dependency, value interface{}) []*Dependency {
	values, ok := value.([]interface{})
	if !ok {
		return result
	}
	for _, entry := range values {
		item, ok := entry.(string)
		if !ok {
			continue
		}
		dependency := AsDependency(item)
		if dependency != nil {
			result = append(result, dependency)
		}
	}
	return result
}
