// Package cmd holds the CLI commands. Each command registers itself in its own file.
package cmd

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/wow-look-at-my/file-linker/internal/config"
)

var (
	configPath string
	logFormat  string
	// schemaJSON is the embedded config schema. Execute sets it, and loader reads its defaults.
	schemaJSON []byte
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

// Execute runs the root command. schema is the config JSON schema, the only source of the config defaults.
func Execute(schema []byte) error {
	schemaJSON = schema
	return rootCmd.Execute()
}

func loader() (*config.Loader, error) {
	return config.NewLoader(schemaJSON)
}

func newLogger(format string, w io.Writer) (*slog.Logger, error) {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	switch format {
	case "text":
		return slog.New(slog.NewTextHandler(w, opts)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	default:
		return nil, fmt.Errorf("--log-format must be text or json, not %q", format)
	}
}
