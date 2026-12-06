package htfs_test

import (
	"bytes"
	"testing"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/htfs"
)

func TestUsingNonhashingWorks(t *testing.T) {
	must, wont := hamlet.Specifications(t)

	sink := bytes.NewBuffer(nil)
	sut := htfs.RelocateWriter(sink, "loha")

	wont.Nil(sut)
	size, err := sut.Write([]byte("O aloha! Aloha, Holoham!"))
	must.Nil(err)
	must.Equal(24, size)
	must.Equal([]int64{3, 10, 18}, sut.Locations())
	size, err = sut.Write([]byte("O aloha! Aloha, Holoham!"))
	must.Nil(err)
	must.Equal(24, size)
	must.Equal([]int64{3, 10, 18, 27, 34, 42}, sut.Locations())
}
