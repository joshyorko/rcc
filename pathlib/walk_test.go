package pathlib_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/pathlib"
)

type FileInfoMock struct {
	os.FileInfo
	name  string
	isdir bool
}

func (it FileInfoMock) Name() string {
	return it.name
}

func (it FileInfoMock) IsDir() bool {
	return it.isdir
}

func TestCanCreateIgnorePattern(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut := pathlib.IgnorePattern("*.json")
	wont_be.Nil(sut)

	must_be.True(sut(FileInfoMock{name: "hello.json"}))
	wont_be.True(sut(FileInfoMock{name: "hello.yaml"}))
}

func TestIgnorePatternCanBeFolderForm(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut := pathlib.IgnorePattern(".git/")
	wont_be.Nil(sut)

	must_be.True(sut(FileInfoMock{name: ".git", isdir: true}))
	wont_be.True(sut(FileInfoMock{name: ".hg"}))
}

func TestUseCompositeIgnorePattern(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut := pathlib.CompositeIgnore(pathlib.IgnorePattern(".git"), pathlib.IgnorePattern(".hg"))
	wont_be.Nil(sut)

	must_be.True(sut(FileInfoMock{name: ".git"}))
	must_be.True(sut(FileInfoMock{name: ".hg"}))
	wont_be.True(sut(FileInfoMock{name: ".svn"}))
}

func TestCanLoadIgnoreFile(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := pathlib.LoadIgnoreFile("testdata/missing", true)
	must_be.Nil(sut)
	wont_be.Nil(err)
}

func TestCanLoadEmptyIgnoreFile(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := pathlib.LoadIgnoreFile("testdata/empty", true)
	must_be.Nil(sut)
	wont_be.Nil(err)
}

func TestCanLoadCommentOnlyIgnoreFile(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := pathlib.LoadIgnoreFile("testdata/commented_ignores", true)
	must_be.Nil(sut)
	wont_be.Nil(err)
}

func TestWalkSkipsFilesMatchingLoadedIgnorePatterns(t *testing.T) {
	ignore, err := pathlib.LoadIgnoreFile("testdata/valid_ignores", true)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keep.txt", "skip.log"} {
		if err := os.WriteFile(filepath.Join(nested, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var visited []string
	err = pathlib.Walk(root, ignore, func(_, relative string, _ os.FileInfo) {
		visited = append(visited, relative)
	})
	if err != nil || !slices.Equal(visited, []string{filepath.Join("nested", "keep.txt")}) {
		t.Fatalf("visited %q, error %v", visited, err)
	}
}
