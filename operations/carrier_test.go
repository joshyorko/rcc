package operations_test

import (
	"path/filepath"
	"testing"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/operations"
	"github.com/joshyorko/rcc/pathlib"
)

func TestCanUseCarrier(t *testing.T) {
	must, _ := hamlet.Specifications(t)

	tempFile := filepath.Join(t.TempDir(), "carrier")
	must.Nil(operations.SelfCopy(tempFile))

	original, ok := pathlib.Size(tempFile)
	must.True(ok)

	must.Nil(operations.SelfAppend(tempFile, "testdata/payload.txt"))

	final, ok := pathlib.Size(tempFile)
	must.True(ok)

	must.Equal(original+24, final)

	ok, err := operations.HasPayload(tempFile)
	must.Nil(err)
	must.True(ok)
}
