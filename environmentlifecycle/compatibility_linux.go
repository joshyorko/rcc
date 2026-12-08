//go:build linux

package environmentlifecycle

import (
	"bytes"
	"context"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/joshyorko/rcc/conda"
	"github.com/joshyorko/rcc/environmentartifact"
)

var glibcVersionPattern = regexp.MustCompile(`GLIBC_([0-9]+(?:\.[0-9]+)+)`)
var linuxOriginPattern = regexp.MustCompile(`\$\{ORIGIN\}|\$ORIGIN\b`)

const (
	// Linux has no single user-space product version shared by distributions.
	// The compatibility contract uses the family identity here; libc and
	// native-library requirements carry the user-space ABI constraints.
	linuxOSCompatibilityVersion = "1"
	// RCC's Linux artifact lifecycle uses renameat2 with RENAME_NOREPLACE for
	// its atomic publication boundary. Both were added in Linux 3.15.
	linuxKernelMinimum = "3.15"
)

func platformCompatibilityRequirements(root string, platform environmentartifact.Platform) (environmentartifact.OSRequirements, environmentartifact.CPURequirements, error) {
	libcOutput, err := compatibilityCommand("getconf", "GNU_LIBC_VERSION")
	if err != nil {
		return environmentartifact.OSRequirements{}, environmentartifact.CPURequirements{}, err
	}
	libcFields := strings.Fields(libcOutput)
	if len(libcFields) != 2 {
		return environmentartifact.OSRequirements{}, environmentartifact.CPURequirements{}, fmt.Errorf("unexpected libc identity %q", libcOutput)
	}
	libraries, requiredGLIBC, err := linuxNativeRequirements(root)
	if err != nil {
		return environmentartifact.OSRequirements{}, environmentartifact.CPURequirements{}, err
	}
	if requiredGLIBC == "" {
		requiredGLIBC = libcFields[1]
	}
	features := []string{}
	if platform.Arch == "amd64" {
		features = []string{"sse2"}
	}
	return environmentartifact.OSRequirements{
		Family: "linux", MinimumVersion: linuxOSCompatibilityVersion, KernelMinimum: linuxKernelMinimum,
		LibC: libcFields[0], LibCMinimum: requiredGLIBC, NativeArchitecture: platform.Arch,
		TranslationPolicy: "native-only", Runtime: "linux", RequiredLibraries: libraries,
	}, environmentartifact.CPURequirements{Architecture: platform.Arch, RequiredFeatures: features}, nil
}

func linuxNativeRequirements(root string) ([]string, string, error) {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	recordedLibraryPath := []string{}
	for _, entry := range conda.LoadActivationEnvironment(root) {
		if name, value, found := strings.Cut(entry, "="); found && name == "LD_LIBRARY_PATH" {
			recordedLibraryPath = splitLinuxLDLibraryPath(value)
		}
	}
	var candidates []string
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if _, bundled := bundledEntryName(root, path, entry); bundled {
			candidates = append(candidates, path)
		}
		return nil
	}); err != nil {
		return nil, "", err
	}
	required := make(map[string]struct{})
	maximumGLIBC := ""
	for _, path := range candidates {
		file, err := elf.Open(path)
		if err != nil {
			continue
		}
		imports, importErr := linuxELFDynamicStrings(file, elf.DT_NEEDED)
		if importErr != nil {
			_ = file.Close()
			return nil, "", fmt.Errorf("inspect ELF imports %s: %w", path, importErr)
		}
		for _, library := range imports {
			bundled, resolveErr := linuxBundledLibrary(root, path, file, library, recordedLibraryPath)
			if resolveErr != nil {
				_ = file.Close()
				return nil, "", resolveErr
			}
			if !bundled {
				required[library] = struct{}{}
			}
		}
		_ = file.Close()
		content, readErr := os.ReadFile(path)
		if readErr == nil {
			for _, match := range glibcVersionPattern.FindAllSubmatch(content, -1) {
				version := string(match[1])
				if maximumGLIBC == "" || !environmentartifactVersionAtLeast(maximumGLIBC, version) {
					maximumGLIBC = version
				}
			}
		}
	}
	return canonicalStrings(required), maximumGLIBC, nil
}

