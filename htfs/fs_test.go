package htfs_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/htfs"
)

func TestLiftedFileSurvivesCatalogRoundTrip(t *testing.T) {
	source := t.TempDir()
	nested := filepath.Join(source, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "member.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := htfs.NewRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Lift(); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "catalog.gz")
	if err := root.SaveAs(filename); err != nil {
		t.Fatal(err)
	}
	var loaded htfs.Root
	if err := loaded.LoadFrom(filename); err != nil {
		t.Fatal(err)
	}
	if loaded.Info == nil || loaded.Path != source || loaded.Tree == nil {
		t.Fatalf("loaded catalog root = %#v", loaded)
	}
	directory := loaded.Tree.Dirs["nested"]
	if directory == nil {
		t.Fatal("catalog omitted nested directory")
	}
	member := directory.Files["member.txt"]
	if member == nil || member.Size != 5 {
		t.Fatalf("loaded member = %#v, want a five-byte file", member)
	}
}

// This test case depends on runtime.GOARCH being "amd64" - this is enforced
// when running unit tests with invoke, but if the test suite is run otherwise,
// for example directly from the IDE, GOARCH env variable needs to be set in order
// for this test to pass.
func TestZipLibrary(t *testing.T) {
	must, wont := hamlet.Specifications(t)

	platform := common.Platform()
	var zipFileName string

	switch {
	case strings.Contains(platform, "linux"):
		zipFileName = "simple_linux.zip"
	case strings.Contains(platform, "darwin"):
		zipFileName = "simple_darwin.zip"
	case strings.Contains(platform, "windows"):
		zipFileName = "simple_windows.zip"
	}

	_, blueprint, err := htfs.ComposeFinalBlueprint([]string{"testdata/simple.yaml"}, "", false)
	must.Nil(err)
	wont.Nil(blueprint)
	sut, err := htfs.ZipLibrary(fmt.Sprintf("testdata/%s", zipFileName))
	must.Nil(err)
	wont.Nil(sut)
	must.True(sut.HasBlueprint(blueprint))
}
