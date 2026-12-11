package conda

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
)

func comparisonOutput(t *testing.T, golden, wanted string, manifest ...string) (string, error) {
	t.Helper()
	saved := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	err = SideBySideViewOfDependencies(golden, wanted, manifest...)
	closeWriterErr := writer.Close()
	os.Stderr = saved
	body, readErr := io.ReadAll(reader)
	closeReaderErr := reader.Close()
	if closeWriterErr != nil {
		t.Fatal(closeWriterErr)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if closeReaderErr != nil {
		t.Fatal(closeReaderErr)
	}
	return string(body), err
}

func writeComparisonFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLayeredDependencyComparisonRegression(t *testing.T) {
	dir := t.TempDir()
	golden := writeComparisonFixture(t, dir, "golden-ee.yaml", "- name: python\n  version: 3.12.9\n  origin: conda-forge\n- name: demo\n  version: 1.4\n  origin: pypi\n- name: indirect\n  version: 2.0\n  origin: pypi\n")
	manifest := writeComparisonFixture(t, dir, "conda.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n  - provider: rattler\n    channels: [conda-forge]\n    packages: [python=3.12]\n  - provider: uv\n    packages: ['demo>=1,<2', missing==1]\n")
	output, err := comparisonOutput(t, golden, manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Wanted", "Available", "rattler", "uv", ">=1,<2", "missing", "Missing", "Transitive", "Satisfied"} {
		if !strings.Contains(output, expected) {
			t.Errorf("comparison missing %q:\n%s", expected, output)
		}
	}
}

func TestDependencyConstraintDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		constraint, version    string
		pypi, satisfied, known bool
	}{
		{">=1,<2", "1.9.2", true, true, true},
		{">=1,<2", "2.0", true, false, true},
		{"=3.12", "3.12.9", false, true, true},
		{"==3.12", "3.12.9", false, false, true},
		{"==1.2.*", "1.2.9", true, true, true},
		{"==1.2.*", "1.3", true, false, true},
		{"!=1.2.*", "1.2.9", true, false, true},
		{"!=1.2.*", "1.3", true, true, true},
		{"==1.0rc1", "1.0rc1", true, true, true},
		{"!=1.0rc1", "1.0rc1", true, false, true},
		{"~=1.4.5", "1.4.9", true, true, true},
		{"~=1.4.5", "1.5", true, false, true},
		{"~=1.4", "1.9", true, true, true},
		{"~=1.4", "2.0", true, false, true},
		{">=1,!=1.5", "1.5.0", true, false, true},
		{"", "1.0rc1", true, true, true},
		{"==1.0", "1", true, true, true},
		{">=1.0rc1", "1.0", true, false, false},
		{"=1.2=py_0", "1.2", false, false, false},
	} {
		t.Run(tc.constraint+"/"+tc.version, func(t *testing.T) {
			satisfied, known := diagnosticSatisfaction(tc.constraint, tc.version, tc.pypi)
			if satisfied != tc.satisfied || known != tc.known {
				t.Fatalf("got (%v,%v), want (%v,%v)", satisfied, known, tc.satisfied, tc.known)
			}
		})
	}
}

func TestDependencyRequestsRepeatedAndConflicting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		packages   []string
		wantStatus string
		count      int
	}{
		{"identical", []string{"demo==1.2", "Demo==1.2"}, "Satisfied", 1},
		{"compatible", []string{"demo>=1", "demo<2"}, "Satisfied", 2},
		{"conflicting pins", []string{"demo==1.2", "demo==1.3"}, "Conflict", 2},
		{"conflicting range", []string{"demo>=2", "demo<1"}, "Conflict", 2},
		{"excluded pin", []string{"demo==1.2", "demo!=1.2"}, "Conflict", 2},
		{"excluded range", []string{"demo>=1", "demo<2", "demo!=1.*"}, "Conflict", 3},
		{"prerelease 2.0rc1 remains possible", []string{"demo>=1,<=2,!=1.*,!=2"}, "Drifted", 1},
		{"available inclusive endpoint", []string{"demo>=1,<=2,!=1.*"}, "Drifted", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler", Packages: []string{"python=3.12"}}, {Provider: "uv", Packages: tc.packages}}}}
			rows := comparisonRows(env, dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}, {Name: "demo", Version: "1.2", Origin: "pypi"}}, nil)
			count := 0
			for _, row := range rows {
				if row.name != "demo" {
					continue
				}
				count++
				if row.status != tc.wantStatus {
					t.Errorf("status %s, want %s", row.status, tc.wantStatus)
				}
			}
			if count != tc.count {
				t.Errorf("rows %d, want %d", count, tc.count)
			}
		})
	}
}