func linuxELFDynamicStrings(file *elf.File, tag elf.DynTag) ([]string, error) {
	values, err := file.DynString(tag)
	if err == nil {
		return values, nil
	}
	var dynamicProg *elf.Prog
	for _, prog := range file.Progs {
		if prog.Type == elf.PT_DYNAMIC {
			dynamicProg = prog
			break
		}
	}
	if dynamicProg == nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(dynamicProg.Open())
	if readErr != nil {
		return nil, err
	}
	entrySize := 16
	if file.Class == elf.ELFCLASS32 {
		entrySize = 8
	}
	var strtabAddr, strtabSize uint64
	var offsets []uint64
	for pos := 0; pos+entrySize <= len(raw); pos += entrySize {
		var entryTag int64
		var entryVal uint64
		if file.Class == elf.ELFCLASS32 {
			entryTag = int64(int32(file.ByteOrder.Uint32(raw[pos : pos+4])))
			entryVal = uint64(file.ByteOrder.Uint32(raw[pos+4 : pos+8]))
		} else {
			entryTag = int64(file.ByteOrder.Uint64(raw[pos : pos+8]))
			entryVal = file.ByteOrder.Uint64(raw[pos+8 : pos+16])
		}
		switch elf.DynTag(entryTag) {
		case elf.DT_NULL:
			pos = len(raw)
		case elf.DT_STRTAB:
			strtabAddr = entryVal
		case elf.DT_STRSZ:
			strtabSize = entryVal
		case tag:
			offsets = append(offsets, entryVal)
		}
	}
	if len(offsets) == 0 {
		return nil, nil
	}
	if strtabSize == 0 {
		return nil, err
	}
	var strtab []byte
	for _, prog := range file.Progs {
		if prog.Type != elf.PT_LOAD || strtabAddr < prog.Vaddr || strtabAddr+strtabSize > prog.Vaddr+prog.Filesz {
			continue
		}
		buf := make([]byte, strtabSize)
		if _, readAtErr := prog.ReadAt(buf, int64(strtabAddr-prog.Vaddr)); readAtErr != nil {
			return nil, err
		}
		strtab = buf
		break
	}
	if strtab == nil {
		return nil, err
	}
	result := make([]string, 0, len(offsets))
	for _, offset := range offsets {
		if offset >= uint64(len(strtab)) {
			return nil, err
		}
		tail := strtab[offset:]
		end := bytes.IndexByte(tail, 0)
		if end < 0 {
			return nil, err
		}
		result = append(result, string(tail[:end]))
	}
	return result, nil
}

func linuxBundledLibrary(root, path string, importer *elf.File, library string, recordedLibraryPath []string) (bool, error) {
	var paths []string
	direct := strings.Contains(library, "/")
	if direct {
		paths = []string{library}
	} else {
		originDir := filepath.Dir(path)
		if resolvedPath, err := filepath.EvalSymlinks(path); err == nil && linuxPathWithin(root, resolvedPath) {
			originDir = filepath.Dir(resolvedPath)
		}
		expand := func(values []string) []string {
			var result []string
			for _, value := range values {
				for _, directory := range filepath.SplitList(value) {
					directory = linuxOriginPattern.ReplaceAllStringFunc(directory, func(string) string { return originDir })
					result = append(result, directory)
				}
				if value == "" {
					result = append(result, "")
				}
			}
			return result
		}
		runpath, err := linuxELFDynamicStrings(importer, elf.DT_RUNPATH)
		if err != nil {
			return false, err
		}
		if len(runpath) == 0 {
			rpath, err := linuxELFDynamicStrings(importer, elf.DT_RPATH)
			if err != nil {
				return false, err
			}
			paths = append(paths, expand(rpath)...)
		}
		paths = append(paths, recordedLibraryPath...)
		paths = append(paths, expand(runpath)...)
	}
	for _, search := range paths {
		// Empty/relative paths depend on the task working directory; an unknown
		// earlier search entry can shadow a later artifact-owned library.
		if search == "" || !filepath.IsAbs(search) || strings.Contains(search, "$") {
			return false, nil
		}
		candidate := search
		if !direct {
			candidate = strings.TrimRight(search, "/") + "/" + library
		}
		info, err := os.Stat(candidate)
		if os.IsNotExist(err) {
			if direct {
				if !linuxPathWithin(root, filepath.Clean(candidate)) {
					return false, nil
				}
				continue
			}
			resolvedSearch, searchErr := filepath.EvalSymlinks(search)
			if searchErr == nil {
				if !linuxPathWithin(root, resolvedSearch) {
					return false, nil
				}
				continue
			}
			if !os.IsNotExist(searchErr) {
				return false, searchErr
			}
			if !linuxPathWithin(root, filepath.Clean(search)) {
				return false, nil
			}
			continue
		}
		if err != nil {
			return false, err
		}
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return false, err
		}
		if !linuxPathWithin(root, resolved) {
			return false, nil
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("bundled ELF dependency %s from %s is not a regular file", candidate, path)
		}
		provider, err := elf.Open(candidate)
		if err != nil {
			return false, fmt.Errorf("inspect bundled ELF dependency %s from %s: %w", candidate, path, err)
		}
		// The native loader skips wrong-class or wrong-machine candidates and keeps
		// looking; their presence does not shadow a later native library.
		if importer.Class != provider.Class || importer.Machine != provider.Machine {
			_ = provider.Close()
			continue
		}
		err = linuxLibraryABI(importer, provider, library)
		_ = provider.Close()
		if err != nil {
			return false, fmt.Errorf("incompatible bundled ELF dependency %s from %s: %w", candidate, path, err)
		}
		return true, nil
	}
	return false, nil
}

