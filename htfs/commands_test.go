package htfs_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/htfs"
)

func TestRobotBlueprintsBounded(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for name, content := range map[string]string{
		"robot.yaml": "tasks: {Hello: {shell: python}}\ncondaConfigFile: a.yaml\nartifactsDir: output\n",
		"a.yaml":     "dependencies: [python]\n",
		"b.yaml":     "dependencies: [python]\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	a := filepath.Join(dir, "a.yaml")
	inputs := []string{"a.yaml", a, "./b.yaml", "b.yaml", "missing.yaml"}
	if err := os.Symlink("a.yaml", "alias.yaml"); err == nil {
		inputs = append(inputs, "alias.yaml")
	} else {
		t.Logf("excluding symlinks: %v", err)
	}
	for _, robot := range []string{"", "robot.yaml"} {
		var check func([]string)
		check = func(args []string) {
			var want []string
			haveA, haveB := robot != "", false
			if haveA {
				want = append(want, a)
			}
			for _, arg := range args {
				switch arg {
				case "a.yaml", a, "alias.yaml":
					if haveA {
						continue
					}
					haveA = true
				case "b.yaml", "./b.yaml":
					if haveB {
						continue
					}
					haveB = true
				}
				want = append(want, arg)
			}
			_, got := htfs.RobotBlueprints(args, robot)
			if !slices.Equal(got, want) {
				t.Fatalf("robot=%q args=%q: got %q, want %q", robot, args, got, want)
			}
			if len(args) < 3 {
				for _, next := range inputs {
					check(append(args, next))
				}
			}
		}
		check(nil)
	}
}

func TestComposeFinalBlueprintWithRobot(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	const plan = `dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  package-managers: {conda: uv-runtime, pypi: uv}
  dependencies:
    - python=3.12.8
    - pip: [requests==2.32.4]
`
	for name, content := range map[string]string{
		"robot.yaml": "tasks: {Hello: {shell: python}}\ncondaConfigFile: conda.yaml\nartifactsDir: output\n",
		"conda.yaml": plan,
		"copy.yaml":  plan,
		"base.yaml":  "dependencies: [python=3.12.8]\n",
		"extra.yaml": "dependencies: [ca-certificates]\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, baseline, err := htfs.ComposeFinalBlueprint(nil, "robot.yaml", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"conda.yaml", filepath.Join(dir, "conda.yaml")} {
		_, got, err := htfs.ComposeFinalBlueprint([]string{path}, "robot.yaml", false)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		} else if common.BlueprintHash(got) != common.BlueprintHash(baseline) {
			t.Errorf("%s changed the robot blueprint hash", path)
		}
	}

	for _, path := range []string{"copy.yaml", "extra.yaml"} {
		_, _, err := htfs.ComposeFinalBlueprint([]string{path}, "robot.yaml", false)
		if err == nil || !strings.Contains(err.Error(), "cannot merge an explicit provider plan with another blueprint") {
			t.Errorf("%s: expected provider merge rejection, got %v", path, err)
		}
	}

	_, merged, err := htfs.ComposeFinalBlueprint([]string{"base.yaml", "extra.yaml"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(merged), "python=3.12.8") || !strings.Contains(string(merged), "ca-certificates") {
		t.Errorf("expected both classic dependencies in %s", merged)
	}
}
