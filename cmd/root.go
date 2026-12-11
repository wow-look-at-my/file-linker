// Package cmd holds the CLI commands. Each command registers itself in its own file.
package cmd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
)

var (
	configPath string
	logFormat  string
)

var rootCmd = &cobra.Command{
	Use:   "file-linker",
	Short: "Replace duplicate files with hardlinks to save disk space",
	Long: `file-linker scans sets of directories for files of the same size, hashes them,
and replaces each copy with a hardlink to one kept file.`,
	SilenceUsage: true,
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&configPath, "config", "c", "config.json", "path to the JSON config file")
	rootCmd.PersistentFlags().StringVar(&logFormat, "log-format", "text", "log format: text or json")
}

// Execute runs the root command.
func Execute() error {
	return rootCmd.Execute()
}

func newLogger() (*slog.Logger, error) {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	switch logFormat {
	case "text":
		return slog.New(slog.NewTextHandler(os.Stdout, opts)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(os.Stdout, opts)), nil
	default:
		return nil, fmt.Errorf("--log-format must be text or json, not %q", logFormat)
	}
}
