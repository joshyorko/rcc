package conda

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
)

var fixtureNativeLibraries = []string{"librcc313_native.so.1", "librcc313_dependency.so.1"}

func nativeFixture(t *testing.T) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("native loader regression requires a C compiler")
	}
	root := t.TempDir()
	prefix := filepath.Join(root, "h-native-test")
	for _, dir := range []string{"lib", "bin"} {
		if err := os.MkdirAll(filepath.Join(prefix, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	build := func(args ...string) {
		t.Helper()
		cmd := exec.Command(cc, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cc: %v: %s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(prefix, "identity.yaml"), []byte("rcc:\n  linux-native-libraries: [librcc313_native.so.1, librcc313_dependency.so.1]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(prefix, "lib")
	build("-shared", "-fPIC", "-Wl,-soname,"+fixtureNativeLibraries[1], "testdata/native_libraries/dependency.c", "-o", filepath.Join(lib, fixtureNativeLibraries[1]+".0"))
	if err := os.Symlink(fixtureNativeLibraries[1]+".0", filepath.Join(lib, fixtureNativeLibraries[1])); err != nil {
		t.Fatal(err)
	}
	build("-shared", "-fPIC", "-Wl,-soname,"+fixtureNativeLibraries[0], "testdata/native_libraries/library.c", "-L"+lib, "-l:"+fixtureNativeLibraries[1], "-o", filepath.Join(lib, fixtureNativeLibraries[0]))
	for _, name := range []string{"without-runpath", "with-runpath"} {
		args := []string{"testdata/native_libraries/consumer.c", "-L" + lib, "-Wl,-rpath-link," + lib, "-l:" + fixtureNativeLibraries[0], "-ldl", "-o", filepath.Join(prefix, "bin", name)}
		if name == "with-runpath" {
			args = append(args, "-Wl,--enable-new-dtags,-rpath,$ORIGIN/../lib")
		}
		build(args...)
	}
	return prefix
}

func runNativeFixture(prefix, name string, environment []string) (string, error) {
	cmd := exec.Command(filepath.Join(prefix, "bin", name))
	cmd.Env = environment
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestNativeLibraryPolicyResolutionAndRelocation(t *testing.T) {
	prefix := nativeFixture(t)
	clean := []string{"PATH=/usr/bin:/bin"}
	if out, err := runNativeFixture(prefix, "without-runpath", clean); err == nil || !strings.Contains(out, fixtureNativeLibraries[0]) {
		t.Fatalf("negative control: %v %s", err, out)
	}
	// RUNPATH on the consumer finds its direct dependency, but does not propagate
	// to that library's transitive dependencies. The DSO needs its own RUNPATH.
	if out, err := runNativeFixture(prefix, "with-runpath", clean); err == nil || !strings.Contains(out, fixtureNativeLibraries[1]) {
		t.Fatalf("transitive negative control: %v %s", err, out)
	}
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"fresh", "warm", "relocated"} {
		t.Run(phase, func(t *testing.T) {
			if phase == "relocated" {
				relocated := filepath.Join(t.TempDir(), "consumer-prefix")
				if err := os.Rename(prefix, relocated); err != nil {
					t.Fatal(err)
				}
				prefix = relocated
			}
			environment, err := NativeLibraryEnvironment(prefix, clean)
			if err != nil {
				t.Fatal(err)
			}
			out, err := runNativeFixture(prefix, "without-runpath", environment)
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if strings.Count(out, filepath.Join(prefix, nativeLibraryDirectory)) != 2 || !strings.HasPrefix(out, "313\n") {
				t.Fatalf("actual direct/transitive resolution: %s", out)
			}
		})
	}
}

func TestNativeLibraryPolicyPostInstallAndProviderIsolation(t *testing.T) {
	prefix := nativeFixture(t)
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	if out, _, err := LiveCapture(prefix, "without-runpath"); err == nil {
		t.Fatalf("provider probe unexpectedly inherited runtime policy: %s", out)
	}
	var output bytes.Buffer
	ok, fatal := postInstallLayer("synthetic", []string{"without-runpath"}, prefix, common.Stopwatch("test"), &output, true)
	if !ok || fatal || !strings.Contains(output.String(), "313\n") {
		t.Fatalf("post-install: %v %v %s", ok, fatal, output.String())
	}
}

func TestNativeLibraryPolicyRejectsUnsafeInputs(t *testing.T) {
	for _, name := range []string{"../libfoo.so.1", "/libfoo.so.1", "libfoo.so.1:.", "libc.so.6", "libm.so.6", "ld-linux.so.2", "libnss_files.so.2"} {
		if err := validateNativeLibraries([]string{name}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if err := validateNativeLibraries([]string{fixtureNativeLibraries[0], fixtureNativeLibraries[0]}); err == nil {
		t.Fatal("accepted duplicate")
	}
	for _, test := range []string{"missing", "outside-alias", "wrong-soname", "extra-search-entry", "replaced-search-link", "malformed-policy", "separator", "semicolon", "token", "policy-symlink", "missing-policy"} {
		t.Run(test, func(t *testing.T) {
			prefix := nativeFixture(t)
			if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
				t.Fatal(err)
			}
			lib := filepath.Join(prefix, "lib", fixtureNativeLibraries[0])
			switch test {
			case "missing":
				os.Remove(lib)
			case "outside-alias":
				outside := filepath.Join(t.TempDir(), "library")
				body, _ := os.ReadFile(lib)
				os.WriteFile(outside, body, 0644)
				os.Remove(lib)
				os.Symlink(outside, lib)
			case "wrong-soname":
				body, _ := os.ReadFile(filepath.Join(prefix, "lib", fixtureNativeLibraries[1]))
				os.WriteFile(lib, body, 0644)
			case "extra-search-entry":
				os.WriteFile(filepath.Join(prefix, nativeLibraryDirectory, "libunexpected.so.1"), []byte("unexpected"), 0644)
			case "replaced-search-link":
				link := filepath.Join(prefix, nativeLibraryDirectory, fixtureNativeLibraries[0])
				os.Remove(link)
				os.Symlink(lib, link)
			case "malformed-policy":
				os.WriteFile(filepath.Join(prefix, nativeLibraryPolicyFile), []byte("null"), 0644)
			case "policy-symlink":
				policy := filepath.Join(prefix, nativeLibraryPolicyFile)
				body, _ := os.ReadFile(policy)
				outside := filepath.Join(t.TempDir(), "policy")
				os.WriteFile(outside, body, 0644)
				os.Remove(policy)
				os.Symlink(outside, policy)
			case "missing-policy":
				os.Remove(filepath.Join(prefix, nativeLibraryPolicyFile))
			case "separator", "semicolon", "token":
				suffix := map[string]string{"separator": ":unsafe", "semicolon": ";unsafe", "token": "$ORIGIN"}[test]
				moved := prefix + suffix
				if err := os.Rename(prefix, moved); err != nil {
					t.Fatal(err)
				}
				prefix = moved
			}
			if _, err := NativeLibraryEnvironment(prefix, nil); err == nil {
				t.Fatal("unsafe runtime accepted")
			}
		})
	}
}

func TestNativeLibraryPolicyInheritanceAndLegacy(t *testing.T) {
	input := []string{"LD_LIBRARY_PATH=.:/untrusted:", "LD_PRELOAD=/untrusted.so", "LD_AUDIT=/audit.so", "LD_DEBUG=all", "GLIBC_TUNABLES=glibc.rtld.enable_secure=0", "KEEP=value"}
	legacy := t.TempDir()
	got, err := NativeLibraryEnvironment(legacy, input)
	if err != nil || !reflect.DeepEqual(got, input) {
		t.Fatalf("legacy changed: %v %v", got, err)
	}
	prefix := nativeFixture(t)
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	got, err = NativeLibraryEnvironment(prefix, input)
	want := []string{"KEEP=value", "LD_LIBRARY_PATH=" + filepath.Join(prefix, nativeLibraryDirectory)}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("loader inheritance: %v %v", got, err)
	}
	if !strings.HasPrefix(input[0], "LD_LIBRARY_PATH=.") {
		t.Fatal("mutated caller environment")
	}
}

func TestNativeLibraryPolicyIdentityAndFreeze(t *testing.T) {
	manifest := []byte("dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  linux-native-libraries: [librcc313_native.so.1]\n  layers:\n    - provider: rattler\n      channels: [local]\n      packages: [demo=1]\n")
	env, err := CondaYamlFrom(manifest)
	if err != nil {
		t.Fatal(err)
	}
	with, err := env.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	frozen := env.FreezeDependencies(dependencies{{Name: "demo", Version: "1", Origin: "conda"}})
	body, err := frozen.AsYaml()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := CondaYamlFrom([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded.ProviderPlan.LinuxNativeLibraries, env.ProviderPlan.LinuxNativeLibraries) {
		t.Fatal("freeze dropped policy")
	}
	env.ProviderPlan.LinuxNativeLibraries = nil
	without, err := env.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(with, without) {
		t.Fatal("native policy reused old restore keys")
	}
}

func TestNativeLibraryPolicyTransitiveBoundary(t *testing.T) {
	prefix := nativeFixture(t)
	lib := filepath.Join(prefix, "lib")
	// Only the direct library is declared. An unqualified transitive dependency
	// must not be found merely because it is installed beside that library.
	if err := os.WriteFile(filepath.Join(prefix, "identity.yaml"), []byte("rcc:\n  linux-native-libraries: [librcc313_native.so.1]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries[:1]); err != nil {
		t.Fatal(err)
	}
	environment, err := NativeLibraryEnvironment(prefix, []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runNativeFixture(prefix, "without-runpath", environment); err == nil || !strings.Contains(out, fixtureNativeLibraries[1]) {
		t.Fatalf("undeclared transitive dependency: %v %s", err, out)
	}
	// The DSO's own search metadata is outside LD_LIBRARY_PATH's control. Retain
	// this counterexample: the selective directory is not a resolution sandbox.
	cc, _ := exec.LookPath("cc")
	cmd := exec.Command(cc, "-shared", "-fPIC", "-Wl,-soname,"+fixtureNativeLibraries[0], "-Wl,--enable-new-dtags,-rpath,$ORIGIN/../lib", "testdata/native_libraries/library.c", "-L"+lib, "-l:"+fixtureNativeLibraries[1], "-o", filepath.Join(lib, fixtureNativeLibraries[0]))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cc: %v %s", err, out)
	}
	out, err := runNativeFixture(prefix, "without-runpath", environment)
	if err != nil || !strings.Contains(out, filepath.Join(prefix, nativeLibraryDirectory)+"/../lib") {
		t.Fatalf("RUNPATH counterexample: %v %s", err, out)
	}
	t.Logf("RUNPATH counterexample (undeclared transitive resolution):\n%s", out)
}

func TestNativeLibraryPolicyReservedPathsCannotOptIn(t *testing.T) {
	for _, names := range [][]string{nil, fixtureNativeLibraries} {
		for _, reserved := range []string{nativeLibraryDirectory, nativeLibraryPolicyFile} {
			prefix := nativeFixture(t)
			outside := filepath.Join(t.TempDir(), "sentinel")
			if err := os.WriteFile(outside, []byte("unchanged"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(prefix, reserved)); err != nil {
				t.Fatal(err)
			}
			if err := prepareNativeLibraries(prefix, names); err == nil {
				t.Fatal("package-supplied reserved path accepted")
			}
			if content, err := os.ReadFile(outside); err != nil || string(content) != "unchanged" {
				t.Fatal("reserved path overwrote external file")
			}
		}
	}
}

func TestNativeLibraryPolicyHostShadowControl(t *testing.T) {
	prefix := nativeFixture(t)
	host := t.TempDir()
	for _, name := range fixtureNativeLibraries {
		body, err := os.ReadFile(filepath.Join(prefix, "lib", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(host, name), body, 0755); err != nil {
			t.Fatal(err)
		}
	}
	inherited := []string{"PATH=/usr/bin:/bin", "LD_LIBRARY_PATH=" + host, "LD_PRELOAD=" + filepath.Join(host, fixtureNativeLibraries[1])}
	out, err := runNativeFixture(prefix, "without-runpath", inherited)
	if err != nil || strings.Count(out, host) != 2 {
		t.Fatalf("host-present control: %v %s", err, out)
	}
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	environment, err := NativeLibraryEnvironment(prefix, inherited)
	if err != nil {
		t.Fatal(err)
	}
	out, err = runNativeFixture(prefix, "without-runpath", environment)
	if err != nil || strings.Contains(out, host) || strings.Count(out, filepath.Join(prefix, nativeLibraryDirectory)) != 2 {
		t.Fatalf("opt-in shadow resolution: %v %s", err, out)
	}
}

func TestNativeLibraryPolicyCannotSelfEnableOrLoseDeclaration(t *testing.T) {
	prefix := nativeFixture(t)
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "identity.yaml"), []byte("dependencies: [python]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NativeLibraryEnvironment(prefix, nil); err == nil {
		t.Fatal("package policy self-enabled in a legacy environment")
	}
	prefix = nativeFixture(t)
	if _, err := NativeLibraryEnvironment(prefix, nil); err == nil {
		t.Fatal("missing declared policy silently ignored")
	}
}

func TestNativeLibraryPolicyRestoredProviderLayerIdentity(t *testing.T) {
	prefix := nativeFixture(t)
	if err := os.WriteFile(filepath.Join(prefix, "identity.yaml"), []byte("rcc-provider-layer-v1:synthetic-restore-key"), 0644); err != nil {
		t.Fatal(err)
	}
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler", Version: "0.1.0", Channels: []string{"local"}, Packages: []string{"synthetic=1"}}}, LinuxNativeLibraries: fixtureNativeLibraries}, PostInstall: []string{"without-runpath"}}
	var output bytes.Buffer
	ok, fatal, _, _ := providerPlanLayers(env, prefix, &output, SkipError+1, nil, false)
	if !ok || fatal || !strings.Contains(output.String(), "313\n") {
		t.Fatalf("restored layer post-install: %v %v %s", ok, fatal, output.String())
	}
	declared, err := declaredNativeLibraries(prefix)
	if err != nil || !reflect.DeepEqual(declared, fixtureNativeLibraries) {
		t.Fatalf("full runtime identity: %v %v", declared, err)
	}
}

func TestNativeLibraryPolicyPreservesRunpathAlternativeAndScopesOrigin(t *testing.T) {
	prefix := nativeFixture(t)
	lib := filepath.Join(prefix, "lib")
	nested := filepath.Join(lib, "nested")
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(lib, fixtureNativeLibraries[1]))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, fixtureNativeLibraries[1]), body, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(lib, fixtureNativeLibraries[1])); err != nil {
		t.Fatal(err)
	}
	cc, _ := exec.LookPath("cc")
	cmd := exec.Command(cc, "-shared", "-fPIC", "-Wl,-soname,"+fixtureNativeLibraries[0], "-Wl,--enable-new-dtags,-rpath,$ORIGIN/nested", "testdata/native_libraries/library.c", "-L"+nested, "-l:"+fixtureNativeLibraries[1], "-o", filepath.Join(lib, fixtureNativeLibraries[0]))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cc: %v %s", err, out)
	}
	// Fully relative RUNPATH is a valid alternative without RCC loader changes.
	clean := []string{"PATH=/usr/bin:/bin"}
	out, err := runNativeFixture(prefix, "with-runpath", clean)
	if err != nil || !strings.Contains(out, "/lib/nested/") {
		t.Fatalf("relative RUNPATH positive control: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(prefix, "identity.yaml"), []byte("rcc:\n  linux-native-libraries: [librcc313_native.so.1]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries[:1]); err != nil {
		t.Fatal(err)
	}
	environment, err := NativeLibraryEnvironment(prefix, clean)
	if err != nil {
		t.Fatal(err)
	}
	// glibc derives $ORIGIN from the selective load path, so this DSO layout is
	// explicitly outside the initial opt-in qualification; no fallback to lib/.
	if out, err := runNativeFixture(prefix, "without-runpath", environment); err == nil || !strings.Contains(out, fixtureNativeLibraries[1]) {
		t.Fatalf("origin limitation: %v %s", err, out)
	}
}

func TestNativeLibraryPolicyLegacyPostInstallCannotSelfEnable(t *testing.T) {
	prefix := nativeFixture(t)
	if err := prepareNativeLibraries(prefix, fixtureNativeLibraries); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	ok, fatal := postInstallLayer("legacy", []string{"without-runpath"}, prefix, common.Stopwatch("test"), &output, false)
	if ok || !fatal || !strings.Contains(output.String(), "reserved") {
		t.Fatalf("legacy post-install accepted package policy: %v %v %s", ok, fatal, output.String())
	}
}

func TestNativeLibraryIdentityRewriteRejectsSymlink(t *testing.T) {
	prefix := nativeFixture(t)
	outside := filepath.Join(t.TempDir(), "sentinel")
	if err := os.WriteFile(outside, []byte("unchanged"), 0644); err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(prefix, "identity.yaml")
	if err := os.Remove(identity); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, identity); err != nil {
		t.Fatal(err)
	}
	if err := writeNativeLibraryIdentity(prefix, []byte("replacement")); err == nil {
		t.Fatal("followed identity symlink")
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "unchanged" {
		t.Fatal("identity rewrite changed outside file")
	}
}
