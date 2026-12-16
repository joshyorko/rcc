package operations

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/pathlib"
	"github.com/joshyorko/rcc/robot"
)

func ToUnix(content []byte) []byte {
	parts := bytes.Split(content, []byte{'\r'})
	return bytes.Join(parts, []byte{})
}

func fixShellFile(fullpath string) {
	content, err := os.ReadFile(fullpath)
	if err != nil || bytes.IndexByte(content, '\r') < 0 {
		return
	}
	common.Debug("Fixing newlines in file: %v", fullpath)
	err = pathlib.WriteFile(fullpath, ToUnix(content), 0o755)
	if err != nil {
		common.Log("Failure %v while fixing newlines in %v!", err, fullpath)
	}
}

// A PATH directory can also be the entire project. Only a script with an
// interpreter line opts into executable permissions, regardless of its filename.
func prepareScript(fullpath string, file os.FileInfo) {
	if !file.Mode().IsRegular() || strings.HasPrefix(file.Name(), ".") {
		return
	}
	// Shell files can also be invoked explicitly with sh, without a shebang.
	if strings.EqualFold(filepath.Ext(file.Name()), ".sh") {
		fixShellFile(fullpath)
	}
	handle, err := os.Open(fullpath)
	if err != nil {
		return
	}
	var header [256]byte
	n, _ := handle.Read(header[:])
	_ = handle.Close()
	line, _, _ := bytes.Cut(header[:n], []byte("\n"))
	if !bytes.HasPrefix(line, []byte("#!")) || !bytes.HasPrefix(bytes.TrimLeft(line[2:], " \t"), []byte("/")) {
		return
	}
	mode := file.Mode().Perm()
	if mode&0o100 == 0 {
		// Grant execute only to users who already have read permission.
		if err := os.Chmod(fullpath, mode|(mode&0o444)>>2); err != nil {
			_ = common.Debug("Failed to make script executable: %v", err)
		}
	}
}

func ensureFilesExecutable(dir string) {
	handle, err := os.Open(dir)
	if err != nil {
		return
	}
	defer handle.Close()
	files, err := handle.Readdir(-1)
	if err != nil {
		return
	}

	for _, file := range files {
		prepareScript(filepath.Join(dir, file.Name()), file)
	}
}

func FixRobot(robotFile string) error {
	config, err := robot.LoadRobotYaml(robotFile, false)
	if err != nil {
		return err
	}
	for _, path := range config.Paths() {
		ensureFilesExecutable(path)
	}
	return nil
}

func FixDirectory(dir string) error {
	primary := filepath.Join(dir, "robot.yaml")
	if pathlib.IsFile(primary) {
		return FixRobot(primary)
	}
	return nil
}