func TestDependencyComparisonFormatsAndLegacy(t *testing.T) {
	for _, tc := range []struct{ name, filename, body string }{
		{"robot", "conda.yaml", "channels: [conda-forge]\ndependencies:\n- python=3.12\n- pip:\n  - Demo_Pkg>=1,<2\n"},
		{"actions", "package.yaml", "dependencies:\n  conda-forge: [python=3.12]\n  pypi: ['Demo_Pkg>=1,<2']\n"},
		{"robot shorthand", "conda.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  package-managers: {conda: rattler, pypi: uv}\n  channels: [conda-forge]\n  dependencies:\n  - python=3.12\n  - pip: ['Demo_Pkg>=1,<2']\n"},
		{"actions shorthand", "package.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  package-managers: {conda: rattler, pypi: uv}\n  dependencies:\n    conda-forge: [python=3.12]\n    pypi: ['Demo_Pkg>=1,<2']\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, err := ReadPackageCondaYamlFromContents([]byte(tc.body), tc.filename, false)
			if err != nil {
				t.Fatal(err)
			}
			rows := comparisonRows(env, dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}, {Name: "demo-pkg", Version: "1.4", Origin: "pypi"}}, nil)
			if len(rows) != 2 {
				t.Fatalf("rows = %#v", rows)
			}
			for _, row := range rows {
				if row.status != "Satisfied" {
					t.Errorf("%s: %s", row.name, row.status)
				}
			}
		})
	}
}

func TestDependencyComparisonProvenance(t *testing.T) {
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "micromamba", Packages: []string{"python"}}, {Provider: "uv", Packages: []string{"demo"}}, {Provider: "pip", Packages: []string{"other"}}}}}
	fixed := dependencies{{Name: "python", Version: "3.12", Origin: "conda-forge"}, {Name: "demo", Version: "1", Origin: "pypi"}, {Name: "indirect", Version: "2", Origin: "pypi"}}
	rows := comparisonRows(env, fixed, map[string]int{"demo": 1, "indirect": 2})
	for _, row := range rows {
		switch row.name {
		case "demo":
			if row.installedProvider != "uv[1]" || row.status != "Satisfied" {
				t.Errorf("demo: %#v", row)
			}
		case "indirect":
			if row.installedProvider != "pip[2]" || row.status != "Transitive" {
				t.Errorf("indirect: %#v", row)
			}
		case "other":
			if row.status != "Missing" {
				t.Errorf("other: %#v", row)
			}
		}
	}
	rows = comparisonRows(env, fixed, nil)
	for _, row := range rows {
		if row.name == "demo" && row.installedProvider != "unknown" {
			t.Errorf("unrecorded owner inferred: %#v", row)
		}
	}
}

func TestDependencyComparisonEffectiveIdentityAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	golden := writeComparisonFixture(t, dir, "golden-ee.yaml", "- name: python\n  version: 3.12.9\n  origin: conda-forge\n- name: dev-only\n  version: 1.0\n  origin: pypi\n")
	missingWanted := filepath.Join(dir, "missing.yaml")
	manifest := writeComparisonFixture(t, dir, "package.yaml", "dependencies:\n  conda-forge: [python=3.12]\n  pypi: [stale]\n")
	writeComparisonFixture(t, dir, "identity.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n  - provider: rattler\n    channels: [conda-forge]\n    packages: [python=3.12]\n  - provider: uv\n    packages: [dev-only==1.0]\n")
	output, err := comparisonOutput(t, golden, missingWanted, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "dev-only") || !strings.Contains(output, "Satisfied") || strings.Contains(output, "stale") {
		t.Fatalf("effective identity not used:\n%s", output)
	}
	snapshot := writeComparisonFixture(t, dir, "dependencies.yaml", "- name: python\n  version: 3.12.9\n  origin: conda-forge\n")
	output, err = comparisonOutput(t, golden, snapshot, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "Same") || strings.Contains(output, "Satisfied") {
		t.Fatalf("legacy snapshot semantics changed:\n%s", output)
	}
}

func TestDependencyComparisonRecordedLegacyDeclarations(t *testing.T) {
	dir := t.TempDir()
	golden := writeComparisonFixture(t, dir, "golden-ee.yaml", "- name: python\n  version: 3.12.9\n  origin: conda-forge\n")
	wanted := filepath.Join(dir, "dependencies.yaml")
	body := "dependencies:\n  conda-forge: [python=3.12, python=3.13]\ndev-dependencies:\n  pypi: [dev-only=1, dev-only=2]\n"
	manifest := writeComparisonFixture(t, dir, "package.yaml", body)
	savedDev := common.DevDependencies
	t.Cleanup(func() { common.DevDependencies = savedDev })
	for _, dev := range []bool{false, true} {
		common.DevDependencies = dev
		env, err := ReadPackageCondaYaml(manifest, dev)
		if err != nil {
			t.Fatal(err)
		}
		blueprint, err := env.AsYaml()
		if err != nil {
			t.Fatal(err)
		}
		writeComparisonFixture(t, dir, "identity.yaml", strings.TrimSpace(blueprint))
		wantConflicts := 2
		if dev {
			wantConflicts = 4
		}
		for _, currentDev := range []bool{false, true} {
			common.DevDependencies = currentDev
			out, err := comparisonOutput(t, golden, wanted, manifest)
			if err != nil || strings.Count(out, "Conflict") != wantConflicts || strings.Contains(out, "dev-only") != dev {
				t.Errorf("recorded dev=%v, current dev=%v, want %d conflicts: %v\n%s", dev, currentDev, wantConflicts, err, out)
			}
		}
	}
	writeComparisonFixture(t, dir, "package.yaml", strings.Replace(body, "python=3.12", "edited=1", 1))
	out, err := comparisonOutput(t, golden, wanted, manifest)
	if err != nil || strings.Contains(out, "edited") || strings.Contains(out, "Conflict") || !strings.Contains(out, "dev-only") {
		t.Errorf("edited manifest changed recorded requests: %v\n%s", err, out)
	}
}

func TestDependencyComparisonWithoutInventory(t *testing.T) {
	dir := t.TempDir()
	manifest := writeComparisonFixture(t, dir, "conda.yaml", "dependencies: [python=3.12]\n")
	out, err := comparisonOutput(t, filepath.Join(dir, "golden-ee.yaml"), filepath.Join(dir, "dependencies.yaml"), manifest)
	if err == nil || strings.Contains(out, "Missing") {
		t.Fatalf("missing inventory should trigger fallback without missing-package claims: %v\n%s", err, out)
	}
}

