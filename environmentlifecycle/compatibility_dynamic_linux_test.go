//go:build linux

package environmentlifecycle

import (
	"bytes"
	"debug/elf"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLinuxELFVirtualRangeBounds(t *testing.T) {
	load := func(start, offset, size uint64) *elf.Prog {
		return &elf.Prog{
			ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Vaddr: start, Off: offset, Filesz: size},
			ReaderAt:   bytes.NewReader([]byte("abcdefgh")[offset:]),
		}
	}
	segments := []*elf.Prog{load(10, 0, 4), load(12, 2, 1), load(13, 3, 5)}
	file := &elf.File{Progs: segments}
	spans, err := linuxELFReadVirtual(file, 10, 8)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(spans.open(1))
	if err != nil || string(data) != "bcdefgh" {
		t.Fatalf("read overlapping segments = %q, %v", data, err)
	}
	for _, tc := range []struct {
		name        string
		segments    []*elf.Prog
		start, size uint64
	}{
		{"unmapped tail", segments, 10, 9},
		{"unrepresentable size", segments, 0, math.MaxUint64},
		{"address wraps", segments, math.MaxUint64, 2},
		{"segment extends beyond EOF", []*elf.Prog{load(10, 0, 20)}, 10, 20},
		{"ambiguous overlapping file offsets", []*elf.Prog{load(10, 0, 4), load(13, 1, 5)}, 10, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := linuxELFReadVirtual(&elf.File{Progs: tc.segments}, tc.start, tc.size); err == nil {
				t.Fatal("invalid virtual range was accepted")
			}
		})
	}
}

func TestLinuxSectionlessVersionedImporter(t *testing.T) {
	root, executable, library := linuxCompatibilityFixture(t, "lib", "$ORIGIN/../lib", "FIXTURE_2")
	raw, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	file, err := elf.NewFile(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	// Clear only the optional section table fields in the ELF header.
	if file.Class == elf.ELFCLASS64 {
		clear(raw[40:48])
		clear(raw[60:64])
	} else {
		clear(raw[32:36])
		clear(raw[48:52])
	}
	if err := os.WriteFile(executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"FIXTURE_2", "FIXTURE_1"} {
		t.Run(version, func(t *testing.T) {
			compileLinuxCompatibilityLibrary(t, library, version)
			command := exec.Command(executable)
			command.Env = []string{"LD_LIBRARY_PATH="}
			output, runErr := command.CombinedOutput()
			if version == "FIXTURE_2" && runErr != nil {
				t.Fatalf("matching provider: %v: %s", runErr, output)
			}
			if version == "FIXTURE_1" && (runErr == nil || !strings.Contains(string(output), "FIXTURE_2")) {
				t.Fatalf("mismatching provider: %v: %s", runErr, output)
			}
			if _, _, err := linuxNativeRequirements(root); err == nil || !strings.Contains(err.Error(), "cannot verify GNU version requirements for librccfixture.so.1") {
				t.Fatalf("unverifiable sectionless import = %v", err)
			}
		})
	}
}
