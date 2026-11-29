package conda

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type providerFile struct {
	mode   os.FileMode
	digest [32]byte
	info   os.FileInfo
}

func snapshotProviderFiles(root string) (map[string]providerFile, error) {
	files := make(map[string]providerFile)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		entry := providerFile{mode: info.Mode(), info: info}
		switch {
		case info.Mode().IsRegular():
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			opened, err := f.Stat()
			if err != nil || !os.SameFile(info, opened) {
				_ = f.Close()
				if err != nil {
					return err
				}
				return fmt.Errorf("staged file changed while snapshotting: %s", rel)
			}
			entry.info = opened
			h := sha256.New()
			_, err = io.Copy(h, f)
			finished, statErr := f.Stat()
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if statErr != nil {
				return statErr
			}
			if !os.SameFile(opened, finished) || opened.Size() != finished.Size() || !opened.ModTime().Equal(finished.ModTime()) {
				return fmt.Errorf("staged file changed while snapshotting: %s", rel)
			}
			if closeErr != nil {
				return closeErr
			}
			copy(entry.digest[:], h.Sum(nil))
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entry.digest = sha256.Sum256([]byte(target))
		case info.IsDir():
		default:
			return fmt.Errorf("unsupported staged file type: %s", rel)
		}
		files[rel] = entry
		return nil
	})
	return files, err
}

func verifyProviderOwnership(root string, before map[string]providerFile, installRoots map[string]bool) ([]string, error) {
	after, err := snapshotProviderFiles(root)
	if err != nil {
		return nil, err
	}
	for path, original := range before {
		if current, ok := after[path]; !ok || current.mode != original.mode || current.digest != original.digest || !os.SameFile(current.info, original.info) {
			return nil, fmt.Errorf("PyPI install changed preexisting path %s", path)
		}
	}
	absoluteRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	absoluteRoot, err = filepath.Abs(absoluteRoot)
	if err != nil {
		return nil, err
	}
	for path, entry := range after {
		if _, existed := before[path]; existed || entry.mode&os.ModeSymlink == 0 {
			continue
		}
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, path))
		if err != nil {
			return nil, fmt.Errorf("invalid new symlink %s: %w", path, err)
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(absoluteRoot, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("new symlink escapes prefix: %s", path)
		}
	}
	owned, err := existingProviderPackages(root, before, installRoots)
	if err != nil {
		return nil, err
	}
	installedSet := map[string]bool{}
	for path := range after {
		if _, existed := before[path]; existed {
			continue
		}
		if isInstalledMetadata(path, installRoots) {
			names, err := installedProviderNames(filepath.Join(root, path))
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				if owned[name] {
					return nil, fmt.Errorf("PyPI installed package %s collides with an existing package", name)
				}
				installedSet[name] = true
			}
		}
	}
	installed := make([]string, 0, len(installedSet))
	for name := range installedSet {
		installed = append(installed, name)
	}
	sort.Strings(installed)
	return installed, nil
}

var providerNameSeparator = regexp.MustCompile(`[-_.]+`)

func providerPackageName(requirement string) string {
	name := strings.SplitN(requirement, "=", 2)[0]
	name = strings.SplitN(name, "<", 2)[0]
	name = strings.SplitN(name, ">", 2)[0]
	name = strings.SplitN(name, "!", 2)[0]
	name = strings.SplitN(name, "~", 2)[0]
	return providerNameSeparator.ReplaceAllString(strings.ToLower(name), "-")
}

func condaOwnedPackages(root string) (map[string]bool, error) {
	owned := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(root, "conda-meta"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "conda-meta", entry.Name()))
		if err != nil {
			return nil, err
		}
		var meta struct {
			Name string `json:"name"`
		}
		if err = json.Unmarshal(data, &meta); err != nil {
			return nil, err
		}
		if meta.Name != "" {
			owned[providerPackageName(meta.Name)] = true
		}
	}
	return owned, nil
}

