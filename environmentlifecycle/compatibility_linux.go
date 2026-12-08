//go:build linux

package environmentlifecycle

import (
	"context"
	"debug/elf"
	"fmt"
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
	activation := []string{}
	for _, entry := range conda.LoadActivationEnvironment(root) {
		if name, value, found := strings.Cut(entry, "="); found && name == "LD_LIBRARY_PATH" {
			activation = filepath.SplitList(value)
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
		imports, importErr := file.ImportedLibraries()
		if importErr != nil {
			_ = file.Close()
			return nil, "", fmt.Errorf("inspect ELF imports %s: %w", path, importErr)
		}
		for _, library := range imports {
			bundled, resolveErr := linuxBundledLibrary(root, path, file, library, activation)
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

// linuxBundledLibrary only proves resolution from artifact-owned paths. Unknown
// working directories, loader tokens, host search paths and inherited process
// state remain external requirements under the existing name-based contract.
func linuxBundledLibrary(root, path string, importer *elf.File, library string, activation []string) (bool, error) {
	var paths []string
	direct := strings.Contains(library, "/")
	if direct {
		paths = []string{library}
	} else {
		expand := func(values []string) []string {
			var result []string
			for _, value := range values {
				for _, directory := range filepath.SplitList(value) {
					directory = linuxOriginPattern.ReplaceAllStringFunc(directory, func(string) string { return filepath.Dir(path) })
					result = append(result, directory)
				}
				if value == "" {
					result = append(result, "")
				}
			}
			return result
		}
		runpath, err := importer.DynString(elf.DT_RUNPATH)
		if err != nil {
			return false, err
		}
		if len(runpath) == 0 {
			rpath, err := importer.DynString(elf.DT_RPATH)
			if err != nil {
				return false, err
			}
			paths = append(paths, expand(rpath)...)
		}
		// Only the recorded activation is portable evidence. Ambient builder
		// variables and executable-relative tokens in LD_LIBRARY_PATH are not.
		paths = append(paths, activation...)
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
			candidate = filepath.Join(search, library)
		}
		if !filepath.IsAbs(candidate) || !linuxPathWithin(root, candidate) {
			return false, nil
		}
		info, err := os.Stat(candidate)
		if os.IsNotExist(err) {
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
