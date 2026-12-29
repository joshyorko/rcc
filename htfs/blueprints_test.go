package htfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
)

const providerPlanYAML = `dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  package-managers: {conda: uv-runtime, pypi: uv}
  dependencies:
    - python=3.12.8
    - pip:
        - requests==2.32.4
`

const classicCondaA = `channels:
  - conda-forge
dependencies:
  - python=3.12.8
`

const classicCondaB = `channels:
  - conda-forge
dependencies:
  - pip=24.0
`

const testRobotYAML = `tasks:
  Hello:
    shell: python -c "print('hello')"
condaConfigFile: conda.yaml
artifactsDir: output
`

func setupRobotFolder(t *testing.T, condaContent string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	robotFile := filepath.Join(dir, "robot.yaml")
	condaFile := filepath.Join(dir, "conda.yaml")
	if err := os.WriteFile(robotFile, []byte(testRobotYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(condaFile, []byte(condaContent), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, robotFile, condaFile
}

func TestComposeFinalBlueprintDeduplicatesProviderPlanFromRobot(t *testing.T) {
	dir, robotFile, condaFile := setupRobotFolder(t, providerPlanYAML)

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	_, baseBlueprint, err := ComposeFinalBlueprint(nil, robotFile, false)
	if err != nil {
		t.Fatalf("baseline robot-only blueprint failed: %v", err)
	}
	baseHash := common.BlueprintHash(baseBlueprint)

	t.Run("relative path matches robot condaConfigFile", func(t *testing.T) {
		_, bp, err := ComposeFinalBlueprint([]string{"conda.yaml"}, "robot.yaml", false)
		if err != nil {
			t.Fatalf("expected relative duplicate provider plan to succeed, got: %v", err)
		}
		if got := common.BlueprintHash(bp); got != baseHash {
			t.Fatalf("blueprint hash mismatch: got %s, want %s", got, baseHash)
		}
	})

	t.Run("absolute path matches robot condaConfigFile", func(t *testing.T) {
		_, bp, err := ComposeFinalBlueprint([]string{condaFile}, "robot.yaml", false)
		if err != nil {
			t.Fatalf("expected absolute duplicate provider plan to succeed, got: %v", err)
		}
		if got := common.BlueprintHash(bp); got != baseHash {
			t.Fatalf("blueprint hash mismatch: got %s, want %s", got, baseHash)
		}
	})

	t.Run("provider plan with a different file still fails", func(t *testing.T) {
		otherFile := filepath.Join(dir, "other.yaml")
		if err := os.WriteFile(otherFile, []byte(classicCondaA), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, err := ComposeFinalBlueprint([]string{otherFile}, "robot.yaml", false)
		if err == nil {
			t.Fatal("expected error when combining provider plan with another blueprint")
		}
		if !strings.Contains(err.Error(), "cannot merge an explicit provider plan with another blueprint") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestComposeFinalBlueprintMergesDistinctClassicFiles(t *testing.T) {
	dir, _, _ := setupRobotFolder(t, classicCondaA)
	otherFile := filepath.Join(dir, "extra.yaml")
	if err := os.WriteFile(otherFile, []byte(classicCondaB), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	_, bp, err := ComposeFinalBlueprint([]string{otherFile}, "robot.yaml", false)
	if err != nil {
		t.Fatalf("expected merging two classic files to succeed, got: %v", err)
	}
	text := string(bp)
	if !strings.Contains(text, "python=3.12.8") || !strings.Contains(text, "pip=24.0") {
		t.Fatalf("merged blueprint missing dependencies:\n%s", text)
	}
}
