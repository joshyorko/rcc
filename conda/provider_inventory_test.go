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

func TestGoldenMasterRetainsRecordedPyPINamesake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	listing := "printf '[{\"name\":\"tzdata\",\"version\":\"2024.1\"}]'\n"
	for _, pypi := range []string{"pip", "uv"} {
		for _, recorded := range []bool{true, false} {
			dir := t.TempDir()
			mamba := filepath.Join(dir, "mamba")
			bin := filepath.Join(dir, "bin")
			if err := os.MkdirAll(bin, 0755); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{mamba, filepath.Join(bin, "pip"), filepath.Join(dir, "uv")} {
				if err := os.WriteFile(path, []byte("#!/bin/sh\n"+listing), 0755); err != nil {
					t.Fatal(err)
				}
			}
			var env *Environment
			if recorded {
				env = &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler"}, {Provider: pypi}}}}
				if err := recordPyPILayer(dir, 0, nil); err != nil {
					t.Fatal(err)
				}
				if err := recordPyPILayer(dir, 1, []string{"tzdata"}); err != nil {
					t.Fatal(err)
				}
			}
			uv := ""
			if pypi == "uv" {
				uv = filepath.Join(dir, "uv")
			}
			if err := goldenMasterWithOwners(dir, true, uv, "/staged/python", env, mamba, "list"); err != nil {
				t.Fatal(err)
			}
			_, found := LoadWantedDependencies(GoldenMasterFilename(dir)).Lookup("tzdata", true)
			if found != recorded {
				t.Errorf("%s recorded=%v: PyPI namesake retained=%v", pypi, recorded, found)
			}
		}
	}
}