// providerInstallRoots returns the staged interpreter's purelib and platlib
// directories relative to the physical prefix used by the ownership snapshot.
func providerInstallRoots(prefix, python string) (map[string]bool, error) {
	capture, code, err := LiveCapture(prefix, python, "-I", "-S", "-B", "-c", "import json, sysconfig; print(json.dumps(sysconfig.get_paths()))")
	if err != nil || code != 0 {
		return nil, fmt.Errorf("could not read staged Python installation roots (exit %d): %v", code, err)
	}
	var paths SysconfigPaths
	if err := json.Unmarshal([]byte(capture), &paths); err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	roots := make(map[string]bool)
	for _, path := range []string{paths.Purelib, paths.Platlib} {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("invalid staged Python installation root %q", path)
		}
		resolved, err := resolveProviderInstallRoot(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("staged interpreter reported an external installation root: %s", path)
		}
		roots[rel] = true
	}
	return roots, nil
}

// Resolve existing components, rejecting dangling symlinks even when later
// components have not been created yet.
func resolveProviderInstallRoot(path string) (string, error) {
	path = filepath.Clean(path)
	missing := []string{}
	for {
		_, err := os.Lstat(path)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return "", err
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		missing = append(missing, filepath.Base(path))
		path = parent
	}
}

func ownerPythonDistributions(prefix, python string) ([]string, error) {
	roots, err := providerInstallRoots(prefix, python)
	if err != nil {
		return nil, err
	}
	unique := map[string]bool{}
	for root := range roots {
		entries, err := os.ReadDir(filepath.Join(prefix, root))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			path := filepath.Join(root, entry.Name())
			if !isInstalledMetadata(path, roots) {
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("distribution metadata is a symlink: %s", path)
			}
			names, err := installedProviderNames(filepath.Join(prefix, path))
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				unique[name] = true
			}
		}
	}
	names := make([]string, 0, len(unique))
	for name := range unique {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func isInstalledMetadata(path string, roots map[string]bool) bool {
	if !roots[filepath.Dir(path)] {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	return strings.HasSuffix(name, ".dist-info") || strings.HasSuffix(name, ".egg-info")
}

func existingProviderPackages(root string, before map[string]providerFile, installRoots map[string]bool) (map[string]bool, error) {
	owned, err := condaOwnedPackages(root)
	if err != nil {
		return nil, err
	}
	for path := range before {
		if !isInstalledMetadata(path, installRoots) {
			continue
		}
		names, err := installedProviderNames(filepath.Join(root, path))
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			owned[name] = true
		}
	}
	return owned, nil
}

func checkProviderCollisions(root string, packages []string, before map[string]providerFile, installRoots map[string]bool) error {
	owned, err := existingProviderPackages(root, before, installRoots)
	if err != nil {
		return err
	}
	for _, pkg := range packages {
		name := providerPackageName(pkg)
		if owned[name] {
			return fmt.Errorf("PyPI package %s collides with an existing package", name)
		}
		owned[name] = true
	}
	return nil
}

// Prefer the declared distribution name. Legacy records without metadata are
// ambiguous, so protect every plausible name rather than guessing a version boundary.
func installedProviderNames(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	metadata := path
	if info.IsDir() {
		metadata = filepath.Join(path, "METADATA")
		if strings.HasSuffix(strings.ToLower(path), ".egg-info") {
			metadata = filepath.Join(path, "PKG-INFO")
		}
	}
	f, err := os.Open(metadata)
	if err == nil {
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "name:") {
				name := strings.TrimSpace(line[len("name:"):])
				if name != "" {
					_ = f.Close()
					return []string{providerPackageName(name)}, nil
				}
			}
		}
		scanErr := scanner.Err()
		closeErr := f.Close()
		if scanErr != nil {
			return nil, scanErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	stem := filepath.Base(path)
	stem = stem[:len(stem)-len(filepath.Ext(stem))]
	names := []string{providerPackageName(stem)}
	for i := 1; i+1 < len(stem); i++ {
		if stem[i] == '-' && stem[i+1] >= '0' && stem[i+1] <= '9' {
			names = append(names, providerPackageName(stem[:i]))
		}
	}
	return names, nil
}
