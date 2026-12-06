package conda_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/joshyorko/rcc/conda"
	"github.com/joshyorko/rcc/hamlet"
)

func TestReadingMissingFileProducesError(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)
	text, err := conda.ReadConfig("some.yaml")
	wont_be.Nil(err)
	must_be.Text("", text)
}

func TestReadingCorrectFileProducesText(t *testing.T) {
	must, _ := hamlet.Specifications(t)
	path := filepath.Join(t.TempDir(), "conda.yaml")
	const contents = "channels:\r\n  - conda-forge\r\n"
	must.Nil(os.WriteFile(path, []byte(contents), 0o600))
	actual, err := conda.ReadConfig(path)
	must.Nil(err)
	must.Text(contents, actual)
}

func TestSplitsLinesCorrectly(t *testing.T) {
	must_be, _ := hamlet.Specifications(t)

	must_be.Equal(1, len(conda.SplitLines("")))
	must_be.Equal(2, len(conda.SplitLines("\r\n")))
	must_be.Equal(2, len(conda.SplitLines("\n")))
	must_be.Equal([]string{"", ""}, conda.SplitLines("\r\n"))
	must_be.Equal([]string{"a", "b", "c", "d"}, conda.SplitLines("a\r\nb\r\nc\r\nd"))
}

func TestGetsLinesAsUnifiedCorrectly(t *testing.T) {
	must_be, _ := hamlet.Specifications(t)

	must_be.Equal(0, len(conda.AsUnifiedLines("")))
	must_be.Equal([]string{"a"}, conda.AsUnifiedLines("a\r\n\r\n"))
	must_be.Equal([]string{"a", "b"}, conda.AsUnifiedLines(" \r\n\tb \na\r\n\ta\t\r\n"))
}
