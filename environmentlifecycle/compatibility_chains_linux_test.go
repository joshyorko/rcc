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
	checkLoader := func(t *testing.T, app string, missing string) {
		t.Helper()
		command := exec.Command(app)
		command.Env = []string{"LC_ALL=C"}
		output, err := command.CombinedOutput()
		if missing != "" {
			if err == nil || !strings.Contains(string(output), missing) {
				t.Fatalf("glibc %s: wanted missing %s, got %v: %s", app, missing, err, output)
			}
		} else if err != nil {
			t.Fatalf("glibc %s: %v: %s", app, err, output)
		}
	}
	checkPublication := func(t *testing.T, root, missing string) {
		t.Helper()
		platform := environmentartifact.CurrentPlatform()
		required := testBuildCompatibility(platform)
		var err error
		required.OS, required.CPU, err = platformCompatibilityRequirements(root, platform)
		if missing != "" {
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("publication needs to reject missing %s: requirements=%v err=%v", missing, required.OS.RequiredLibraries, err)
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
		// These fixtures link only the standard C and dynamic-loader libraries.
		worker.OS.Libraries = []string{"libc.so.6", "libdl.so.2"}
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

	t.Run("static dependency can be a plugin in another program", func(t *testing.T) {
		root := t.TempDir()
		for _, version := range []string{"A", "B"} {
			compileLinuxCompatibilityLibrary(t, filepath.Join(root, version, leaf), "VER_"+version)
		}
		plugin := buildBridge(t, filepath.Join(root, "lib"), filepath.Join(root, "A", leaf))
		linked := compile(t, filepath.Join(root, "bin", "linked"), "int bridge(void); int main(void){return bridge()!=42;}",
			plugin, "-Wl,-rpath-link,"+filepath.Join(root, "A"), oldRPath+"$ORIGIN/../lib:$ORIGIN/../A")
		dynamic := compile(t, filepath.Join(root, "bin", "dynamic"), `#include <dlfcn.h>
#include <stdio.h>
int main(void) {
	if (dlopen("$ORIGIN/../lib/libbridge.so", RTLD_NOW)) return 0;
	puts(dlerror());
	return 1;
}`, "-ldl", oldRPath+"$ORIGIN/../B")
		checkLoader(t, linked, "")
		checkLoader(t, dynamic, "VER_A")
		checkPublication(t, root, "VER_A")
	})

	// app links midA before midB. A bare SONAME reuses A's leaf, while a
	// direct dependency containing $ORIGIN can name different leaves.
	for _, kind := range []string{"bare SONAME", "direct ORIGIN path"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			var importers []string
			for _, version := range []string{"A", "B"} {
				directory := filepath.Join(root, version)
				library := filepath.Join(directory, leaf)
				if kind == "bare SONAME" {
					compileLinuxCompatibilityLibrary(t, library, "VER_"+version)
				} else {
					compile(t, library, "int fixture(void){return 42;}", "-shared", "-fPIC", "-nostdlib", "-Wl,-soname,$ORIGIN/"+leaf)
				}
				name := "libmid" + version + ".so"
				mid := compile(t, filepath.Join(directory, name), "int fixture(void); int mid"+version+"(void){return fixture();}",
					"-shared", "-fPIC", "-nostdlib", "-Wl,-soname,"+name, library, oldRPath+"$ORIGIN")
				importers = append(importers, mid)
			}
			app := compile(t, filepath.Join(root, "bin", "app"), "int midA(void); int midB(void); int main(void){return midA()+midB()!=84;}",
				importers[0], importers[1], "-Wl,--allow-shlib-undefined", oldRPath+"$ORIGIN/../A:$ORIGIN/../B")
			if kind == "bare SONAME" {
				checkLoader(t, app, "VER_B")
				checkPublication(t, root, "VER_B")
				return
			}
			checkLoader(t, app, "")
			checkPublication(t, root, "")
			if err := os.Remove(filepath.Join(root, "B", leaf)); err != nil {
				t.Fatal(err)
			}
			checkLoader(t, app, leaf)
			checkPublication(t, root, leaf)
		})
	}

	t.Run("independent private plugins keep their own closure", func(t *testing.T) {
		root := t.TempDir()
		for _, version := range []string{"A", "B"} {
			dir := filepath.Join(root, version)
			lib := filepath.Join(dir, leaf)
			compileLinuxCompatibilityLibrary(t, lib, "VER_"+version)
			compile(t, filepath.Join(dir, "plugin.so"), "int fixture(void); int value(void){return fixture();}",
				"-shared", "-fPIC", lib, runPath+"$ORIGIN")
			opener := compile(t, filepath.Join(dir, "opener.so"), `#include <dlfcn.h>
int invoke(void) { void *h=dlopen("$ORIGIN/plugin.so", RTLD_NOW);
if(!h)return -1; int (*value)(void)=dlsym(h,"value"); return value ? value() : -1; }`,
				"-shared", "-fPIC", "-Wl,-soname,opener.so", "-ldl")
			app := compile(t, filepath.Join(root, "bin", "app"+version),
				"int invoke(void); int fixture(void); int main(void){return invoke()!=42 || fixture()!=42;}",
				opener, lib, oldRPath+"$ORIGIN/../"+version)
			checkLoader(t, app, "")
		}
		checkPublication(t, root, "")
	})

	// app -> mid -> bridge -> leaf. Only the intermediate tag and the two
	// directories change. The bridge always needs version A of the leaf.
	for _, tc := range []struct{ name, midTag, midDir, appDir, missing string }{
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
			checkLoader(t, app, tc.missing)
			checkPublication(t, root, tc.missing)
		})
	}
}
