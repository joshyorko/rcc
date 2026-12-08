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
			if _, err := ReadPackageCondaYamlFromContents([]byte(fmt.Sprintf(tc.template, "3.13")), tc.filename, false); err == nil {
				t.Fatal("contradictory requirements silently dropped")
			}
		})
	}
	for _, tc := range []struct{ filename, body string }{
		{"conda.yaml", "channels: [conda-forge]\ndependencies:\n- demo=1\n- pip: [demo==2]\n"},
		{"package.yaml", "dependencies:\n  conda-forge: [demo=1]\n  pypi: [demo=2]\n"},
	} {
		if _, err := ReadPackageCondaYamlFromContents([]byte(tc.body), tc.filename, false); err == nil {
			t.Errorf("%s: cross-source normalization error dropped", tc.filename)
		}
	}
}
