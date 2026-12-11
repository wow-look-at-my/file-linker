// once.go holds once.

package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/wow-look-at-my/file-linker/internal/config"
	"github.com/wow-look-at-my/file-linker/internal/linker"
)

var onceDryRun bool

var onceCmd = &cobra.Command{
	Use:   "once",
	Short: "Scan every group one time, then exit",
	Long:  "Scan every group one time, then exit. The exit status is 1 when any file had an error.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		log, err := newLogger(logFormat, os.Stdout)
		if err != nil {
			return err
		}
		ld, err := loader()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		return once(ctx, ld, configPath, onceDryRun, log)
	},
}

// once scans every group of the config at path one time.
// It fails when the scan had any error, so the exit status shows a partial scan.
func once(ctx context.Context, ld *config.Loader, path string, dryRun bool, log *slog.Logger) error {
	cfg, err := ld.Load(path)
	if err != nil {
		return err
	}
	if dryRun {
		cfg.DryRun = true
	}
	l, err := linker.New(cfg, log)
	if err != nil {
		return err
	}
	stats, err := l.RunAll(ctx)
	if errors.Is(err, context.Canceled) {
		return errors.New("interrupted")
	}
	if err != nil {
		return err
	}
	errs := 0
	for _, s := range stats {
		errs += s.Errors
	}
	if errs > 0 {
		return fmt.Errorf("%d errors during the scan, see the log", errs)
	}
	return nil
}

func init() {
	onceCmd.Flags().BoolVarP(&onceDryRun, "dry-run", "n", false, "report what would be linked, change nothing")
	rootCmd.AddCommand(onceCmd)
}
