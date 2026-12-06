package pathlib_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/pathlib"
)

func TestCanFindNamedPaths(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	found, err := pathlib.FindNamedPath(dir, "file")
	if err == nil || found != "" || !strings.Contains(err.Error(), "Could not find") {
		t.Fatalf("missing file: got %q, %v", found, err)
	}
	first := filepath.Join(dir, "a", "file")
	if err := os.WriteFile(first, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	found, err = pathlib.FindNamedPath(dir, "file")
	if err != nil || found != first {
		t.Fatalf("unique file: got %q, %v; want %q", found, err, first)
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	found, err = pathlib.FindNamedPath(dir, "file")
	if err == nil || found != "" || !strings.Contains(err.Error(), "Found 2 files") {
		t.Fatalf("ambiguous file: got %q, %v", found, err)
	}
}
