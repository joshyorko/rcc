//go:build linux

package environmentlifecycle

import (
	"bufio"
	"cmp"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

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

// linuxELFObject is the loader-visible dynamic metadata of one bundled ELF.
// Search directories are expanded and limited to the environment root.
type linuxELFObject struct {
	path, origin           string
	needed                 []string
	unverifiedVersionNeeds []string
	rpath, runpath         []string
	hasRunpath             bool
	program                bool
	root                   bool
}

// linuxNativeRequirements reports the libraries the host must provide. A
// library counts as bundled only when the glibc search order of the importing
// object reaches a usable ELF inside the environment. Objects without RUNPATH
// that are not programs may also use the RPATH shared by every program that
// can load environment objects; with no such program, nothing is inherited.
func linuxNativeRequirements(root string) ([]string, string, error) {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	// An unknown directory may shadow every later entry on the consumer.
	// Keep its position. Only a missing component inside the artifact can
	// be skipped: the artifact determines that part of the consumer's tree.
	expand := func(origin string, values []string) []string {
		var result []string
		for _, value := range values {
			for _, directory := range strings.Split(value, ":") {
				if expanded, ok := linuxExpandOrigin(directory, origin); ok && filepath.IsAbs(expanded) {
					resolved, err := filepath.EvalSymlinks(expanded)
					if err == nil && linuxPathWithin(root, resolved) {
						result = append(result, resolved)
						continue
					}
					var pathErr *os.PathError
					if errors.As(err, &pathErr) && os.IsNotExist(err) && linuxPathWithin(root, pathErr.Path) {
						continue
					}
				}
				result = append(result, "")
			}
		}
		return result
	}
	var recorded []string
	for _, entry := range conda.LoadActivationEnvironment(root) {
		if name, value, found := strings.Cut(entry, "="); found && name == "LD_LIBRARY_PATH" {
			recorded = expand("", []string{strings.ReplaceAll(value, ";", ":")})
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
	resolver := linuxResolver{root: root}
	var objects []linuxELFObject
	maximumGLIBC := ""
	for _, path := range candidates {
		file, err := elf.Open(path)
		if err != nil {
			continue
		}
		object, err := linuxInspectELF(file, path, expand)
		if err == nil && object.program {
			object.root, err = resolver.isRoot(file, object, recorded)
		}
		_ = file.Close()
		if err != nil {
			return nil, "", err
		}
		objects = append(objects, object)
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
	var rootRPaths [][]string
	for _, object := range objects {
		if !object.root {
			continue
		}
		var own []string
		if !object.hasRunpath {
			own = object.rpath
		}
		if !slices.ContainsFunc(rootRPaths, func(existing []string) bool { return slices.Equal(existing, own) }) {
			rootRPaths = append(rootRPaths, own)
		}
	}
	required := make(map[string]struct{})
	for _, object := range objects {
		if len(object.needed) == 0 {
			continue
		}
		var searches [][]string
		if !object.hasRunpath && !object.program && len(rootRPaths) > 0 {
			for _, inherited := range rootRPaths {
				search := append([]string{}, object.rpath...)
				search = append(search, inherited...)
				search = append(search, recorded...)
				searches = append(searches, search)
			}
		} else {
			var search []string
			if !object.hasRunpath {
				search = append(search, object.rpath...)
			}
			search = append(append(search, recorded...), object.runpath...)
			searches = [][]string{search}
		}
		file, err := elf.Open(object.path)
		if err != nil {
			return nil, "", fmt.Errorf("inspect ELF %s: %w", object.path, err)
		}
		for _, library := range object.needed {
			bundled := true
			for _, search := range searches {
				ok, err := resolver.resolve(file, object, library, search)
				if err != nil {
					_ = file.Close()
					return nil, "", err
				}
				if !ok {
					bundled = false
				}
			}
			if !bundled {
				required[library] = struct{}{}
			}
		}
		_ = file.Close()
	}
	return canonicalStrings(required), maximumGLIBC, nil
}

func linuxInspectELF(file *elf.File, path string, expand func(string, []string) []string) (linuxELFObject, error) {
	object := linuxELFObject{path: path, origin: filepath.Dir(path)}
	for _, prog := range file.Progs {
		object.program = object.program || prog.Type == elf.PT_INTERP
	}
	// The kernel resolves a program symlink before glibc obtains its origin.
	// A shared object instead retains the name through which glibc loaded it.
	if object.program {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return object, err
		}
		object.origin = filepath.Dir(resolved)
	}
	dynamic, err := linuxELFDynamic(file)
	if err != nil {
		return object, fmt.Errorf("inspect ELF dynamic table %s: %w", path, err)
	}
	object.needed = dynamic[elf.DT_NEEDED]
	object.unverifiedVersionNeeds = dynamic[elf.DT_VERNEED]
	object.rpath = expand(object.origin, dynamic[elf.DT_RPATH])
	object.runpath = expand(object.origin, dynamic[elf.DT_RUNPATH])
	object.hasRunpath = len(dynamic[elf.DT_RUNPATH]) > 0
	return object, nil
}

// linuxELFRange holds the file-backed spans covering a virtual address range.
type linuxELFRange []*io.SectionReader

func (spans linuxELFRange) open(offset uint64) io.Reader {
	var readers []io.Reader
	for _, span := range spans {
		size := uint64(span.Size())
		if offset >= size {
			offset -= size
			continue
		}
		readers = append(readers, io.NewSectionReader(span, int64(offset), int64(size-offset)))
		offset = 0
	}
	return io.MultiReader(readers...)
}

// linuxELFReadVirtual verifies the range without allocating its declared size.
// Overlapping segments must map the same file offsets.
func linuxELFReadVirtual(file *elf.File, address, size uint64) (linuxELFRange, error) {
	if size == 0 || size > math.MaxInt64 || address+size < address {
		return nil, fmt.Errorf("dynamic table is not loadable")
	}
	loads := slices.DeleteFunc(slices.Clone(file.Progs), func(prog *elf.Prog) bool { return prog.Type != elf.PT_LOAD })
	slices.SortFunc(loads, func(a, b *elf.Prog) int { return cmp.Compare(a.Vaddr, b.Vaddr) })
	var spans linuxELFRange
	var previous *elf.Prog
	next := address
	for _, prog := range loads {
		if prog.Vaddr+prog.Filesz < prog.Vaddr || prog.Off > math.MaxInt64 || prog.Filesz > math.MaxInt64-prog.Off {
			return nil, fmt.Errorf("invalid ELF load segment bounds")
		}
		start, end := max(address, prog.Vaddr), min(address+size, prog.Vaddr+prog.Filesz)
		if start >= end {
			continue
		}
		if start > next {
			break
		}
		if start < next && prog.Off+(start-prog.Vaddr) != previous.Off+(start-previous.Vaddr) {
			return nil, fmt.Errorf("ambiguous overlapping ELF load segments")
		}
		if end <= next {
			continue
		}
		var last [1]byte
		if _, err := prog.ReadAt(last[:], int64(end-prog.Vaddr-1)); err != nil {
			return nil, fmt.Errorf("ELF load segment exceeds file bounds: %w", err)
		}
		spans = append(spans, io.NewSectionReader(prog, int64(next-prog.Vaddr), int64(end-next)))
		next, previous = end, prog
	}
	if next != address+size {
		return nil, fmt.Errorf("dynamic table is not loadable")
	}
	return spans, nil
}

// linuxELFDynamic reads the loader's PT_DYNAMIC even when sections are absent.
func linuxELFDynamic(file *elf.File) (map[elf.DynTag][]string, error) {
	var dynamic *elf.Prog
	for _, prog := range file.Progs {
		if prog.Type == elf.PT_DYNAMIC {
			dynamic = prog
			break
		}
	}
	if dynamic == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(dynamic.Open())
	if err != nil {
		return nil, err
	}
	entrySize := 16
	if file.Class == elf.ELFCLASS32 {
		entrySize = 8
	}
	var strtabAddr, strtabSize, versionAddr, versionCount uint64
	type reference struct {
		tag    elf.DynTag
		offset uint64
	}
	var references []reference
	for pos := 0; pos+entrySize <= len(raw); pos += entrySize {
		var tag elf.DynTag
		var value uint64
		if file.Class == elf.ELFCLASS32 {
			tag = elf.DynTag(int32(file.ByteOrder.Uint32(raw[pos : pos+4])))
			value = uint64(file.ByteOrder.Uint32(raw[pos+4 : pos+8]))
		} else {
			tag = elf.DynTag(int64(file.ByteOrder.Uint64(raw[pos : pos+8])))
			value = file.ByteOrder.Uint64(raw[pos+8 : pos+16])
		}
		switch tag {
		case elf.DT_NULL:
			pos = len(raw)
		case elf.DT_STRTAB:
			strtabAddr = value
		case elf.DT_STRSZ:
			strtabSize = value
		case elf.DT_VERNEED:
			versionAddr = value
		case elf.DT_VERNEEDNUM:
			versionCount = value
		case elf.DT_NEEDED, elf.DT_RPATH, elf.DT_RUNPATH:
			references = append(references, reference{tag, value})
		}
	}
	// Without sections debug/elf cannot verify versions. Read only the
	// Verneed file names so unversioned bundled dependencies stay usable.
	if file.SectionByType(elf.SHT_GNU_VERNEED) == nil && (versionAddr != 0 || versionCount != 0) {
		if versionAddr == 0 || versionCount == 0 {
			return nil, fmt.Errorf("incomplete dynamic GNU version requirements")
		}
		for index := uint64(0); index < versionCount; index++ {
			var need [16]byte // Elf32_Verneed and Elf64_Verneed have the same layout.
			spans, err := linuxELFReadVirtual(file, versionAddr, uint64(len(need)))
			if err != nil {
				return nil, err
			}
			if _, err := io.ReadFull(spans.open(0), need[:]); err != nil {
				return nil, err
			}
			if file.ByteOrder.Uint16(need[:2]) != 1 {
				return nil, fmt.Errorf("unsupported GNU version requirement record")
			}
			offset := file.ByteOrder.Uint32(need[4:8])
			references = append(references, reference{elf.DT_VERNEED, uint64(offset)})
			next := uint64(file.ByteOrder.Uint32(need[12:16]))
			if index+1 == versionCount {
				if next != 0 {
					return nil, fmt.Errorf("inconsistent GNU version requirement count")
				}
			} else if next < uint64(len(need)) || versionAddr+next < versionAddr {
				return nil, fmt.Errorf("invalid GNU version requirement offset")
			}
			versionAddr += next
		}
	}
	if len(references) == 0 {
		return nil, nil
	}
	strtab, err := linuxELFReadVirtual(file, strtabAddr, strtabSize)
	if err != nil {
		return nil, err
	}
	result := make(map[elf.DynTag][]string)
	for _, entry := range references {
		if entry.offset >= strtabSize {
			return nil, fmt.Errorf("dynamic string offset %d is outside the string table", entry.offset)
		}
		value, err := bufio.NewReader(strtab.open(entry.offset)).ReadString(0)
		if err != nil {
			return nil, fmt.Errorf("unterminated dynamic string: %w", err)
		}
		result[entry.tag] = append(result[entry.tag], value[:len(value)-1])
	}
	return result, nil
}

// linuxExpandOrigin substitutes $ORIGIN; an empty origin admits no tokens.
func linuxExpandOrigin(value, origin string) (string, bool) {
	if strings.Contains(linuxOriginPattern.ReplaceAllLiteralString(value, ""), "$") || (origin == "" && strings.Contains(value, "$")) {
		return "", false
	}
	return linuxOriginPattern.ReplaceAllLiteralString(value, origin), true
}

type linuxResolver struct {
	root string
}

// isRoot reports whether a program can bring environment objects into its
// process: it must be executable and either dlopen or link an environment
// library through its own search path.
func (it linuxResolver) isRoot(file *elf.File, object linuxELFObject, recorded []string) (bool, error) {
	info, err := os.Stat(object.path)
	if err != nil || info.Mode()&0o111 == 0 {
		return false, err
	}
	symbols, err := file.ImportedSymbols()
	if err != nil {
		return true, nil
	}
	for _, symbol := range symbols {
		if symbol.Name == "dlopen" || symbol.Name == "dlmopen" {
			return true, nil
		}
	}
	var search []string
	if !object.hasRunpath {
		search = object.rpath
	}
	search = append(append(append([]string{}, search...), recorded...), object.runpath...)
	// A host search directory could be empty on another worker. Count the
	// program as a possible root if a later bundled library could then win.
	search = slices.DeleteFunc(search, func(dir string) bool { return dir == "" })
	for _, library := range object.needed {
		if bundled, err := it.resolve(file, object, library, search); err == nil && bundled {
			return true, nil
		}
	}
	return false, nil
}

// resolve follows the loader: the first candidate of the importer's class and
// machine decides. A candidate the loader would reject fails publication.
func (it linuxResolver) resolve(importer *elf.File, object linuxELFObject, library string, search []string) (bool, error) {
	if strings.Contains(library, "/") {
		candidate, ok := linuxExpandOrigin(library, object.origin)
		if ok && filepath.IsAbs(candidate) {
			bundled, found, err := it.provides(importer, object, candidate, library)
			if err != nil || (found && bundled) {
				return bundled, err
			}
		}
		return false, fmt.Errorf("ELF %s requires %s, which the environment does not contain", object.path, library)
	}
	for _, directory := range search {
		if directory == "" {
			return false, nil
		}
		bundled, found, err := it.provides(importer, object, filepath.Join(directory, library), library)
		if err != nil || found {
			return bundled, err
		}
	}
	return false, nil
}

// provides reports whether candidate ends the search (found) and whether it
// is a usable environment library (bundled).
func (it linuxResolver) provides(importer *elf.File, object linuxELFObject, candidate, library string) (bundled, found bool, err error) {
	info, err := os.Stat(candidate)
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return false, false, err
	}
	if !linuxPathWithin(it.root, resolved) {
		return false, true, nil
	}
	if !info.Mode().IsRegular() {
		return false, false, fmt.Errorf("bundled ELF dependency %s is not a regular file", candidate)
	}
	provider, err := elf.Open(candidate)
	if err != nil {
		return false, false, fmt.Errorf("inspect bundled ELF dependency %s: %w", candidate, err)
	}
	defer func() { _ = provider.Close() }()
	// The loader skips wrong-class or wrong-machine candidates and keeps looking.
	if importer.Class != provider.Class || importer.Machine != provider.Machine {
		return false, false, nil
	}
	if err := linuxLibraryABI(importer, provider, library, object.unverifiedVersionNeeds); err != nil {
		return false, false, fmt.Errorf("incompatible bundled ELF dependency %s: %w", candidate, err)
	}
	return true, true, nil
}

func linuxPathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) && !filepath.IsAbs(relative)
}

func linuxLibraryABI(importer, provider *elf.File, library string, unverifiedVersionNeeds []string) error {
	if provider.Type != elf.ET_DYN || importer.Class != provider.Class || importer.Data != provider.Data || importer.Machine != provider.Machine {
		return fmt.Errorf("ELF type, class, byte order or machine does not match")
	}
	if slices.Contains(unverifiedVersionNeeds, library) {
		return fmt.Errorf("cannot verify GNU version requirements for %s without importer version sections", library)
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
