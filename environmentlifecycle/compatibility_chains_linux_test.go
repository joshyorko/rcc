//go:build linux

package environmentlifecycle

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/environmentartifact"
)

func TestLinuxNativeRequirementsPerLoaderChain(t *testing.T) {
	const leaf = "librccfixture.so.1"
	const bridge = "libbridge.so"
	const oldRPath = "-Wl,--disable-new-dtags,-rpath,"
	const runPath = "-Wl,--enable-new-dtags,-rpath,"

	previousHome := common.Product.Home()
	common.Product.ForceHome(t.TempDir())
	t.Cleanup(func() { common.Product.ForceHome(previousHome) })

	compile := func(t *testing.T, output, body string, flags ...string) string {
		t.Helper()
		source := filepath.Join(t.TempDir(), "source.c")
		if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
			t.Fatal(err)
		}
		runLinuxCompatibilityCompiler(t, append([]string{source, "-o", output}, flags...)...)
		return output
	}
	buildBridge := func(t *testing.T, directory, library string) string {
		t.Helper()
		return compile(t, filepath.Join(directory, bridge), "int fixture(void); int bridge(void){return fixture();}",
			"-shared", "-fPIC", "-nostdlib", "-Wl,-soname,"+bridge, library)
	}
	checkLoader := func(t *testing.T, app string, missingVersion string) {
		t.Helper()
		command := exec.Command(app)
		command.Env = []string{"LC_ALL=C"}
		output, err := command.CombinedOutput()
		if missingVersion != "" {
			if err == nil || !strings.Contains(string(output), missingVersion) {
				t.Fatalf("glibc %s: wanted missing %s, got %v: %s", app, missingVersion, err, output)
			}
		} else if err != nil {
			t.Fatalf("glibc %s: %v: %s", app, err, output)
		}
	}
	checkPublication := func(t *testing.T, root, missingVersion string) {
		t.Helper()
		platform := environmentartifact.CurrentPlatform()
		required := testBuildCompatibility(platform)
		var err error
		required.OS, required.CPU, err = platformCompatibilityRequirements(root, platform)
		if missingVersion != "" {
			if err == nil || !strings.Contains(err.Error(), missingVersion) {
				t.Fatalf("publication needs to reject missing %s: requirements=%v err=%v", missingVersion, required.OS.RequiredLibraries, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		worker, err := currentWorkerCapabilities(t.Context(), required)
		if err != nil {
			t.Fatal(err)
		}
		if err := environmentartifact.EvaluateCompatibility(required, worker); err != nil {
			t.Fatalf("worker rejected working chain with requirements %v: %v", required.OS.RequiredLibraries, err)
		}
		for _, library := range []string{leaf, bridge, "libmid.so"} {
			if slices.Contains(required.OS.RequiredLibraries, library) {
				t.Errorf("bundled library %s listed as host prerequisite", library)
			}
		}
	}

	t.Run("disjoint programs use distinct versions of the same SONAME", func(t *testing.T) {
		root := t.TempDir()
		for _, version := range []string{"A", "B"} {
			directory := filepath.Join(root, version)
			library := filepath.Join(directory, leaf)
			compileLinuxCompatibilityLibrary(t, library, "VER_"+version)
			importer := buildBridge(t, directory, library)
			app := compile(t, filepath.Join(root, "bin", "app"+version), "int bridge(void); int main(void){return bridge()!=42;}",
				importer, "-Wl,-rpath-link,"+directory, oldRPath+"$ORIGIN/../"+version)
			checkLoader(t, app, "")
		}
		checkPublication(t, root, "")
	})

	// app -> mid -> bridge -> leaf. Only the intermediate tag and the two
	// directories change. The bridge always needs version A of the leaf.
	for _, tc := range []struct{ name, midTag, midDir, appDir, missingVersion string }{
		{"intermediate RPATH shadows working root", oldRPath, "B", "A", "VER_A"},
		{"intermediate RPATH supplies working leaf", oldRPath, "A", "B", ""},
		{"intermediate RUNPATH applies only to direct imports", runPath, "B", "A", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, version := range []string{"A", "B"} {
				compileLinuxCompatibilityLibrary(t, filepath.Join(root, version, leaf), "VER_"+version)
			}
			bridges := filepath.Join(root, "bridges")
			importer := buildBridge(t, bridges, filepath.Join(root, "A", leaf))
			mid := compile(t, filepath.Join(bridges, "libmid.so"), "int bridge(void); int mid(void){return bridge();}",
				"-shared", "-fPIC", "-nostdlib", "-Wl,-soname,libmid.so", importer, tc.midTag+"$ORIGIN:$ORIGIN/../"+tc.midDir)
			app := compile(t, filepath.Join(root, "bin", "app"), "int mid(void); int main(void){return mid()!=42;}",
				mid, "-Wl,-rpath-link,"+filepath.Join(root, "A"), oldRPath+"$ORIGIN/../bridges:$ORIGIN/../"+tc.appDir)
			checkLoader(t, app, tc.missingVersion)
			checkPublication(t, root, tc.missingVersion)
		})
	}
}
