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

	"github.com/wow-look-at-my/file-linker/internal/config"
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

func testLoader(t *testing.T) *config.Loader {
	t.Helper()
	schema, err := os.ReadFile("../config.schema.json")
	require.NoError(t, err)
	ld, err := config.NewLoader(schema)
	require.NoError(t, err)
	return ld
}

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
	ld := testLoader(t)
	go func() { done <- daemon(ctx, ld, cfgPath, quietLog(), hup, func(r cycleResult) { cycles <- r }) }()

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
	ld := testLoader(t)
	go func() { _ = daemon(ctx, ld, cfgPath, quietLog(), hup, func(r cycleResult) { cycles <- r }) }()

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
	err := daemon(context.Background(), testLoader(t), cfgPath, quietLog(), nil, nil)
	require.ErrorContains(t, err, "at least one group")
}

func TestCheckPrintsDefaults(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{map[string]any{"paths": []string{"/data"}}}})

	var out bytes.Buffer
	require.NoError(t, check(testLoader(t), cfgPath, &out))
	var got map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	schema, err := os.ReadFile("../config.schema.json")
	require.NoError(t, err)
	var doc struct {
		Properties struct {
			MinSize struct {
				Default float64 `json:"default"`
			} `json:"min_size"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(schema, &doc))
	assert.InDelta(t, doc.Properties.MinSize.Default, got["min_size"], 0, "check prints the schema default")
	assert.Contains(t, got, "interval")
}

func TestCheckBadConfig(t *testing.T) {
	require.Error(t, check(testLoader(t), filepath.Join(t.TempDir(), "none.json"), io.Discard))
}

func TestOnceLinksAndDryRun(t *testing.T) {
	data := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"min_size": 1, "groups": []any{map[string]any{"paths": []string{data}}}})
	a, b := writePair(t, data, "x", 4)

	require.NoError(t, once(context.Background(), testLoader(t), cfgPath, true, quietLog()))
	assert.False(t, sameFile(t, a, b))

	require.NoError(t, once(context.Background(), testLoader(t), cfgPath, false, quietLog()))
	assert.True(t, sameFile(t, a, b))
}

func TestOnceFailsOnScanErrors(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{map[string]any{"paths": []string{filepath.Join(t.TempDir(), "missing")}}}})
	require.ErrorContains(t, once(context.Background(), testLoader(t), cfgPath, false, quietLog()), "1 errors during the scan")
}

func TestOnceInterrupted(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{"groups": []any{map[string]any{"paths": []string{t.TempDir()}}}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorContains(t, once(ctx, testLoader(t), cfgPath, false, quietLog()), "interrupted")
}

func TestNewLogger(t *testing.T) {
	var out bytes.Buffer
	log, err := newLogger("json", &out)
	require.NoError(t, err)
	log.Info("hello")
	assert.Contains(t, out.String(), `"msg":"hello"`)

	_, err = newLogger("text", io.Discard)
	require.NoError(t, err)

	_, err = newLogger("xml", io.Discard)
	require.ErrorContains(t, err, "--log-format must be text or json")
}
