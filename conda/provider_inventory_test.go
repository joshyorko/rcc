package conda

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCondaInventoryUsesSelectedUV(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	mamba := filepath.Join(dir, "mamba")
	uv := filepath.Join(dir, "uv")
	if err := os.WriteFile(mamba, []byte("#!/bin/sh\nprintf '[{\"name\":\"python\",\"version\":\"3.12\"}]'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uv, []byte("#!/bin/sh\n[ \"$UV_NO_CONFIG\" = 1 ] && [ -z \"$UV_INDEX_URL\" ] && [ \"$UV_PYTHON_DOWNLOADS\" = never ] || exit 1\n[ \"$3\" = --python ] && [ \"$4\" = /staged/python ] || exit 2\nprintf '[{\"name\":\"receipt\",\"version\":\"1\"}]'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UV_INDEX_URL", "https://invalid.example")
	if err := goldenMasterWithCondaAndUV(dir, true, uv, "/staged/python", mamba, "list"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(GoldenMasterFilename(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "receipt") || !strings.Contains(string(body), "python") {
		t.Fatalf("missing inventory: %s", body)
	}
	if err := os.Remove(uv); err != nil {
		t.Fatal(err)
	}
	if err := goldenMasterWithCondaAndUV(dir, true, uv, "/staged/python", mamba, "list"); err == nil {
		t.Fatal("missing UV must fail")
	}
}
