package conda

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProviderOwnership(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mutate    func(string) error
		wantError bool
	}{
		{"addition", func(p string) error { return os.WriteFile(filepath.Join(p, "added"), []byte("new"), 0600) }, false},
		{"modified", func(p string) error { return os.WriteFile(filepath.Join(p, "existing"), []byte("changed"), 0600) }, true},
		{"replacement", func(p string) error {
			if err := os.WriteFile(filepath.Join(p, "replacement"), []byte("old"), 0600); err != nil {
				return err
			}
			return os.Rename(filepath.Join(p, "replacement"), filepath.Join(p, "existing"))
		}, true},
		{"deleted", func(p string) error { return os.Remove(filepath.Join(p, "existing")) }, true},
		{"escaping link", func(p string) error { return os.Symlink(os.TempDir(), filepath.Join(p, "link")) }, true},
		{"internal link", func(p string) error { return os.Symlink("existing", filepath.Join(p, "link")) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := t.TempDir()
			if err := os.WriteFile(filepath.Join(p, "existing"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			before, err := snapshotProviderFiles(p)
			if err != nil {
				t.Fatal(err)
			}
			if err = tc.mutate(p); err != nil {
				t.Fatal(err)
			}
			_, err = verifyProviderOwnership(p, before, map[string]bool{".": true})
			if (err != nil) != tc.wantError {
				t.Fatalf("verification: %v", err)
			}
		})
	}
}

func TestProviderPackageCollision(t *testing.T) {
	p := t.TempDir()
	if err := os.Mkdir(filepath.Join(p, "conda-meta"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "conda-meta", "pkg.json"), []byte(`{"name":"my_package"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkTestProviderCollision(t, p, []string{"my-package>=1"}); err == nil {
		t.Fatal("expected collision")
	}
	for _, metadata := range []string{"already-here.egg-info", "some_pkg-2.0.dist-info"} {
		if err := os.Mkdir(filepath.Join(p, metadata), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, pkg := range []string{"already_here", "some-pkg"} {
		if err := checkTestProviderCollision(t, p, []string{pkg}); err == nil {
			t.Fatalf("missed installed package %s", pkg)
		}
	}
	if err := checkTestProviderCollision(t, p, []string{"other"}); err != nil {
		t.Fatal(err)
	}
}

func TestProviderInstalledMetadataNames(t *testing.T) {
	p := t.TempDir()
	dir := filepath.Join(p, "My_Package_2-1.0.DIST-INFO")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "METADATA"), []byte("Metadata-Version: 2.1\nName: My-Package-2\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkTestProviderCollision(t, p, []string{"my_package_2"}); err == nil {
		t.Fatal("missed declared distribution name")
	}
	if err := checkTestProviderCollision(t, p, []string{"my-package"}); err != nil {
		t.Fatalf("used ambiguous filename despite metadata: %v", err)
	}
	legacy := filepath.Join(p, "legacy-2-tools-1.0.egg-info")
	if err := os.Mkdir(legacy, 0755); err != nil {
		t.Fatal(err)
	}
	if err := checkTestProviderCollision(t, p, []string{"legacy-2-tools"}); err == nil {
		t.Fatal("missed legacy name")
	}
}

func TestProviderIndirectCondaCollision(t *testing.T) {
	p := t.TempDir()
	if err := os.Mkdir(filepath.Join(p, "conda-meta"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "conda-meta", "pkg.json"), []byte(`{"name":"indirect-package-2"}`), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotProviderFiles(p)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p, "Indirect_Package_2-1.0.dist-info")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "METADATA"), []byte("Name: Indirect-Package-2\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyProviderOwnership(p, before, map[string]bool{".": true}); err == nil {
		t.Fatal("missed indirect Conda collision")
	}
}

func checkTestProviderCollision(t *testing.T, prefix string, packages []string) error {
	t.Helper()
	before, err := snapshotProviderFiles(prefix)
	if err != nil {
		t.Fatal(err)
	}
	return checkProviderCollisions(prefix, packages, before, map[string]bool{".": true})
}

func TestVendoredDistributionMetadataIsNotAnInstalledOwner(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join("lib", "python3.12", "site-packages")
	roots := map[string]bool{site: true}
	for _, path := range []string{"setuptools-80.9.dist-info", "setuptools/_vendor/packaging-24.2.dist-info"} {
		if err := os.MkdirAll(filepath.Join(root, site, path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	before, err := snapshotProviderFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkProviderCollisions(root, []string{"packaging"}, before, roots); err != nil {
		t.Fatal(err)
	}
	if err := checkProviderCollisions(root, []string{"setuptools"}, before, roots); err == nil {
		t.Fatal("top-level distribution was not protected")
	}
}
