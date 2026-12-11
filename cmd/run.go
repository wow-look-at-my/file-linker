// run.go holds cycleResult.

package cmd

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/wow-look-at-my/file-linker/internal/config"
	"github.com/wow-look-at-my/file-linker/internal/linker"
)

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run as a daemon: scan every interval until SIGINT or SIGTERM",
	Long: `Run as a daemon. The daemon scans every group, then waits for the config interval.
SIGHUP reads the config file again and starts a scan. A bad config on SIGHUP is
logged and the old config stays in use. SIGINT or SIGTERM stops the daemon.`,
	Args: cobra.NoArgs,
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
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		defer signal.Stop(hup)
		return daemon(ctx, ld, configPath, log, hup, nil)
	},
}

// cycleResult sums the stats of all groups in one cycle.
type cycleResult struct {
	Linked    int
	Reclaimed int64
	Errors    int
}

// daemon scans at each interval and at each value on hup, until ctx is done.
// A value on hup also reads the config file again. onCycle, when not nil, gets the result of each cycle.
func daemon(ctx context.Context, ld *config.Loader, path string, log *slog.Logger, hup <-chan os.Signal, onCycle func(cycleResult)) error {
	cfg, err := ld.Load(path)
	if err != nil {
		return err
	}
	l, err := linker.New(cfg, log)
	if err != nil {
		return err
	}

	log.Info("daemon start", "config", path, "interval", time.Duration(cfg.Interval), "groups", len(cfg.Groups))
	wait := time.Duration(0)
	if !cfg.RunOnStart {
		wait = time.Duration(cfg.Interval)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("daemon stop")
			return nil
		case <-hup:
			next, err := ld.Load(path)
			if err == nil {
				var nl *linker.Linker
				if nl, err = linker.New(next, log); err == nil {
					cfg, l = next, nl
					log.Info("config reloaded", "interval", time.Duration(cfg.Interval), "groups", len(cfg.Groups))
				}
			}
			if err != nil {
				log.Error("config reload failed, the old config stays in use", "config", path, "err", err)
			}
		case <-timer.C:
		}
		res := scan(ctx, l, log)
		if onCycle != nil {
			onCycle(res)
		}
		timer.Reset(time.Duration(cfg.Interval))
		log.Info("next scan", "at", time.Now().Add(time.Duration(cfg.Interval)).Format(time.RFC3339))
	}
}

func scan(ctx context.Context, l *linker.Linker, log *slog.Logger) cycleResult {
	stats, err := l.RunAll(ctx)
	var res cycleResult
	if err != nil && ctx.Err() == nil {
		log.Error("scan failed", "err", err)
		res.Errors++
	}
	for _, s := range stats {
		res.Linked += s.Linked
		res.Errors += s.Errors
		res.Reclaimed += s.BytesReclaimed
	}
	log.Info("cycle done", "linked", res.Linked, "reclaimed_bytes", res.Reclaimed, "errors", res.Errors)
	return res
}

func init() {
	rootCmd.AddCommand(runCmd)
}
