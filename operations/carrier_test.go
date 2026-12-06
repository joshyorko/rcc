package operations_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/operations"
	"github.com/joshyorko/rcc/pathlib"
)

func TestCanUseCarrier(t *testing.T) {
	must, _ := hamlet.Specifications(t)

	tempFile := filepath.Join(t.TempDir(), "carrier")
	self, err := os.Executable()
	must.Nil(err)
	selfSize, ok := pathlib.Size(self)
	must.True(ok)
	must.Nil(os.WriteFile(tempFile, nil, 0o600))
	must.Nil(os.Truncate(tempFile, selfSize+1))
	must.Nil(operations.SelfCopy(tempFile))

	original, ok := pathlib.Size(tempFile)
	must.True(ok)
	must.Equal(selfSize, original)

	must.Nil(operations.SelfAppend(tempFile, "testdata/payload.txt"))

	final, ok := pathlib.Size(tempFile)
	must.True(ok)

	must.Equal(original+24, final)

	ok, err = operations.HasPayload(tempFile)
	must.Nil(err)
	must.True(ok)
}
