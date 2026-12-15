package operations_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/operations"
)

func TestCanRemoveWindowsNewlines(t *testing.T) {
	must, _ := hamlet.Specifications(t)

	must.Equal("Hello", string(operations.ToUnix([]byte("Hello"))))
	must.Equal("A\nB\n", string(operations.ToUnix([]byte("A\nB\n"))))
	must.Equal([]byte("A\n\nB\n"), operations.ToUnix([]byte("A\r\n\r\nB\r\n")))
}

func TestFixRobotPreparesOnlyCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	root := t.TempDir()
	must, _ := hamlet.Specifications(t)
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		must.Nil(os.WriteFile(filepath.Join(root, path), []byte(body), mode))
		must.Nil(os.Chmod(filepath.Join(root, path), mode))
	}
	write("robot.yaml", "tasks:\n  Probe:\n    shell: python -c 'pass'\nPATH: [.]\nPYTHONPATH: []\nartifactsDir: output\n", 0644)
	cases := []struct {
		name, body    string
		before, after os.FileMode
	}{
		{"sample.env", "value=1\n", 0644, 0644},
		{"module.py", "message = 'sample'\n", 0644, 0644},
		{"notes.txt", "control\n", 0644, 0644},
		{"private.cfg", "private\n", 0600, 0600},
		{"ordinary", "hello\n", 0640, 0640},
		{"via-shell.sh", "exit 0\r\n", 0644, 0644},
		{"partial", "#!/bin/sh\n", 0641, 0751},
		{"command.sh", "#!/bin/sh\r\nexit 0\r\n", 0644, 0755},
		{"command", "#!/bin/sh\nexit 0\n", 0644, 0755},
		{"script.py", "#!/usr/bin/env python\npass\n", 0644, 0755},
		{"existing", "#!/bin/sh\n", 0700, 0700},
		{".hidden", "#!/bin/sh\n", 0644, 0644},
	}
	for _, c := range cases {
		write(c.name, c.body, c.before)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	must.Nil(os.WriteFile(outside, []byte("#!/bin/sh\r\n"), 0600))
	must.Nil(os.Symlink(outside, filepath.Join(root, "link.sh")))
	for i := 0; i < 2; i++ {
		must.Nil(operations.FixRobot(filepath.Join(root, "robot.yaml")))
		for _, c := range cases {
			path := filepath.Join(root, c.name)
			info, err := os.Stat(path)
			must.Nil(err)
			if info.Mode().Perm() != c.after {
				t.Errorf("%s: mode %o, want %o", c.name, info.Mode().Perm(), c.after)
			}
			got, err := os.ReadFile(path)
			must.Nil(err)
			want := c.body
			if c.name == "via-shell.sh" {
				want = "exit 0\n"
			}
			if c.name == "command.sh" {
				want = "#!/bin/sh\nexit 0\n"
			}
			if string(got) != want {
				t.Errorf("%s: contents %q, want %q", c.name, got, want)
			}
		}
		info, err := os.Stat(outside)
		must.Nil(err)
		must.Equal(os.FileMode(0600), info.Mode().Perm())
		got, err := os.ReadFile(outside)
		must.Nil(err)
		must.Equal("#!/bin/sh\r\n", string(got))
	}
}
