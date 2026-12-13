// Package cli implements the alkali command line.
package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/config"
)

var (
	cfgPath string
	verbose bool
	version = "0.1.0"
)

// Execute runs the CLI.
func Execute() error {
	root := &cobra.Command{
		Use:   "alkali",
		Short: "Local, multimodal semantic search for your files",
		Long: "Alkali indexes the files dsearch already knows about, embeds their\n" +
			"text, images, audio and video with EmbeddingGemma 2, and searches them\n" +
			"by meaning. Everything runs locally.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runOnboard(cmd, false)
		},
	}
	root.SetVersionTemplate("alkali {{.Version}}\n")
	root.PersistentFlags().StringVarP(&cfgPath, "config", "c", "", "config file (default ~/.config/alkali/config.toml)")
	root.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "verbose output")

	root.AddCommand(
		newInitCmd(),
		newSetupCmd(),
		newServeCmd(),
		newGUICmd(),
		newIndexCmd(),
		newSearchCmd(),
		newStatusCmd(),
		newInspectCmd(),
		newLintCmd(),
		newDoctorCmd(),
		newModelCmd(),
		newServerCmd(),
		newWatchCmd(),
		newEvalCmd(),
		newVersionCmd(),
	)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return root.ExecuteContext(ctx)
}

func load() (*config.Config, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("alkali %s\n", version)
		},
	}
}
