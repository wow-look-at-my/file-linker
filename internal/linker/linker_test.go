package linker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/file-linker/internal/config"
)

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

func content(seed byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i%251)
	}
	return b
}

func ino(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := lstat(path)
	require.NoError(t, err)
	return fi.ino
}

type groupOpt func(map[string]any)

func newLinker(t *testing.T, paths []string, top map[string]any, opts ...groupOpt) *Linker {
	t.Helper()
	g := map[string]any{"name": "test", "paths": paths}
	for _, o := range opts {
		o(g)
	}
	raw := map[string]any{"min_size": 1, "groups": []any{g}}
	for k, v := range top {
		raw[k] = v
	}
	b, err := json.Marshal(raw)
	require.NoError(t, err)
	schema, err := os.ReadFile("../../config.schema.json")
	require.NoError(t, err)
	ld, err := config.NewLoader(schema)
	require.NoError(t, err)
	cfg, err := ld.Parse(b)
	require.NoError(t, err)
	l, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return l
}

func run(t *testing.T, l *Linker) Stats {
	t.Helper()
	stats, err := l.RunAll(context.Background())
	require.NoError(t, err)
	require.Len(t, stats, 1)
	return stats[0]
}

func TestLinksDuplicatesAcrossDirs(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a", "x.bin"), filepath.Join(root, "b", "y.bin")
	data := content(1, 5000)
	writeFile(t, a, data)
	writeFile(t, b, data)

	st := run(t, newLinker(t, []string{filepath.Join(root, "a"), filepath.Join(root, "b")}, nil))

	assert.Equal(t, ino(t, a), ino(t, b))
	assert.Equal(t, 1, st.Linked)
	assert.Equal(t, int64(5000), st.BytesReclaimed)
	assert.Zero(t, st.Errors)
	got, err := os.ReadFile(b)
	require.NoError(t, err)
	assert.Equal(t, data, got)
}

func TestSecondRunFindsNothing(t *testing.T) {
	root := t.TempDir()
	data := content(2, 3000)
	writeFile(t, filepath.Join(root, "1.bin"), data)
	writeFile(t, filepath.Join(root, "2.bin"), data)
	writeFile(t, filepath.Join(root, "3.bin"), data)
	l := newLinker(t, []string{root}, nil)

	st := run(t, l)
	assert.Equal(t, 2, st.Linked)
	assert.Equal(t, int64(6000), st.BytesReclaimed)

	st = run(t, l)
	assert.Zero(t, st.Linked)
	assert.Zero(t, st.Candidates)
}

func TestSameSizeDifferentContentNotLinked(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.bin"), filepath.Join(root, "b.bin")
	writeFile(t, a, content(1, 4000))
	writeFile(t, b, content(9, 4000))

	st := run(t, newLinker(t, []string{root}, nil))

	assert.NotEqual(t, ino(t, a), ino(t, b))
	assert.Zero(t, st.Linked)
	assert.Equal(t, 2, st.Candidates)
}

func TestLargeFilesDifferInMiddleNotLinked(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.bin"), filepath.Join(root, "b.bin")
	data := content(3, 1<<20)
	writeFile(t, a, data)
	other := bytes.Clone(data)
	other[len(other)/2] ^= 0xff
	writeFile(t, b, other)

	st := run(t, newLinker(t, []string{root}, nil))

	assert.NotEqual(t, ino(t, a), ino(t, b), "the partial hash matches, so only the full hash can tell them apart")
	assert.Zero(t, st.Linked)
	assert.Equal(t, int64(2*2*partialChunk+2*(1<<20)), st.BytesHashed)
}

func TestLargeIdenticalFilesLinked(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.bin"), filepath.Join(root, "b.bin")
	data := content(4, 3<<20)
	writeFile(t, a, data)
	writeFile(t, b, data)

	st := run(t, newLinker(t, []string{root}, nil))

	assert.Equal(t, ino(t, a), ino(t, b))
	assert.Equal(t, int64(3<<20), st.BytesReclaimed)
}

func TestExtensionFilter(t *testing.T) {
	root := t.TempDir()
	data := content(5, 2000)
	mkv1, mkv2 := filepath.Join(root, "a.MKV"), filepath.Join(root, "b.mkv")
	txt1, txt2 := filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	for _, p := range []string{mkv1, mkv2, txt1, txt2} {
		writeFile(t, p, data)
	}

	st := run(t, newLinker(t, []string{root}, nil, func(g map[string]any) {
		g["extensions"] = []string{"mkv", ".mp4"}
	}))

	assert.Equal(t, ino(t, mkv1), ino(t, mkv2), "the extension match ignores case")
	assert.NotEqual(t, ino(t, txt1), ino(t, txt2))
	assert.NotEqual(t, ino(t, mkv1), ino(t, txt1))
	assert.Equal(t, 2, st.FilesSeen)
}

func TestExcludePattern(t *testing.T) {
	root := t.TempDir()
	data := content(6, 2000)
	keep, skipDir, skipFile := filepath.Join(root, "a.bin"), filepath.Join(root, ".git", "b.bin"), filepath.Join(root, "c.part")
	for _, p := range []string{keep, skipDir, skipFile} {
		writeFile(t, p, data)
	}

	st := run(t, newLinker(t, []string{root}, nil, func(g map[string]any) {
		g["exclude"] = []string{".git", "*.part"}
	}))

	assert.Equal(t, 1, st.FilesSeen)
	assert.NotEqual(t, ino(t, keep), ino(t, skipDir))
	assert.NotEqual(t, ino(t, keep), ino(t, skipFile))
}

func TestMinSize(t *testing.T) {
	root := t.TempDir()
	data := content(7, 100)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)

	st := run(t, newLinker(t, []string{root}, map[string]any{"min_size": 101}))

	assert.Zero(t, st.FilesSeen)
	assert.NotEqual(t, ino(t, a), ino(t, b))
}

