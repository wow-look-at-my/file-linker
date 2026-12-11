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
		log, err := newLogger()
		if err != nil {
			return err
		}
		cfg, err := config.Load(configPath)
		if err != nil {
			return err
		}
		l, err := linker.New(cfg, log)
		if err != nil {
			return err
		}

		ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		defer signal.Stop(hup)

		log.Info("daemon start", "config", configPath, "interval", time.Duration(cfg.Interval), "groups", len(cfg.Groups))
		wait := time.Duration(0)
		if !cfg.ShouldRunOnStart() {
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
				next, err := config.Load(configPath)
				if err != nil {
					log.Error("config reload failed, the old config stays in use", "config", configPath, "err", err)
					continue
				}
				nl, err := linker.New(next, log)
				if err != nil {
					log.Error("config reload failed, the old config stays in use", "config", configPath, "err", err)
					continue
				}
				cfg, l = next, nl
				log.Info("config reloaded", "interval", time.Duration(cfg.Interval), "groups", len(cfg.Groups))
			case <-timer.C:
			}
			scan(ctx, l, log)
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(time.Duration(cfg.Interval))
			log.Info("next scan", "at", time.Now().Add(time.Duration(cfg.Interval)).Format(time.RFC3339))
		}
	},
}

func scan(ctx context.Context, l *linker.Linker, log *slog.Logger) {
	stats, err := l.RunAll(ctx)
	if err != nil && ctx.Err() == nil {
		log.Error("scan failed", "err", err)
	}
	var linked, errs int
	var reclaimed int64
	for _, s := range stats {
		linked += s.Linked
		errs += s.Errors
		reclaimed += s.BytesReclaimed
	}
	log.Info("cycle done", "linked", linked, "reclaimed_bytes", reclaimed, "errors", errs)
}

func init() {
	rootCmd.AddCommand(runCmd)
}
