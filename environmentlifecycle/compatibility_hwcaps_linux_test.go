//go:build linux && amd64

package environmentlifecycle

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLinuxHwcapsSelection(t *testing.T) {
	const name = "librccfixture.so.1"
	for _, tc := range []struct {
		name, search, variant, version string
		reject                         bool
	}{
		{"matching", "$ORIGIN/../lib", "lib", "FIXTURE_2", false},
		{"incompatible", "$ORIGIN/../lib", "lib", "FIXTURE_1", true},
		{"earlier directory wins", "$ORIGIN/../lib:$ORIGIN/../other", "other", "FIXTURE_1", false},
		{"earlier optimized copy wins", "$ORIGIN/../other:$ORIGIN/../lib", "other", "FIXTURE_1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, app, _ := linuxCompatibilityFixture(t, "lib", tc.search, "FIXTURE_2")
			compileLinuxCompatibilityLibrary(t, filepath.Join(root, tc.variant, "glibc-hwcaps", "x86-64-v3", name), tc.version)
			libs, _, err := linuxNativeRequirements(root)
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "FIXTURE_2") {
					t.Fatalf("expected incompatible variant rejection, got %v, %v", libs, err)
				}
			} else if err != nil || slices.Contains(libs, name) {
				t.Fatalf("compatible bundle: %v, %v", libs, err)
			}
			// A builder may lack v3. The inventory must still protect a v3 worker.
			loader := "/lib64/ld-linux-x86-64.so.2"
			help, _ := exec.Command(loader, "--help").Output()
			if !strings.Contains(string(help), "x86-64-v3 (supported, searched)") {
				t.Log("native v3 loader unavailable; checked portable inventory")
				return
			}
			for _, mask := range []string{"", "x86-64-v3"} {
				cmd := exec.Command(loader, "--glibc-hwcaps-mask", mask, app)
				cmd.Env = []string{"LC_ALL=C"}
				output, err := cmd.CombinedOutput()
				if mask != "" && tc.reject {
					if err == nil || !strings.Contains(string(output), "FIXTURE_2") {
						t.Fatalf("v3 loader: %v %s", err, output)
					}
				} else if err != nil {
					t.Fatalf("loader mask %q: %v %s", mask, err, output)
				}
			}
		})
	}
}

func TestLinuxHwcapsNeedsPortableFallback(t *testing.T) {
	root, _, library := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "")
	variant := filepath.Join(root, "lib", "glibc-hwcaps", "x86-64-v3", filepath.Base(library))
	if err := os.MkdirAll(filepath.Dir(variant), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(library, variant); err != nil {
		t.Fatal(err)
	}
	libs, _, err := linuxNativeRequirements(root)
	if err != nil || !slices.Contains(libs, filepath.Base(library)) {
		t.Fatalf("base worker needs host fallback: %v, %v", libs, err)
	}
}
