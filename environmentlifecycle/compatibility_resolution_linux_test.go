//go:build linux

package environmentlifecycle

import (
	"debug/elf"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestLinuxNativeRequirementsFollowLoaderSearch(t *testing.T) {
	for _, tc := range []struct {
		name, rpath, activation, libraryDirectory string
		required, broken, run                     bool
		mutate                                    string
	}{
		{name: "unreachable basename", libraryDirectory: "hidden", required: true},
		{name: "prefix lib is not a default search directory", libraryDirectory: "lib", required: true},
		{name: "origin RUNPATH", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", run: true},
		{name: "origin RPATH", rpath: "old:$ORIGIN/../lib", libraryDirectory: "lib", run: true},
		{name: "recorded activation", activation: "lib", libraryDirectory: "lib", run: true},
		{name: "unsupported origin token", rpath: "$ORIGIN_UNKNOWN/../lib", libraryDirectory: "lib", required: true},
		{name: "origin braces", rpath: "${ORIGIN}/../lib", libraryDirectory: "lib", run: true},
		{name: "first configured directory wins", rpath: "$ORIGIN/../lib:/unknown", libraryDirectory: "lib", run: true},
		{name: "unknown earlier directory", rpath: "/unknown:$ORIGIN/../lib", libraryDirectory: "lib", required: true, run: true},
		{name: "internal SONAME symlink", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", run: true, mutate: "symlink"},
		{name: "ELF machine mismatch", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", required: true, mutate: "machine"},
		{name: "Linux library names are case sensitive", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", required: true, mutate: "case"},
		{name: "ambient loader path is not artifact evidence", libraryDirectory: "lib", required: true},
		{name: "loader selected non ELF file", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, executable, library := linuxCompatibilityFixture(t, tc.libraryDirectory, tc.rpath, "")
			t.Setenv("LD_LIBRARY_PATH", filepath.Dir(library))
			if tc.activation != "" {
				content, _ := json.Marshal(map[string]string{"LD_LIBRARY_PATH": filepath.Join(root, tc.activation)})
				if err := os.WriteFile(filepath.Join(root, "rcc_activate.json"), content, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.mutate {
			case "symlink":
				if err := os.Rename(library, library+".2"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Base(library)+".2", library); err != nil {
					t.Fatal(err)
				}
			case "machine":
				file, err := elf.Open(library)
				if err != nil {
					t.Fatal(err)
				}
				order := file.ByteOrder
				_ = file.Close()
				content, err := os.ReadFile(library)
				if err != nil {
					t.Fatal(err)
				}
				order.PutUint16(content[18:20], uint16(elf.EM_NONE))
				if err := os.WriteFile(library, content, 0o600); err != nil {
					t.Fatal(err)
				}
			case "case":
				if err := os.Rename(library, filepath.Join(filepath.Dir(library), "LIBRCCFIXTURE.SO.1")); err != nil {
					t.Fatal(err)
				}
			default:
				if tc.broken {
					if err := os.WriteFile(library, []byte("not an ELF library"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			required, _, err := linuxNativeRequirements(root)
			if tc.broken {
				if err == nil {
					t.Fatal("selected invalid bundled ELF was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(required, "libc.so.6") {
				t.Fatalf("legitimate host libc prerequisite missing: %v", required)
			}
			if slices.Contains(required, "librccfixture.so.1") != tc.required {
				t.Fatalf("requirements = %v, want fixture required=%v", required, tc.required)
			}
			command := exec.Command(executable)
			command.Env = []string{"LD_LIBRARY_PATH="}
			if tc.activation != "" {
				command.Env = []string{"LD_LIBRARY_PATH=" + filepath.Join(root, tc.activation)}
			}
			output, runErr := command.CombinedOutput()
			if (runErr == nil) != tc.run {
				t.Fatalf("loader run = %v: %s", runErr, output)
			}
		})
	}
}

func TestLinuxNativeRequirementsCheckBundledVersions(t *testing.T) {
	for _, version := range []string{"FIXTURE_2", "FIXTURE_1", ""} {
		t.Run("provider_"+version, func(t *testing.T) {
			root, executable, library := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "FIXTURE_2")
			compileLinuxCompatibilityLibrary(t, library, version)
			_, _, err := linuxNativeRequirements(root)
			if (err == nil) != (version == "FIXTURE_2") {
				t.Fatalf("provider version %q metadata error = %v", version, err)
			}
			command := exec.Command(executable)
			command.Env = []string{"LD_LIBRARY_PATH="}
			output, runErr := command.CombinedOutput()
			if version == "FIXTURE_1" && (runErr == nil || !strings.Contains(string(output), "FIXTURE_2")) {
				t.Fatalf("version mismatch loader result = %v: %s", runErr, output)
			}
			if version == "FIXTURE_2" && runErr != nil {
				t.Fatalf("compatible loader result = %v: %s", runErr, output)
			}
		})
	}
}

func linuxCompatibilityFixture(t *testing.T, directory, rpath, version string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	library := filepath.Join(root, directory, "librccfixture.so.1")
	compileLinuxCompatibilityLibrary(t, library, version)
	executable := filepath.Join(root, "bin", "check")
	if err := os.MkdirAll(filepath.Dir(executable), 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "main.c")
	if err := os.WriteFile(source, []byte("extern int fixture(void); int main(void) { return fixture() != 42; }"), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments := []string{source, library, "-o", executable}
	if strings.HasPrefix(rpath, "old:") {
		arguments = append(arguments, "-Wl,--disable-new-dtags")
		rpath = strings.TrimPrefix(rpath, "old:")
	}
	if rpath != "" {
		arguments = append(arguments, "-Wl,-rpath,"+rpath)
	}
	runLinuxCompatibilityCompiler(t, arguments...)
	return root, executable, library
}

func compileLinuxCompatibilityLibrary(t *testing.T, library, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(library), 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "fixture.c")
	if err := os.WriteFile(source, []byte("int fixture(void) { return 42; }"), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments := []string{"-shared", "-fPIC", "-nostdlib", source, "-Wl,-soname,librccfixture.so.1", "-o", library}
	if version != "" {
		script := filepath.Join(t.TempDir(), "versions.map")
		if err := os.WriteFile(script, []byte(version+" { global: fixture; local: *; };"), 0o600); err != nil {
			t.Fatal(err)
		}
		arguments = append(arguments, "-Wl,--version-script="+script)
	}
	runLinuxCompatibilityCompiler(t, arguments...)
}

func runLinuxCompatibilityCompiler(t *testing.T, arguments ...string) {
	t.Helper()
	compiler, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("native loader fixture requires a C compiler")
	}
	command := exec.Command(compiler, arguments...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("compile native loader fixture: %v: %s", err, output)
	}
}

func TestLinuxNativeRequirementsSkipWrongClass(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("ELF32/native ELF64 loader fixture requires an amd64 compiler")
	}
	root, executable, library := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../wrong:$ORIGIN/../lib", "")
	wrong := filepath.Join(root, "wrong", filepath.Base(library))
	if err := os.MkdirAll(filepath.Dir(wrong), 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "wrong.c")
	if err := os.WriteFile(source, []byte("int fixture(void) { return 42; }"), 0o600); err != nil {
		t.Fatal(err)
	}
	runLinuxCompatibilityCompiler(t, "-m32", "-shared", "-fPIC", "-nostdlib", source, "-Wl,-soname,librccfixture.so.1", "-o", wrong)
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("loader cannot run mixed-class fixture: %v: %s", err, output)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil {
		t.Fatalf("rejects loader-working mixed-class search path: %v", err)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("usable native library not resolved after wrong-class candidate: %v", required)
	}
}

func TestLinuxNativeRequirementsSkipWrongMachine(t *testing.T) {
	root, executable, library := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../wrong:$ORIGIN/../lib", "")
	wrong := filepath.Join(root, "wrong", filepath.Base(library))
	if err := os.MkdirAll(filepath.Dir(wrong), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := elf.Open(library)
	if err != nil {
		t.Fatal(err)
	}
	order, machine := file.ByteOrder, file.Machine
	_ = file.Close()
	content, err := os.ReadFile(library)
	if err != nil {
		t.Fatal(err)
	}
	foreign := elf.EM_AARCH64
	if machine == foreign {
		foreign = elf.EM_X86_64
	}
	order.PutUint16(content[18:20], uint16(foreign))
	if err := os.WriteFile(wrong, content, 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("loader cannot run wrong-machine search fixture: %v: %s", err, output)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil {
		t.Fatalf("rejects loader-working wrong-machine search path: %v", err)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("usable native library not resolved after wrong-machine candidate: %v", required)
	}
}

func TestLinuxNativeRequirementsSymlinkExecutableResolvesOriginFromTarget(t *testing.T) {
	root, executable, _ := linuxCompatibilityFixture(t, "lib", "old:$ORIGIN/../lib", "")
	alias := filepath.Join(root, "nested", "bin", "check-alias")
	if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
		t.Fatal(err)
	}
	relTarget, err := filepath.Rel(filepath.Dir(alias), executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relTarget, alias); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(alias)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, runErr := command.CombinedOutput(); runErr != nil {
		t.Fatalf("loader failed on symlinked executable: %v: %s", runErr, output)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil {
		t.Fatalf("linuxNativeRequirements failed: %v", err)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("bundled library via symlinked executable $ORIGIN falsely marked external: %v", required)
	}
}

func TestLinuxNativeRequirementsFallBackToProgramHeaderDynamic(t *testing.T) {
	root, executable, _ := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "")
	file, err := elf.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	order := file.ByteOrder
	shoff := int64(0)
	shentsize := 0
	shnum := 0
	dynIdx := -1
	for i, sec := range file.Sections {
		if sec.Type == elf.SHT_DYNAMIC {
			dynIdx = i
			break
		}
	}
	_ = file.Close()
	if dynIdx < 0 {
		t.Skip("fixture has no SHT_DYNAMIC section")
	}
	raw, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	shoff = int64(order.Uint64(raw[40:48]))
	shentsize = int(order.Uint16(raw[58:60]))
	shnum = int(order.Uint16(raw[60:62]))
	if dynIdx >= shnum {
		t.Fatalf("invalid section index %d >= %d", dynIdx, shnum)
	}
	// Corrupt SHT_DYNAMIC sh_offset past EOF (matching patchelf-damaged Conda binaries)
	// while leaving PT_DYNAMIC program header intact.
	secBase := int(shoff) + dynIdx*shentsize
	order.PutUint64(raw[secBase+24:secBase+32], uint64(len(raw)+4096))
	if err := os.WriteFile(executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil {
		t.Fatalf("valid PT_DYNAMIC fallback failed when SHT_DYNAMIC was damaged: %v", err)
	}
	if !slices.Contains(required, "libc.so.6") {
		t.Fatalf("expected libc.so.6 via PT_DYNAMIC fallback, got %v", required)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("bundled library via PT_DYNAMIC fallback falsely marked external: %v", required)
	}
}

func TestLinuxNativeRequirementsSemicolonLDLibraryPathAndSymlinkDotDot(t *testing.T) {
	// Semicolon-separated recorded LD_LIBRARY_PATH (glibc dl-load.c supports both ':' and ';').
	root, executable, _ := linuxCompatibilityFixture(t, "extra", "", "")
	content, _ := json.Marshal(map[string]string{"LD_LIBRARY_PATH": filepath.Join(root, "unused") + ";" + filepath.Join(root, "extra")})
	if err := os.WriteFile(filepath.Join(root, "rcc_activate.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil {
		t.Fatalf("semicolon LD_LIBRARY_PATH failed: %v", err)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("semicolon LD_LIBRARY_PATH missed bundled library: %v", required)
	}
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH=" + filepath.Join(root, "unused") + ";" + filepath.Join(root, "extra")}
	if output, runErr := command.CombinedOutput(); runErr != nil {
		t.Fatalf("loader failed with semicolon LD_LIBRARY_PATH: %v: %s", runErr, output)
	}

	// Symlink before '..' in RUNPATH: $ORIGIN/../alias/../lib where alias -> nested/deep resolves to nested/lib, not root/lib.
	root2, executable2, realLib := linuxCompatibilityFixture(t, filepath.Join("nested", "lib"), "$ORIGIN/../alias/../lib", "")
	deepDir := filepath.Join(root2, "nested", "deep")
	if err := os.MkdirAll(deepDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("nested", "deep"), filepath.Join(root2, "alias")); err != nil {
		t.Fatal(err)
	}
	// Put an invalid unused decoy in root2/lib — lexical cleaning would wrongly pick it and error!
	if err := os.MkdirAll(filepath.Join(root2, "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root2, "lib", filepath.Base(realLib)), []byte("invalid unused decoy"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd2 := exec.Command(executable2)
	cmd2.Env = []string{"LD_LIBRARY_PATH="}
	if output, runErr := cmd2.CombinedOutput(); runErr != nil {
		t.Fatalf("loader failed on symlink/.. fixture: %v: %s", runErr, output)
	}
	required2, _, err := linuxNativeRequirements(root2)
	if err != nil {
		t.Fatalf("symlink/.. fixture failed: %v", err)
	}
	if slices.Contains(required2, "librccfixture.so.1") {
		t.Fatalf("symlink/.. fixture missed bundled library: %v", required2)
	}
}