func splitLinuxLDLibraryPath(value string) []string {
	if value == "" {
		return nil
	}
	var result []string
	start := 0
	for i := 0; i < len(value); i++ {
		if value[i] == ':' || value[i] == ';' {
			result = append(result, value[start:i])
			start = i + 1
		}
	}
	result = append(result, value[start:])
	return result
}

func linuxPathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) && !filepath.IsAbs(relative)
}

func linuxLibraryABI(importer, provider *elf.File, library string) error {
	if provider.Type != elf.ET_DYN || importer.Class != provider.Class || importer.Data != provider.Data || importer.Machine != provider.Machine {
		return fmt.Errorf("ELF type, class, byte order or machine does not match")
	}
	if importer.SectionByType(elf.SHT_GNU_VERNEED) == nil {
		return nil
	}
	needs, err := importer.DynamicVersionNeeds()
	if err != nil {
		return err
	}
	for _, need := range needs {
		if need.Name != library {
			continue
		}
		definitions := map[string]bool{}
		if provider.SectionByType(elf.SHT_GNU_VERDEF) != nil {
			versions, err := provider.DynamicVersions()
			if err != nil {
				return err
			}
			for _, version := range versions {
				definitions[version.Name] = true
			}
		}
		for _, version := range need.Needs {
			if version.Flags&elf.VER_FLG_WEAK == 0 && !definitions[version.Dep] {
				return fmt.Errorf("missing required symbol version %s", version.Dep)
			}
		}
	}
	return nil
}

func environmentartifactVersionAtLeast(observed, minimum string) bool {
	// Compatibility versions are normalized dotted numerics. Pad and compare
	// lexically only after formatting each component to a fixed width.
	format := func(value string) string {
		parts := strings.Split(value, ".")
		for index, part := range parts {
			parts[index] = fmt.Sprintf("%08s", part)
		}
		return strings.Join(parts, ".")
	}
	return format(observed) >= format(minimum)
}

func platformWorkerCapabilities(_ context.Context, _ environmentartifact.CompatibilityRequirements) (environmentartifact.OSCapabilities, environmentartifact.CPUCapabilities, error) {
	kernel, err := compatibilityCommand("uname", "-r")
	if err != nil {
		return environmentartifact.OSCapabilities{}, environmentartifact.CPUCapabilities{}, err
	}
	libcOutput, err := compatibilityCommand("getconf", "GNU_LIBC_VERSION")
	if err != nil {
		return environmentartifact.OSCapabilities{}, environmentartifact.CPUCapabilities{}, err
	}
	fields := strings.Fields(libcOutput)
	if len(fields) != 2 {
		return environmentartifact.OSCapabilities{}, environmentartifact.CPUCapabilities{}, fmt.Errorf("unexpected libc identity %q", libcOutput)
	}
	libraries := make(map[string]struct{})
	if output, listErr := compatibilityCommand("ldconfig", "-p"); listErr == nil {
		for _, line := range strings.Split(output, "\n") {
			if name := strings.Fields(strings.TrimSpace(line)); len(name) > 0 && strings.Contains(name[0], ".so") {
				libraries[name[0]] = struct{}{}
			}
		}
	}
	features := make(map[string]struct{})
	if content, readErr := os.ReadFile("/proc/cpuinfo"); readErr == nil {
		for _, line := range strings.Split(string(content), "\n") {
			key, value, found := strings.Cut(line, ":")
			if found && (strings.TrimSpace(key) == "flags" || strings.TrimSpace(key) == "Features") {
				for _, feature := range strings.Fields(value) {
					features[feature] = struct{}{}
				}
			}
		}
	}
	return environmentartifact.OSCapabilities{
		Family: "linux", Version: linuxOSCompatibilityVersion, KernelVersion: numericRelease(kernel),
		LibC: fields[0], LibCVersion: fields[1], NativeArchitecture: runtime.GOARCH,
		Translation: "native", Runtime: "linux", Libraries: canonicalStrings(libraries),
	}, environmentartifact.CPUCapabilities{Architecture: runtime.GOARCH, Features: canonicalStrings(features)}, nil
}

func platformMaximumPath(bool) int { return 4096 }
func platformJunctions() bool      { return false }