func TestDeclaredDependencyVerificationHonorsConstraints(t *testing.T) {
	for _, layered := range []bool{false, true} {
		env := &Environment{Conda: []*Dependency{AsDependency("python>=3.12")}, Pip: []*Dependency{AsDependency("demo>=1,<2")}}
		if layered {
			env = &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler", Packages: []string{"python>=3.12"}}, {Provider: "uv", Packages: []string{"demo>=1,<2"}}}}}
		}
		fixed := dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}, {Name: "demo", Version: "1.5", Origin: "pypi"}}
		if _, ok := env.FromDependencies(fixed); !ok {
			t.Errorf("layered=%v: satisfied constraints rejected", layered)
		}
		fixed[1].Version = "2.0"
		if _, ok := env.FromDependencies(fixed); ok {
			t.Errorf("layered=%v: mismatched constraint accepted", layered)
		}
	}
}

func TestProviderDiagnosticsDistinguishesRepeatedFromConflicting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		packages []string
		wantFail bool
	}{
		{"repeated", []string{"demo==1", "demo==1"}, false},
		{"compatible ranges", []string{"demo>=1", "demo<2"}, false},
		{"conflicting", []string{"demo==1", "demo==2"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler", Packages: []string{"python=3.12"}}, {Provider: "uv", Packages: tc.packages}}}}
			status := &common.DiagnosticStatus{Details: map[string]string{}}
			env.Diagnostics(status, false)
			_, fail, _, _ := status.Counts()
			if (fail > 0) != tc.wantFail {
				t.Fatalf("diagnostic failures=%d, want fail=%v: %#v", fail, tc.wantFail, status.Checks)
			}
			for _, check := range status.Checks {
				if strings.Contains(check.Message, "duplicate") || strings.Contains(check.Message, "must use") {
					t.Errorf("legacy qualifier/duplicate false positive: %s", check.Message)
				}
			}
		})
	}
}

func TestUVNativeInventoryRecordsInterpreterVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	python := writeComparisonFixture(t, dir, "python", "#!/bin/sh\n[ \"$1\" = -I ] && [ \"$2\" = -c ] || exit 42\nprintf '3.12.9\\n'\n")
	uv := writeComparisonFixture(t, dir, "uv", "#!/bin/sh\nprintf '[{\"name\":\"demo\",\"version\":\"1.0\"}]'\n")
	for _, path := range []string{python, uv} {
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := goldenMasterUvNative(dir, uv, python); err != nil {
		t.Fatal(err)
	}
	fixed := LoadWantedDependencies(GoldenMasterFilename(dir))
	installed, found := fixed.Lookup("python", false)
	if !found || installed.Version != "3.12.9" || installed.Origin != "uv-runtime" {
		t.Fatalf("Python runtime inventory: %#v", fixed)
	}
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "uv-runtime", Packages: []string{"python=3.12.8"}}, {Provider: "uv", Packages: []string{"demo==1.0"}}}}}
	writeComparisonFixture(t, dir, "python", "#!/bin/sh\nprintf '3.14.0rc2\\n'\n")
	if err := goldenMasterUvNative(dir, uv, python); err != nil {
		t.Fatalf("prerelease runtime rejected: %v", err)
	}
	if installed, _ := LoadWantedDependencies(GoldenMasterFilename(dir)).Lookup("python", false); installed == nil || installed.Version != "3.14.0rc2" {
		t.Fatalf("prerelease runtime inventory: %#v", installed)
	}
	rows := comparisonRows(env, fixed, nil)
	for _, row := range rows {
		if row.name == "python" && row.status != "Drifted" {
			t.Fatalf("self-declared runtime pin substituted for actual version: %#v", row)
		}
	}
}