func TestDryRunChangesNothing(t *testing.T) {
	root := t.TempDir()
	data := content(8, 2000)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)

	st := run(t, newLinker(t, []string{root}, map[string]any{"dry_run": true}))

	assert.NotEqual(t, ino(t, a), ino(t, b))
	assert.Equal(t, 1, st.Linked)
	assert.Equal(t, int64(2000), st.BytesReclaimed)
}

func TestDifferentModeNeedsIgnoreOwnership(t *testing.T) {
	root := t.TempDir()
	data := content(9, 2000)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)
	require.NoError(t, os.Chmod(b, 0o600))

	st := run(t, newLinker(t, []string{root}, nil))
	assert.Zero(t, st.Linked)
	assert.NotEqual(t, ino(t, a), ino(t, b))

	st = run(t, newLinker(t, []string{root}, nil, func(g map[string]any) { g["ignore_ownership"] = true }))
	assert.Equal(t, 1, st.Linked)
	assert.Equal(t, ino(t, a), ino(t, b))
}

func TestKeeperIsInodeWithMostLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	data := content(10, 2000)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)
	require.NoError(t, os.Link(b, filepath.Join(outside, "b-link")))
	bIno := ino(t, b)

	st := run(t, newLinker(t, []string{root}, nil))

	assert.Equal(t, bIno, ino(t, a), "b has a second link, so b is kept")
	assert.Equal(t, 1, st.Linked)
	assert.Equal(t, int64(2000), st.BytesReclaimed)
}

func TestNoReclaimWhenOldInodeHasOutsideLink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	data := content(11, 2000)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)
	require.NoError(t, os.Link(a, filepath.Join(outside, "a-link")))
	require.NoError(t, os.Link(b, filepath.Join(outside, "b-link")))

	st := run(t, newLinker(t, []string{root}, nil))

	assert.Equal(t, ino(t, a), ino(t, b))
	assert.Equal(t, 1, st.Linked)
	assert.Zero(t, st.BytesReclaimed, "the replaced inode lives on through its outside link")
}

func TestSymlinksIgnored(t *testing.T) {
	root := t.TempDir()
	data := content(12, 2000)
	a := filepath.Join(root, "a")
	writeFile(t, a, data)
	require.NoError(t, os.Symlink(a, filepath.Join(root, "s")))

	st := run(t, newLinker(t, []string{root}, nil))

	assert.Equal(t, 1, st.FilesSeen)
	fi, err := os.Lstat(filepath.Join(root, "s"))
	require.NoError(t, err)
	assert.NotZero(t, fi.Mode()&os.ModeSymlink)
}

func TestOverlappingPathsCountOnce(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "a"), content(13, 2000))

	st := run(t, newLinker(t, []string{root, filepath.Join(root, "sub")}, nil))

	assert.Equal(t, 1, st.FilesSeen)
	assert.Zero(t, st.Linked)
}

func TestMissingPathIsAnError(t *testing.T) {
	root := t.TempDir()
	st := run(t, newLinker(t, []string{filepath.Join(root, "nope")}, nil))
	assert.Equal(t, 1, st.Errors)
}

func TestReplaceRefusesChangedFile(t *testing.T) {
	root := t.TempDir()
	data := content(14, 2000)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, data)
	writeFile(t, b, data)
	keeper, err := lstat(a)
	require.NoError(t, err)
	target, err := lstat(b)
	require.NoError(t, err)

	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(b, later, later))
	require.ErrorContains(t, replaceWithLink(keeper, target), "file changed since the scan")

	require.NoError(t, os.Chtimes(a, later, later))
	require.ErrorContains(t, replaceWithLink(keeper, target), "target changed since the scan")
	assert.NotEqual(t, ino(t, a), ino(t, b))

	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "no temporary file is left behind")
}

func TestCacheFileSkipsRehash(t *testing.T) {
	root := t.TempDir()
	cacheFile := filepath.Join(t.TempDir(), "cache.json")
	writeFile(t, filepath.Join(root, "a"), content(15, 300000))
	writeFile(t, filepath.Join(root, "b"), content(16, 300000))
	top := map[string]any{"cache_file": cacheFile}

	st := run(t, newLinker(t, []string{root}, top))
	assert.Positive(t, st.BytesHashed)
	_, err := os.Stat(cacheFile)
	require.NoError(t, err)

	st = run(t, newLinker(t, []string{root}, top))
	assert.Zero(t, st.BytesHashed, "a new Linker reads the hashes from the cache file")
	assert.Zero(t, st.Linked)
}

func TestCacheMissesAfterModify(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFile(t, a, content(17, 2000))
	writeFile(t, b, content(18, 2000))
	l := newLinker(t, []string{root}, nil)

	st := run(t, l)
	assert.Zero(t, st.Linked)

	writeFile(t, b, content(17, 2000))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(b, later, later))
	st = run(t, l)
	assert.Equal(t, 1, st.Linked)
	assert.Equal(t, ino(t, a), ino(t, b))
}

func TestCancelStopsScan(t *testing.T) {
	root := t.TempDir()
	data := content(19, 2000)
	writeFile(t, filepath.Join(root, "a"), data)
	writeFile(t, filepath.Join(root, "b"), data)
	l := newLinker(t, []string{root}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := l.RunAll(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotEqual(t, ino(t, filepath.Join(root, "a")), ino(t, filepath.Join(root, "b")))
}

func TestHumanBytes(t *testing.T) {
	assert.Equal(t, "512 B", humanBytes(512))
	assert.Equal(t, "1.5 KiB", humanBytes(1536))
	assert.Equal(t, "3.0 GiB", humanBytes(3<<30))
}
