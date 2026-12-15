package cmd

import (
	"errors"
	"path/filepath"

	"github.com/joshyorko/rcc/conda"
	"github.com/joshyorko/rcc/robot"
	"github.com/spf13/cobra"
)

func lockEnvironment(path string, robotInput bool) (*conda.Environment, error) {
	if robotInput || filepath.Base(path) == "robot.yaml" {
		config, err := robot.LoadRobotYaml(path, false)
		if err != nil {
			return nil, err
		}
		if !config.UsesConda() || config.HasHolozip() {
			return nil, errors.New("locked robot requires a Conda manifest and no holozip")
		}
		path = config.CondaConfigFile()
	}
	return conda.ReadLockManifest(path)
}

func selectLock(cmd *cobra.Command, path string) (func(), error) {
	if !cmd.Flags().Changed("locked") {
		return func() {}, nil
	}
	file, err := cmd.Flags().GetString("locked")
	if err != nil || file == "" {
		return nil, errors.New("--locked requires a dependency lock path")
	}
	env, err := lockEnvironment(path, cmd.Name() == "run")
	if err != nil {
		return nil, err
	}
	return conda.UseDependencyLock(env, file)
}

func newLockCommand() *cobra.Command {
	var path, out string
	var targets []string
	var check bool
	cmd := &cobra.Command{Use: "lock", Short: "Resolve or check a Rattler-only dependency lock", Args: cobra.NoArgs, SilenceUsage: true, RunE: func(cmd *cobra.Command, _ []string) error {
		env, err := lockEnvironment(path, cmd.Name() == "run")
		if err != nil {
			return err
		}
		if check {
			if cmd.Flags().Changed("target") {
				return errors.New("--check selects the native target")
			}
			release, err := conda.UseDependencyLock(env, out)
			if err == nil {
				release()
			}
			return err
		}
		return conda.GenerateDependencyLock(env, targets, out)
	}}
	cmd.Flags().StringVarP(&path, "environment", "e", "robot.yaml", "Path to robot.yaml, conda.yaml or package.yaml")
	cmd.Flags().StringVarP(&out, "output", "o", "rcc.lock.json", "Dependency lock path")
	cmd.Flags().StringSliceVar(&targets, "target", []string{"linux-64"}, "Conda target subdirs (comma separated)")
	cmd.Flags().BoolVar(&check, "check", false, "Validate the native entry without solving or installing")
	return cmd
}