func TestLegacyNormalizationReportsContradictoryRequests(t *testing.T) {
	for _, tc := range []struct{ name, filename, template string }{
		{"Robot Conda", "conda.yaml", "channels: [conda-forge]\ndependencies: [python=3.12, python=%s]\n"},
		{"Actions Conda", "package.yaml", "dependencies:\n  conda-forge: [python=3.12, python=%s]\n"},
		{"Robot PyPI", "conda.yaml", "channels: [conda-forge]\ndependencies:\n- python=3.12\n- pip: [demo==3.12, demo==%s]\n"},
		{"Actions PyPI", "package.yaml", "dependencies:\n  conda-forge: [python=3.12]\n  pypi: [demo=3.12, demo=%s]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identical, err := ReadPackageCondaYamlFromContents([]byte(fmt.Sprintf(tc.template, "3.12")), tc.filename, false)
			if err != nil {
				t.Fatalf("identical requests rejected: %v", err)
			}
			singleBody := fmt.Sprintf(tc.template, "3.12")
			for _, repeated := range []string{", python=3.12", ", demo==3.12", ", demo=3.12"} {
				singleBody = strings.Replace(singleBody, repeated, "", 1)
			}
			single, err := ReadPackageCondaYamlFromContents([]byte(singleBody), tc.filename, false)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(identical.FingerprintLayers(), single.FingerprintLayers()) {
				t.Fatal("identical repeats changed legacy identity")
			}
			// Legacy normalization keeps its historical identity; the
			// contradiction is reported by comparison instead of load.
			contradictory, err := ReadPackageCondaYamlFromContents([]byte(fmt.Sprintf(tc.template, "3.13")), tc.filename, false)
			if err != nil {
				t.Fatalf("legacy manifest no longer loads: %v", err)
			}
			if !reflect.DeepEqual(contradictory.FingerprintLayers(), single.FingerprintLayers()) {
				t.Fatal("contradictory repeats changed legacy identity")
			}
			gold := dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}, {Name: "demo", Version: "3.12", Origin: "pypi"}}
			if _, same := contradictory.FromDependencies(gold); same {
				t.Fatal("contradictory requirements verified as satisfied")
			}
			conflicts := 0
			for _, row := range comparisonRows(contradictory, gold, nil) {
				if row.status == "Conflict" {
					conflicts++
				}
			}
			if conflicts != 2 {
				t.Fatalf("conflict rows = %d, want 2", conflicts)
			}
		})
	}
	// Legacy pip requests override Conda requests; they are not contradictory.
	for _, tc := range []struct{ filename, body string }{
		{"conda.yaml", "channels: [conda-forge]\ndependencies:\n- demo=1\n- pip: [demo==2]\n"},
		{"package.yaml", "dependencies:\n  conda-forge: [demo=1]\n  pypi: [demo=2]\n"},
	} {
		env, err := ReadPackageCondaYamlFromContents([]byte(tc.body), tc.filename, false)
		if err != nil {
			t.Fatalf("%s: %v", tc.filename, err)
		}
		for _, row := range comparisonRows(env, dependencies{{Name: "demo", Version: "2", Origin: "pypi"}}, nil) {
			if row.status == "Conflict" {
				t.Errorf("%s: cross-source override reported as conflict: %#v", tc.filename, row)
			}
		}
	}
}

func TestDependencyComparisonEnvironmentMarkers(t *testing.T) {
	otherOS := "win32"
	if runtime.GOOS == "windows" {
		otherOS = "linux"
	}
	thisOS := runtime.GOOS
	if runtime.GOOS == "windows" {
		thisOS = "win32"
	}
	env := &Environment{
		Conda: []*Dependency{AsDependency("python=3.12")},
		Pip: []*Dependency{
			AsDependency(fmt.Sprintf(`otherpkg==1.0; sys_platform == "%s"`, otherOS)),
			AsDependency(fmt.Sprintf(`thispkg==2.0; sys_platform == "%s"`, thisOS)),
		},
	}
	gold := dependencies{
		{Name: "python", Version: "3.12.9", Origin: "conda-forge"},
		{Name: "thispkg", Version: "2.0", Origin: "pypi"},
	}
	rows := comparisonRows(env, gold, nil)
	byName := map[string]dependencyComparison{}
	for _, row := range rows {
		byName[row.name] = row
	}
	if got := byName["otherpkg"].status; got != "Skipped" {
		t.Fatalf("inapplicable marker status = %q, want Skipped", got)
	}
	if got := byName["thispkg"].status; got != "Satisfied" {
		t.Fatalf("applicable marker status = %q, want Satisfied", got)
	}
	if !declaredDependenciesSatisfied(env, gold) {
		t.Fatal("inapplicable platform marker caused declaredDependenciesSatisfied to fail")
	}
}

