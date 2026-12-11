package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, path string, cfg map[string]any) {
	t.Helper()
	b, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, b, 0o644))
}

func writePair(t *testing.T, dir, prefix string, seed byte) (string, string) {
	t.Helper()
	data := bytes.Repeat([]byte{seed}, 3000)
	a, b := filepath.Join(dir, prefix+"-a"), filepath.Join(dir, prefix+"-b")
	require.NoError(t, os.WriteFile(a, data, 0o644))
	require.NoError(t, os.WriteFile(b, data, 0o644))
	return a, b
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err := os.Stat(a)
	require.NoError(t, err)
	fb, err := os.Stat(b)
	require.NoError(t, err)
	return os.SameFile(fa, fb)
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func next(t *testing.T, cycles <-chan cycleResult) cycleResult {
	t.Helper()
	select {
	case r := <-cycles:
		return r
	case <-time.After(10 * time.Second):
		require.FailNow(t, "no scan cycle within 10s")
		return cycleResult{}
	}
}

func TestDaemonScansOnStartAndOnHup(t *testing.T) {
	data := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := map[string]any{"min_size": 1, "groups": []any{map[string]any{"paths": []string{data}}}}
	writeConfig(t, cfgPath, cfg)
	a1, b1 := writePair(t, data, "one", 1)

	ctx, cancel := context.WithCancel(context.Background())
	hup := make(chan os.Signal, 1)
	cycles := make(chan cycleResult, 4)
	done := make(chan error, 1)
	go func() { done <- daemon(ctx, cfgPath, quietLog(), hup, func(r cycleResult) { cycles <- r }) }()

	r := next(t, cycles)
	assert.Equal(t, 1, r.Linked, "the first scan runs at start")
	assert.True(t, sameFile(t, a1, b1))

	a2, b2 := writePair(t, data, "two", 2)
	cfg["dry_run"] = true
	writeConfig(t, cfgPath, cfg)
	hup <- syscall.SIGHUP
	r = next(t, cycles)
	assert.Equal(t, 1, r.Linked)
	assert.False(t, sameFile(t, a2, b2), "the reloaded config is a dry run")

	require.NoError(t, os.WriteFile(cfgPath, []byte("not json"), 0o644))
	hup <- syscall.SIGHUP
	r = next(t, cycles)
	assert.Equal(t, 1, r.Linked, "a bad config keeps the old dry-run config in use")
	assert.False(t, sameFile(t, a2, b2))

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "daemon did not stop")
	}
}

func TestDaemonWaitsWhenRunOnStartIsFalse(t *testing.T) {
	data := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{
		"min_size":     1,
		"run_on_start": false,
		"groups":       []any{map[string]any{"paths": []string{data}}},
	})
	writePair(t, data, "p", 3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hup := make(chan os.Signal, 1)
	cycles := make(chan cycleResult, 2)
	go func() { _ = daemon(ctx, cfgPath, quietLog(), hup, func(r cycleResult) { cycles <- r }) }()

	select {
	case <-cycles:
		require.FailNow(t, "scan ran at start")
	case <-time.After(200 * time.Millisecond):
	}
	hup <- syscall.SIGHUP
	assert.Equal(t, 1, next(t, cycles).Linked)
}

func TestDaemonBadConfigFails(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{}})
	err := daemon(context.Background(), cfgPath, quietLog(), nil, nil)
	require.ErrorContains(t, err, "at least one group")
}

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs(args)
	onceDryRun = false
	err := rootCmd.Execute()
	return out.String(), err
}

func TestCheckPrintsDefaults(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{map[string]any{"paths": []string{"/data"}}}})

	out, err := execute(t, "check", "-c", cfgPath)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	assert.Equal(t, "1h0m0s", got["interval"])
	assert.InDelta(t, 4096, got["min_size"], 0)
}

func TestOnceLinksAndDryRun(t *testing.T) {
	data := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"min_size": 1, "groups": []any{map[string]any{"paths": []string{data}}}})
	a, b := writePair(t, data, "x", 4)

	_, err := execute(t, "once", "-c", cfgPath, "--dry-run")
	require.NoError(t, err)
	assert.False(t, sameFile(t, a, b))

	_, err = execute(t, "once", "-c", cfgPath, "--log-format", "json")
	require.NoError(t, err)
	assert.True(t, sameFile(t, a, b))
}

func TestOnceFailsOnScanErrors(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{map[string]any{"paths": []string{filepath.Join(t.TempDir(), "missing")}}}})
	_, err := execute(t, "once", "-c", cfgPath)
	require.ErrorContains(t, err, "1 errors during the scan")
}

func TestBadLogFormat(t *testing.T) {
	_, err := execute(t, "once", "--log-format", "xml")
	require.ErrorContains(t, err, "--log-format must be text or json")
	logFormat = "text"
}
