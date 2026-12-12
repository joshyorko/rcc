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
		{name: "empty activation", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", run: true, mutate: "empty-activation"},
		{name: "activation origin", activation: "$ORIGIN/../lib", libraryDirectory: "lib", run: true},
		{name: "internal file blocks subdirectory", rpath: "$ORIGIN/../notadir/sub:$ORIGIN/../lib", libraryDirectory: "lib", run: true, mutate: "notadir"},
		{name: "unsupported origin token", rpath: "$ORIGIN_UNKNOWN/../lib", libraryDirectory: "lib", required: true},
		{name: "origin braces", rpath: "${ORIGIN}/../lib", libraryDirectory: "lib", run: true},
		{name: "first configured directory wins", rpath: "$ORIGIN/../lib:/unknown", libraryDirectory: "lib", run: true},
		{name: "internal regular file before library directory", rpath: "$ORIGIN/../notadir:$ORIGIN/../lib", libraryDirectory: "lib", run: true, mutate: "notadir"},
		{name: "host directory before artifact directory", rpath: "/unknown:$ORIGIN/../lib", libraryDirectory: "lib", run: true, required: true},
		{name: "empty RPATH entry before artifact directory", rpath: "old::$ORIGIN/../lib", libraryDirectory: "lib", run: true, required: true},
		{name: "internal SONAME symlink", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", run: true, mutate: "symlink"},
		{name: "ELF machine mismatch", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", required: true, mutate: "machine"},
		{name: "Linux library names are case sensitive", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", required: true, mutate: "case"},
		{name: "ambient loader path is not artifact evidence", libraryDirectory: "lib", required: true},
		{name: "loader selected non ELF file", rpath: "$ORIGIN/../lib", libraryDirectory: "lib", broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, executable, library := linuxCompatibilityFixture(t, tc.libraryDirectory, tc.rpath, "")
			t.Setenv("LD_LIBRARY_PATH", filepath.Dir(library))
			activation := tc.activation
			if activation == "lib" {
				activation = filepath.Join(root, activation)
			}
			if activation != "" || tc.mutate == "empty-activation" {
				content, _ := json.Marshal(map[string]string{"LD_LIBRARY_PATH": activation})
				if err := os.WriteFile(filepath.Join(root, "rcc_activate.json"), content, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.mutate {
			case "notadir":
				if err := os.WriteFile(filepath.Join(root, "notadir"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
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
			command.Env = []string{"LD_LIBRARY_PATH=" + activation}
			output, runErr := command.CombinedOutput()
			if (runErr == nil) != tc.run {
				t.Fatalf("loader run = %v: %s", runErr, output)
			}
		})
	}
}

// glibc selects the first library even when a bundled copy comes later.
func TestLinuxExternalDirectoryShadowsBundle(t *testing.T) {
	external := t.TempDir()
	root, executable, library := linuxCompatibilityFixture(t, "lib", external+":$ORIGIN/../lib", "")
	source := filepath.Join(t.TempDir(), "external.c")
	if err := os.WriteFile(source, []byte("int fixture(void){return 0;}"), 0600); err != nil {
		t.Fatal(err)
	}
	runLinuxCompatibilityCompiler(t, "-shared", "-fPIC", source, "-o", filepath.Join(external, filepath.Base(library)))
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if err := command.Run(); command.ProcessState == nil || command.ProcessState.ExitCode() != 1 {
		t.Fatalf("loader did not select external function: %v", err)
	}
	requirements, _, err := linuxNativeRequirements(root)
	if err != nil || !slices.Contains(requirements, filepath.Base(library)) {
		t.Fatalf("shadowed dependency omitted: %v, %v", requirements, err)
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

func TestLinuxNonExecutableIsNotAProcessRoot(t *testing.T) {
	root, app, lib := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "FIXTURE_2")
	compileLinuxCompatibilityLibrary(t, lib, "FIXTURE_1")
	if err := os.Chmod(app, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := linuxNativeRequirements(root); err != nil {
		t.Fatalf("non-executable fixture contributed an invalid process: %v", err)
	}
	if err := os.Chmod(app, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lib, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := linuxNativeRequirements(root); err == nil || !strings.Contains(err.Error(), "FIXTURE_2") {
		t.Fatalf("executable's incompatible non-executable dependency was missed: %v", err)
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

func TestLinuxNativeRequirementsUseProgramHeaderDynamic(t *testing.T) {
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
		t.Fatalf("valid PT_DYNAMIC rejected when SHT_DYNAMIC was damaged: %v", err)
	}
	if !slices.Contains(required, "libc.so.6") {
		t.Fatalf("expected libc.so.6 via PT_DYNAMIC, got %v", required)
	}
	if slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("bundled library via PT_DYNAMIC falsely marked external: %v", required)
	}
	// Without section headers the loader still uses PT_DYNAMIC.
	order.PutUint64(raw[40:48], 0)
	order.PutUint16(raw[60:62], 0)
	order.PutUint16(raw[62:64], 0)
	if err := os.WriteFile(executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("loader rejected section-stripped fixture: %v: %s", err, output)
	}
	required, _, err = linuxNativeRequirements(root)
	if err != nil || !slices.Contains(required, "libc.so.6") || slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("section-stripped requirements = %v, %v", required, err)
	}
}

// patchelf can leave the dynamic string table spanning adjacent PT_LOAD
// segments, as in python-build-standalone interpreters.
func TestLinuxNativeRequirementsReadDynamicStringsAcrossSegments(t *testing.T) {
	root, executable, _ := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "")
	file, err := elf.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	strtab, _ := file.DynValue(elf.DT_STRTAB)
	strsz, _ := file.DynValue(elf.DT_STRSZ)
	class, order := file.Class, file.ByteOrder
	_ = file.Close()
	if class != elf.ELFCLASS64 || len(strtab) != 1 || len(strsz) != 1 || strsz[0] < 2 {
		t.Skip("fixture is not a 64-bit ELF with one dynamic string table")
	}
	original, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	split := strtab[0] + strsz[0]/2
	rewrite := func(gap, overlap uint64) []byte {
		raw := slices.Clone(original)
		phoff, phentsize, phnum := order.Uint64(raw[32:40]), uint64(order.Uint16(raw[54:56])), uint64(order.Uint16(raw[56:58]))
		header := func(index uint64) []byte { return raw[phoff+index*phentsize : phoff+(index+1)*phentsize] }
		load, spare := -1, -1
		for index := uint64(0); index < phnum; index++ {
			entry := header(index)
			kind, vaddr, filesz := elf.ProgType(order.Uint32(entry[0:4])), order.Uint64(entry[16:24]), order.Uint64(entry[32:40])
			if kind == elf.PT_LOAD && vaddr <= split && split < vaddr+filesz {
				load = int(index)
			} else if kind == elf.PT_GNU_STACK || kind == elf.PT_NOTE {
				spare = int(index)
			}
		}
		if load < 0 || spare < 0 {
			t.Skip("fixture has no splittable PT_LOAD and spare program header")
		}
		first, second := header(uint64(load)), header(uint64(spare))
		copy(second, first)
		head := split - order.Uint64(first[16:24])
		order.PutUint64(second[8:16], order.Uint64(first[8:16])+head+gap)
		order.PutUint64(second[16:24], split+gap)
		order.PutUint64(second[24:32], split+gap)
		order.PutUint64(second[32:40], order.Uint64(first[32:40])-head-gap)
		order.PutUint64(second[40:48], order.Uint64(first[40:48])-head-gap)
		order.PutUint64(second[48:56], 1)
		order.PutUint64(first[32:40], head+overlap)
		order.PutUint64(first[40:48], head+overlap)
		return raw
	}
	if err := os.WriteFile(executable, rewrite(0, 0), 0o700); err != nil {
		t.Fatal(err)
	}
	required, _, err := linuxNativeRequirements(root)
	if err != nil || !slices.Contains(required, "libc.so.6") || slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("split string table requirements = %v, %v", required, err)
	}
	if err := os.WriteFile(executable, rewrite(0, 1), 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("loader rejected overlapping file-backed segments: %v: %s", err, output)
	}
	required, _, err = linuxNativeRequirements(root)
	if err != nil || !slices.Contains(required, "libc.so.6") || slices.Contains(required, "librccfixture.so.1") {
		t.Fatalf("overlapping string table requirements = %v, %v", required, err)
	}
	if err := os.WriteFile(executable, rewrite(1, 0), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := linuxNativeRequirements(root); err == nil || !strings.Contains(err.Error(), "not loadable") {
		t.Fatalf("string table with an unmapped byte was accepted: %v", err)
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

// Each case is checked against the real loader first; the loader outcome is
// the oracle for whether the host must provide libfoo.so.1.
func TestLinuxNativeRequirementsInheritedRPATHMatchesLoader(t *testing.T) {
	source := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(source, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	foo := write("foo.c", "int foo(void){return 7;}")
	plug := write("plug.c", "int foo(void); int plug(void){return foo();}")
	host := write("host.c", "#include <dlfcn.h>\nint main(int c,char**v){void*h=dlopen(v[1],RTLD_NOW);if(!h)return 3;int(*p)(void)=(int(*)(void))dlsym(h,\"plug\");return p()==7?0:1;}")
	leaf := write("leaf.c", "int main(void){return 0;}")
	loader := write("loader.c", "#include <dlfcn.h>\nint load(const char*p){void*h=dlopen(p,RTLD_NOW);if(!h)return 3;int(*f)(void)=(int(*)(void))dlsym(h,\"plug\");return f()==7?0:1;}")
	host3 := write("host3.c", "int load(const char*); int main(int c,char**v){return load(v[1]);}")
	mid := write("mid.c", "int foo(void); int mid(void){return foo();}")
	app := write("app.c", "int mid(void); int main(void){return mid()==7?0:1;}")
	mainSource := write("main.c", "int foo(void); int main(void){return foo()==7?0:1;}")
	const rpath = "-Wl,--disable-new-dtags,-rpath,"
	compile := func(t *testing.T, out string, arguments ...string) string {
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			t.Fatal(err)
		}
		runLinuxCompatibilityCompiler(t, append(arguments, "-o", out)...)
		return out
	}
	libfoo := func(t *testing.T, root string) {
		compile(t, filepath.Join(root, "lib/libfoo.so.1"), "-shared", "-fPIC", foo, "-Wl,-soname,libfoo.so.1")
	}
	plugin := func(t *testing.T, root string, extra ...string) string {
		return compile(t, filepath.Join(root, "plugins/plug.so"), append([]string{"-shared", "-fPIC", plug, "-L" + filepath.Join(root, "lib"), "-l:libfoo.so.1"}, extra...)...)
	}
	hostIn := func(t *testing.T, root, name, flag string) string {
		arguments := []string{host, "-ldl"}
		if flag != "" {
			arguments = append(arguments, flag)
		}
		return compile(t, filepath.Join(root, "bin", name), arguments...)
	}
	type run struct {
		argv []string
		ok   bool
	}
	for _, tc := range []struct {
		name     string
		build    func(t *testing.T, root string) []run
		required bool
	}{
		{"plugin cannot borrow a library's RPATH", func(t *testing.T, root string) []run {
			libfoo(t, root)
			compile(t, filepath.Join(root, "other/libb.so"), "-shared", "-fPIC", mid, "-L"+filepath.Join(root, "lib"), "-l:libfoo.so.1", rpath+"$ORIGIN/../lib")
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../other"), plugin(t, root)}, false}}
		}, true},
		{"dlopen plugin inherits its only program's RPATH", func(t *testing.T, root string) []run {
			libfoo(t, root)
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../lib"), plugin(t, root)}, true}}
		}, false},
		{"second loading program without RPATH", func(t *testing.T, root string) []run {
			libfoo(t, root)
			p := plugin(t, root)
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../lib"), p}, true}, {[]string{hostIn(t, root, "host2", ""), p}, false}}
		}, true},
		{"leaf program cannot load environment objects", func(t *testing.T, root string) []run {
			libfoo(t, root)
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../lib"), plugin(t, root)}, true}, {[]string{compile(t, filepath.Join(root, "bin/leaf"), leaf)}, true}}
		}, false},
		{"program loading through an environment library", func(t *testing.T, root string) []run {
			libfoo(t, root)
			h := hostIn(t, root, "host", rpath+"$ORIGIN/../lib")
			compile(t, filepath.Join(root, "lib2/libloader.so"), "-shared", "-fPIC", loader, "-ldl")
			h3 := compile(t, filepath.Join(root, "bin/host3"), host3, "-L"+filepath.Join(root, "lib2"), "-l:libloader.so", rpath+"$ORIGIN/../lib2")
			p := plugin(t, root)
			return []run{{[]string{h, p}, true}, {[]string{h3, p}, false}}
		}, true},
		{"non-executable program file is not a loader", func(t *testing.T, root string) []run {
			libfoo(t, root)
			fixture := hostIn(t, root, "fixture.elf", "")
			if err := os.Chmod(fixture, 0o644); err != nil {
				t.Fatal(err)
			}
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../lib"), plugin(t, root)}, true}}
		}, false},
		{"needed library inherits program RPATH", func(t *testing.T, root string) []run {
			libfoo(t, root)
			compile(t, filepath.Join(root, "lib/libmid.so"), "-shared", "-fPIC", mid, "-L"+filepath.Join(root, "lib"), "-l:libfoo.so.1")
			return []run{{[]string{compile(t, filepath.Join(root, "bin/app"), app, "-L"+filepath.Join(root, "lib"), "-l:libmid.so", rpath+"$ORIGIN/../lib")}, true}}
		}, false},
		{"RUNPATH plugin does not inherit", func(t *testing.T, root string) []run {
			libfoo(t, root)
			return []run{{[]string{hostIn(t, root, "host", rpath+"$ORIGIN/../lib"), plugin(t, root, "-Wl,--enable-new-dtags,-rpath,$ORIGIN/nowhere")}, false}}
		}, true},
		{"program cannot borrow another program's RPATH", func(t *testing.T, root string) []run {
			libfoo(t, root)
			compile(t, filepath.Join(root, "bin/other"), mainSource, "-L"+filepath.Join(root, "lib"), "-l:libfoo.so.1", rpath+"$ORIGIN/../lib")
			return []run{{[]string{compile(t, filepath.Join(root, "bin/bare"), mainSource, "-L"+filepath.Join(root, "lib"), "-l:libfoo.so.1")}, false}}
		}, true},
		{"shared object opened through alias keeps alias origin", func(t *testing.T, root string) []run {
			libfoo(t, root)
			p := plugin(t, root, "-Wl,-rpath,$ORIGIN/../lib")
			alias := filepath.Join(root, "elsewhere", "nested", "plug.so")
			if err := os.MkdirAll(filepath.Dir(alias), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../plugins/plug.so", alias); err != nil {
				t.Fatal(err)
			}
			h := hostIn(t, root, "host", "")
			return []run{{[]string{h, p}, true}, {[]string{h, alias}, false}}
		}, true},
		{"direct needed path follows symlink before dot dot", func(t *testing.T, root string) []run {
			if err := os.MkdirAll(filepath.Join(root, "nested", "deep"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("nested/deep", filepath.Join(root, "alias")); err != nil {
				t.Fatal(err)
			}
			library := compile(t, filepath.Join(root, "nested", "lib", "libfoo.so.1"), "-shared", "-fPIC", foo, "-Wl,-soname,$ORIGIN/../alias/../lib/libfoo.so.1")
			return []run{{[]string{compile(t, filepath.Join(root, "bin/app"), mainSource, library)}, true}}
		}, false},
		{"direct $ORIGIN needed path", func(t *testing.T, root string) []run {
			compile(t, filepath.Join(root, "lib/libfoo.so.1"), "-shared", "-fPIC", foo, "-Wl,-soname,$ORIGIN/../lib/libfoo.so.1")
			return []run{{[]string{compile(t, filepath.Join(root, "bin/app"), mainSource, filepath.Join(root, "lib/libfoo.so.1"))}, true}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, step := range tc.build(t, root) {
				command := exec.Command(step.argv[0], step.argv[1:]...)
				command.Env = []string{"LD_LIBRARY_PATH="}
				if output, err := command.CombinedOutput(); (err == nil) != step.ok {
					t.Fatalf("loader oracle %s = %v: %s", filepath.Base(step.argv[0]), err, output)
				}
			}
			required, _, err := linuxNativeRequirements(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, library := range required {
				if strings.ContainsAny(library, "/$") {
					t.Fatalf("requirement is not a host library name: %v", required)
				}
			}
			if slices.Contains(required, "libfoo.so.1") != tc.required {
				t.Fatalf("requirements = %v, want libfoo.so.1 required=%v", required, tc.required)
			}
		})
	}
}

func TestLinuxNativeRequirementsFirstCandidateDecides(t *testing.T) {
	root, executable, library := linuxCompatibilityFixture(t, "lib", "old:$ORIGIN/../stale:$ORIGIN/../lib", "FIXTURE_2")
	compileLinuxCompatibilityLibrary(t, library, "FIXTURE_2")
	compileLinuxCompatibilityLibrary(t, filepath.Join(root, "stale", filepath.Base(library)), "FIXTURE_1")
	command := exec.Command(executable)
	command.Env = []string{"LD_LIBRARY_PATH="}
	if output, err := command.CombinedOutput(); err == nil || !strings.Contains(string(output), "FIXTURE_2") {
		t.Fatalf("loader oracle accepted shadowed library: %v: %s", err, output)
	}
	if required, _, err := linuxNativeRequirements(root); err == nil {
		t.Fatalf("shadowing incompatible library admitted: %v", required)
	}
}

func TestLinuxNativeRequirementsReversedInheritedRPathOrderRejected(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("cc is required for real-loader ELF fixture")
	}
	root := t.TempDir()
	compileLinuxCompatibilityLibrary(t, filepath.Join(root, "good", "librccfixture.so.1"), "FIXTURE_2")
	compileLinuxCompatibilityLibrary(t, filepath.Join(root, "old", "librccfixture.so.1"), "FIXTURE_1")
	sourceDir := t.TempDir()
	bridgeSource := filepath.Join(sourceDir, "bridge.c")
	if err := os.WriteFile(bridgeSource, []byte("int fixture(void);\nint bridge_value(void){return fixture();}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "lib"), 0o750); err != nil {
		t.Fatal(err)
	}
	bridge := filepath.Join(root, "lib", "libbridge.so.1")
	if output, err := exec.Command("cc", "-shared", "-fPIC", "-Wl,-soname,libbridge.so.1", "-o", bridge, bridgeSource, "-L"+filepath.Join(root, "good"), "-l:librccfixture.so.1").CombinedOutput(); err != nil {
		t.Fatalf("compile bridge: %v\n%s", err, output)
	}
	appSource := filepath.Join(sourceDir, "app.c")
	if err := os.WriteFile(appSource, []byte("int bridge_value(void);\nint main(void){return bridge_value()==42?0:1;}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o750); err != nil {
		t.Fatal(err)
	}
	appA := filepath.Join(root, "bin", "a")
	appB := filepath.Join(root, "bin", "b")
	for _, spec := range []struct {
		out, rpath string
		wantOK     bool
	}{
		{appA, "$ORIGIN/../lib:$ORIGIN/../good:$ORIGIN/../old", true},
		{appB, "$ORIGIN/../lib:$ORIGIN/../old:$ORIGIN/../good", false},
	} {
		if output, err := exec.Command("cc", "-o", spec.out, appSource, "-L"+filepath.Join(root, "lib"), "-l:libbridge.so.1", "-Wl,-rpath-link,"+filepath.Join(root, "good"), "-Wl,--disable-new-dtags,-rpath,"+spec.rpath).CombinedOutput(); err != nil {
			t.Fatalf("compile %s: %v\n%s", filepath.Base(spec.out), err, output)
		}
		command := exec.Command(spec.out)
		command.Env = []string{"LD_LIBRARY_PATH="}
		if output, err := command.CombinedOutput(); (err == nil) != spec.wantOK {
			t.Fatalf("loader oracle %s = %v (wantOK=%v): %s", filepath.Base(spec.out), err, spec.wantOK, output)
		}
	}
	if required, _, err := linuxNativeRequirements(root); err == nil {
		t.Fatalf("reversed inherited RPATH order admitted incompatible library: %v", required)
	}
}