func TestReviewFixesComparisonConstraintsAndLegacyCompat(t *testing.T) {
	// Adjacent excluded prefixes cover full interval -> Conflict.
	adjEnv := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Packages: []string{"python==3.12.9"}},
		{Provider: "uv", Packages: []string{"demo>=1,<3,!=1.*,!=2.*"}},
	}}}
	rows := comparisonRows(adjEnv, dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}}, nil)
	for _, row := range rows {
		if row.name == "demo" && row.status != "Conflict" {
			t.Fatalf("adjacent excluded prefixes status = %q, want Conflict", row.status)
		}
	}
	// Clause-level ===, clause whitespace, ~=.*, Conda space spec.
	for _, tc := range []struct {
		constraint, version    string
		pypi, satisfied, known bool
	}{
		{">= 2.0, < 3.0", "2.31.0", true, true, true},
		{"===1.0,>=1.0", "1.0", true, true, true},
		{">=1.0,===1.0", "1.0.0", true, false, true},
		{"~=1.2.*", "1.5", true, false, false},
		{"3.12", "3.12.9", false, true, true},
	} {
		sat, known := diagnosticSatisfaction(tc.constraint, tc.version, tc.pypi)
		if sat != tc.satisfied || known != tc.known {
			t.Errorf("%q vs %q (pypi=%v): got (%v,%v), want (%v,%v)", tc.constraint, tc.version, tc.pypi, sat, known, tc.satisfied, tc.known)
		}
	}
	// Native-only Conda namesake must not satisfy missing PyPI request when owners map is present.
	nsEnv := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Packages: []string{"tzdata==2024.1"}},
		{Provider: "uv", Packages: []string{"tzdata==2024.1"}},
	}}}
	nsGold := dependencies{{Name: "tzdata", Version: "2024.1", Origin: "conda-forge"}}
	for _, row := range comparisonRows(nsEnv, nsGold, map[string]int{}) {
		if row.provider == "uv[1]" && row.status != "Missing" {
			t.Fatalf("native Conda namesake satisfied PyPI request: %#v", row)
		}
	}
	// Legacy package.yaml with same version in conda-forge (=) and pypi (==) stays compatible.
	if _, err := ReadPackageCondaYamlFromContents([]byte("dependencies:\n  conda-forge: [requests=2.32.5]\n  pypi: [requests=2.32.5]\n"), "package.yaml", false); err != nil {
		t.Fatalf("compatible cross-source pin rejected: %v", err)
	}
	// Channel-qualified Conda spec matches installed Conda package.
	chEnv := &Environment{Conda: []*Dependency{AsDependency("conda-forge::numpy=1.26.4")}}
	for _, row := range comparisonRows(chEnv, dependencies{{Name: "numpy", Version: "1.26.4", Origin: "conda-forge"}}, nil) {
		if row.name == "numpy" && row.status != "Satisfied" {
			t.Fatalf("channel-qualified Conda request status = %q, want Satisfied", row.status)
		}
	}
	// FromDependencies does not fail on Unknown (non-numeric) version or pre-PR uv-runtime snapshot lacking python.
	localEnv := &Environment{Conda: []*Dependency{AsDependency("python=3.10.12=hd12c33a_0_cpython")}}
	if _, ok := localEnv.FromDependencies(dependencies{{Name: "python", Version: "3.10.12", Origin: "conda-forge"}}); !ok {
		t.Fatal("FromDependencies rejected matching build-string pin")
	}
	uvEnv := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "uv-runtime", Packages: []string{"python=3.12.9"}},
		{Provider: "uv", Packages: []string{"demo==1.0"}},
	}}}
	if _, ok := uvEnv.FromDependencies(dependencies{{Name: "demo", Version: "1.0", Origin: "pypi"}}); !ok {
		t.Fatal("FromDependencies rejected pre-PR uv-runtime snapshot lacking python entry")
	}
	// Empty dependencies.yaml ([]) preserves legacy snapshot behavior.
	dir := t.TempDir()
	golden := writeComparisonFixture(t, dir, "golden-ee.yaml", "- name: python\n  version: 3.12.9\n  origin: conda-forge\n")
	emptySnap := writeComparisonFixture(t, dir, "dependencies.yaml", "[]\n")
	if _, err := comparisonOutput(t, golden, emptySnap); err != nil {
		t.Fatalf("empty dependencies.yaml failed: %v", err)
	}
	// Recorded identity.yaml tolerates ambient resolution-policy drift.
	writeComparisonFixture(t, dir, "identity.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n  - provider: rattler\n    resolution-policy: stale-policy-digest\n    channels: [conda-forge]\n    packages: [python==3.12.9]\n")
	if _, err := comparisonOutput(t, golden, filepath.Join(dir, "missing.yaml")); err != nil {
		t.Fatalf("identity.yaml with stale resolution-policy failed: %v", err)
	}
}

