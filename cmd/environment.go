package cmd

import (
	"context"
	"io"

	"github.com/joshyorko/rcc/artifactprovider"
	"github.com/joshyorko/rcc/environmentlifecycle"
	"github.com/spf13/cobra"
)

type environmentCommandDependencies struct {
	newProvider        func(string) (artifactprovider.Provider, error)
	builder            func() environmentlifecycle.Builder
	publish            func(context.Context, environmentlifecycle.PublishRequest) (environmentlifecycle.PublishResult, error)
	acquire            func(context.Context, environmentlifecycle.AcquireRequest) (environmentlifecycle.AcquireResult, error)
	execute            func(context.Context, environmentlifecycle.Materializer, environmentlifecycle.Materialization, []string) (environmentlifecycle.ExecutionHandle, environmentlifecycle.ChildResult, error)
	executeWithStreams func(context.Context, environmentlifecycle.Materializer, environmentlifecycle.Materialization, []string, io.Reader, io.Writer, io.Writer) (environmentlifecycle.ExecutionHandle, environmentlifecycle.ChildResult, error)
	materializer       func() environmentlifecycle.Materializer
}

func defaultEnvironmentCommandDependencies() environmentCommandDependencies {
	return environmentCommandDependencies{
		newProvider: newProviderReference,
		builder:     func() environmentlifecycle.Builder { return environmentlifecycle.CurrentRCCBuilder{} },
		publish:     environmentlifecycle.Publish,
		acquire: func(ctx context.Context, request environmentlifecycle.AcquireRequest) (environmentlifecycle.AcquireResult, error) {
			return environmentlifecycle.NewAcquirer().Acquire(ctx, request)
		},
		execute:            environmentlifecycle.Execute,
		executeWithStreams: environmentlifecycle.ExecuteWithStreams,
		materializer:       func() environmentlifecycle.Materializer { return environmentlifecycle.NewLocalMaterializer() },
	}
}

func newEnvironmentCommand(dependencies environmentCommandDependencies) *cobra.Command {
	command := &cobra.Command{
		Use:   "env",
		Short: "Publish, acquire, and execute portable environments.",
		Args:  cobra.NoArgs,
	}
	command.AddCommand(
		newLockCommand(),
		newEnvironmentPublishCommand(dependencies),
		newEnvironmentAcquireCommand(dependencies),
		newEnvironmentExportCommand(dependencies),
		newEnvironmentExecCommand(dependencies),
		newEnvironmentLifecycleCommand(),
		newEnvironmentTrustCommand(),
		newEnvironmentCoordinateCommand(),
	)
	return command
}

func init() {
	rootCmd.AddCommand(newEnvironmentCommand(defaultEnvironmentCommandDependencies()))
	rootCmd.AddCommand(newProviderCommand(defaultProviderCommandDependencies()))
}
