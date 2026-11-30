package conda

import (
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"gopkg.in/yaml.v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const nativeLibraryPolicyFile = "rcc_native_libraries.json"
const nativeLibraryDirectory = "rcc_native_libraries"

var nativeLibraryName = regexp.MustCompile(`^lib[A-Za-z0-9_+.-]+\.so(?:\.[0-9]+)*$`)

func validateNativeLibraries(names []string) error {
	if len(names) == 0 {
		return nil
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return fmt.Errorf("linux-native-libraries requires Linux amd64 or arm64")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !nativeLibraryName.MatchString(name) || seen[name] {
			return fmt.Errorf("invalid or duplicate Linux native library name %q", name)
		}
		seen[name] = true
		base := strings.Split(name, ".so")[0]
		switch base {
		case "libc", "libm", "libdl", "libpthread", "librt", "libresolv", "libutil", "libanl", "libBrokenLocale", "libthread_db", "libmvec":
			return fmt.Errorf("Linux native library %q belongs to the system ABI", name)
		}
		if strings.HasPrefix(base, "libnss_") {
			return fmt.Errorf("Linux native library %q belongs to the system ABI", name)
		}
	}
	return nil
}

func nativeLibraryTarget(prefix, name string) error {
	target, err := filepath.EvalSymlinks(filepath.Join(prefix, "lib", name))
	if err != nil {
		return fmt.Errorf("Linux native library %q is unavailable: %w", name, err)
	}
	relative, err := filepath.Rel(prefix, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("Linux native library %q resolves outside the environment", name)
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("Linux native library %q is not a regular file", name)
	}
	library, err := elf.Open(target)
	if err != nil {
		return fmt.Errorf("Linux native library %q is not ELF: %w", name, err)
	}
	defer library.Close()
	if runtime.GOARCH == "amd64" && (library.Machine != elf.EM_X86_64 || library.Class != elf.ELFCLASS64) ||
		runtime.GOARCH == "arm64" && (library.Machine != elf.EM_AARCH64 || library.Class != elf.ELFCLASS64) {
		return fmt.Errorf("Linux native library %q has an incompatible architecture", name)
	}
	sonames, err := library.DynString(elf.DT_SONAME)
	if err != nil || len(sonames) != 1 || sonames[0] != name || library.Type != elf.ET_DYN {
		return fmt.Errorf("Linux native library %q must match its ELF SONAME", name)
	}
	return nil
}

// Prepare only after package providers finish; provider tools never use this
// search directory. Relative symlinks and policy names survive prefix relocation.
func prepareNativeLibraries(prefix string, names []string) error {
	for _, reserved := range []string{nativeLibraryDirectory, nativeLibraryPolicyFile} {
		if _, err := os.Lstat(filepath.Join(prefix, reserved)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("reserved Linux native library path is occupied: %s", reserved)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if err := validateNativeLibraries(names); err != nil {
		return err
	}
	prefix, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return err
	}
	prefix, err = filepath.Abs(prefix)
	if err != nil || strings.ContainsAny(prefix, ":;$\n\r") {
		return fmt.Errorf("Linux native library prefix cannot contain loader path separators")
	}
	directory := filepath.Join(prefix, nativeLibraryDirectory)
	if err := os.Mkdir(directory, 0o755); err != nil {
		return fmt.Errorf("create Linux native library directory: %w", err)
	}
	for _, name := range names {
		if err := nativeLibraryTarget(prefix, name); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join("..", "lib", name), filepath.Join(directory, name)); err != nil {
			return err
		}
	}
	body, err := json.Marshal(names)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(prefix, nativeLibraryPolicyFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	closeErr := file.Close()
	return errors.Join(writeErr, closeErr)
}

func writeNativeLibraryIdentity(prefix string, blueprint []byte) error {
	target := filepath.Join(prefix, "identity.yaml")
	if info, err := os.Lstat(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	} else if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("native library identity must be a regular file")
	}
	file, err := os.CreateTemp(prefix, ".rcc-native-identity-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(blueprint)
	chmodErr := file.Chmod(0o644)
	closeErr := file.Close()
	if err := errors.Join(writeErr, chmodErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), target)
}

func declaredNativeLibraries(prefix string) ([]string, error) {
	body, err := os.ReadFile(filepath.Join(prefix, "identity.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(string(body), "rcc-provider-layer-v1:") {
		return nil, nil
	}
	var identity struct {
		RCC struct {
			Libraries []string `yaml:"linux-native-libraries"`
		} `yaml:"rcc"`
	}
	if err := yaml.Unmarshal(body, &identity); err != nil {
		return nil, err
	}
	return identity.RCC.Libraries, nil
}

// NativeLibraryEnvironment applies the opt-in only at user execution boundaries,
// after all inherited, injected and activation variables have been assembled.
// This is a loader search policy, not a sandbox or a replacement system ABI.
func NativeLibraryEnvironment(prefix string, environment []string) ([]string, error) {
	declared, err := declaredNativeLibraries(prefix)
	if err != nil {
		return nil, fmt.Errorf("read native library declaration: %w", err)
	}
	policyPath := filepath.Join(prefix, nativeLibraryPolicyFile)
	policyInfo, err := os.Lstat(policyPath)
	if errors.Is(err, os.ErrNotExist) {
		if len(declared) > 0 {
			return nil, fmt.Errorf("declared Linux native library policy is missing")
		}
		if _, directoryErr := os.Lstat(filepath.Join(prefix, nativeLibraryDirectory)); !errors.Is(directoryErr, os.ErrNotExist) {
			return nil, fmt.Errorf("Linux native library policy is missing")
		}
		return environment, nil
	}
	if err != nil || !policyInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid Linux native library policy file")
	}
	body, err := os.ReadFile(policyPath)
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(body, &names); err != nil || len(names) == 0 {
		return nil, fmt.Errorf("invalid Linux native library policy")
	}
	if !slices.Equal(declared, names) {
		return nil, fmt.Errorf("Linux native library policy differs from environment identity")
	}
	if err := validateNativeLibraries(names); err != nil {
		return nil, err
	}
	prefix, err = filepath.EvalSymlinks(prefix)
	if err != nil {
		return nil, err
	}
	prefix, err = filepath.Abs(prefix)
	if err != nil || strings.ContainsAny(prefix, ":;$\n\r") {
		return nil, fmt.Errorf("Linux native library prefix cannot contain loader path separators")
	}
	directory := filepath.Join(prefix, nativeLibraryDirectory)
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("invalid Linux native library directory")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != len(names) {
		return nil, fmt.Errorf("Linux native library directory differs from policy")
	}
	for _, name := range names {
		link, err := os.Readlink(filepath.Join(directory, name))
		if err != nil || link != filepath.Join("..", "lib", name) {
			return nil, fmt.Errorf("Linux native library %q has an invalid search link", name)
		}
		if err := nativeLibraryTarget(prefix, name); err != nil {
			return nil, err
		}
	}
	result := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "LD_") || name == "GLIBC_TUNABLES" {
			continue
		}
		result = append(result, entry)
	}
	return append(result, "LD_LIBRARY_PATH="+directory), nil
}