func TestLegacyUVNativeComparisonUsesUVProviders(t *testing.T) {
	env, err := ReadPackageCondaYamlFromContents([]byte("dependencies:\n- python=3.12.9\n- uv=0.9.2\n- pip: [demo==1.0]\n"), "conda.yaml", false)
	if err != nil || !env.IsUvNative() {
		t.Fatalf("uv-native fixture: %v", err)
	}
	gold := dependencies{{Name: "python", Version: "3.12.9", Origin: "uv-runtime"}, {Name: "demo", Version: "1.0", Origin: "pypi"}}
	rows := comparisonRows(env, gold, nil)
	if len(rows) != 2 {
		t.Fatalf("uv tool pin reported as a package: %#v", rows)
	}
	for _, row := range rows {
		want := map[string]string{"python": "uv-runtime", "demo": "uv"}[row.name]
		if row.provider != want || row.installedProvider != want || row.status != "Satisfied" {
			t.Errorf("legacy uv-native row: %#v", row)
		}
	}
	if !declaredDependenciesSatisfied(env, gold) {
		t.Fatal("legacy uv-native inventory not verified")
	}
}

func TestDependencyComparisonUnknownEvidenceIsNotDecisive(t *testing.T) {
	// Without per-layer records, a Conda namesake is unproven, not Missing.
	dir := t.TempDir()
	golden := writeComparisonFixture(t, dir, "golden-ee.yaml", "- name: tzdata\n  version: 2024.1\n  origin: conda-forge\n")
	writeComparisonFixture(t, dir, "identity.yaml", "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n    - provider: rattler\n      channels: [conda-forge]\n      packages: [tzdata==2024.1]\n    - provider: uv\n      packages: [tzdata==2024.1]\n")
	out, err := comparisonOutput(t, golden, filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "uv[1]") || strings.Contains(out, "Missing") {
		t.Fatalf("unrecorded PyPI namesake:\n%s", out)
	}
	// An unevaluable marker neither satisfies nor conflicts.
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Packages: []string{"python==3.12.9"}},
		{Provider: "uv", Packages: []string{"demo==1.0", `demo==2.0; python_version < "3"`}},
	}}}
	gold := dependencies{{Name: "python", Version: "3.12.9", Origin: "conda-forge"}, {Name: "demo", Version: "1.0", Origin: "pypi"}}
	for _, row := range comparisonRows(env, gold, map[string]int{"demo": 1}) {
		if row.name != "demo" {
			continue
		}
		want := "Satisfied"
		if row.constraint == "==2.0" {
			want = "Unknown"
		}
		if row.status != want {
			t.Errorf("%s%s status = %q, want %q", row.name, row.constraint, row.status, want)
		}
	}
}
