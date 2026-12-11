// Package linker finds files with the same content and replaces the copies with hardlinks.
package linker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wow-look-at-my/file-linker/internal/config"
	"github.com/wow-look-at-my/go-containers/set"
)

// tmpPrefix starts the name of the temporary link that the linker renames over a copy.
const tmpPrefix = ".file-linker-"

// Stats counts the work of one scan.
type Stats struct {
	Group          string
	FilesSeen      int
	Candidates     int
	BytesHashed    int64
	Linked         int
	BytesReclaimed int64
	Errors         int
	Duration       time.Duration
}

// Linker scans the groups of a config. One Linker keeps its hash cache between scans.
type Linker struct {
	cfg   *config.Config
	cache *hashCache
	log   *slog.Logger
}

// New makes a Linker. It reads the cache file when the config names one.
func New(cfg *config.Config, log *slog.Logger) (*Linker, error) {
	c, err := newHashCache(cfg.CacheFile)
	if err != nil {
		return nil, err
	}
	return &Linker{cfg: cfg, cache: c, log: log}, nil
}

// inode is one inode and the paths to it that the scan found.
type inode struct {
	files []fileInfo
}

func (in *inode) first() fileInfo { return in.files[0] }

type bucketKey struct {
	dev  uint64
	size int64
	uid  uint32
	gid  uint32
	perm fs.FileMode
}

// RunAll scans every group, then writes the cache. It returns the stats of each group.
func (l *Linker) RunAll(ctx context.Context) ([]Stats, error) {
	var all []Stats
	for i := range l.cfg.Groups {
		if ctx.Err() != nil {
			return all, ctx.Err()
		}
		all = append(all, l.RunGroup(ctx, &l.cfg.Groups[i]))
	}
	if err := l.cache.finishCycle(); err != nil {
		l.log.Error("cache save failed", "file", l.cfg.CacheFile, "err", err)
		return all, err
	}
	return all, ctx.Err()
}

// RunGroup scans one group and links the duplicates in it.
func (l *Linker) RunGroup(ctx context.Context, g *config.Group) Stats {
	start := time.Now()
	st := Stats{Group: g.Name}
	log := l.log.With("group", g.Name)
	log.Info("scan start", "paths", g.Paths, "extensions", g.Extensions, "dry_run", l.cfg.DryRun)

	files := l.walk(ctx, g, log, &st)
	buckets := l.bucket(g, files)

	for _, inodes := range buckets {
		if ctx.Err() != nil {
			break
		}
		l.processBucket(ctx, inodes, log, &st)
	}

	st.Duration = time.Since(start)
	verb := "reclaimed"
	if l.cfg.DryRun {
		verb = "would_reclaim"
	}
	log.Info("scan done",
		"files", st.FilesSeen,
		"candidates", st.Candidates,
		"hashed", humanBytes(st.BytesHashed),
		"linked", st.Linked,
		verb, humanBytes(st.BytesReclaimed),
		"errors", st.Errors,
		"took", st.Duration.Round(time.Millisecond),
		"cancelled", ctx.Err() != nil,
	)
	return st
}

func (l *Linker) walk(ctx context.Context, g *config.Group, log *slog.Logger, st *Stats) []fileInfo {
	minSize := l.cfg.GroupMinSize(g)
	if minSize < 1 {
		minSize = 1
	}
	exts := set.New[string]()
	for _, e := range g.Extensions {
		exts.Add(e)
	}
	seen := set.New[string]()
	var out []fileInfo
	for _, root := range g.Paths {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				log.Error("walk error", "path", path, "err", err)
				st.Errors++
				if d != nil && d.IsDir() && path != root {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			if path != root && excluded(name, g.Exclude) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			if strings.HasPrefix(name, tmpPrefix) {
				return nil
			}
			if exts.Len() > 0 && !exts.Contains(strings.ToLower(filepath.Ext(name))) {
				return nil
			}
			if seen.Contains(path) {
				return nil
			}
			seen.Add(path)
			info, err := d.Info()
			if err != nil {
				log.Error("stat failed", "path", path, "err", err)
				st.Errors++
				return nil
			}
			if info.Size() < minSize {
				return nil
			}
			fi, err := fromFileInfo(path, info)
			if err != nil {
				log.Error("stat failed", "path", path, "err", err)
				st.Errors++
				return nil
			}
			out = append(out, fi)
			return nil
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Error("walk failed", "root", root, "err", err)
			st.Errors++
		}
	}
	st.FilesSeen = len(out)
	return out
}

func excluded(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}

// bucket groups the files by device and size, and by owner and mode unless the group ignores ownership.
// It drops each bucket that holds fewer than inodes, because there is nothing to link in it.
func (l *Linker) bucket(g *config.Group, files []fileInfo) [][]*inode {
	ignoreOwner := l.cfg.GroupIgnoreOwnership(g)
	byKey := map[bucketKey]map[uint64]*inode{}
	for _, f := range files {
		k := bucketKey{dev: f.dev, size: f.size}
		if !ignoreOwner {
			k.uid, k.gid, k.perm = f.uid, f.gid, f.perm
		}
		m := byKey[k]
		if m == nil {
			m = map[uint64]*inode{}
			byKey[k] = m
		}
		in := m[f.ino]
		if in == nil {
			in = &inode{}
			m[f.ino] = in
		}
		in.files = append(in.files, f)
	}
	var out [][]*inode
	for _, m := range byKey {
		if len(m) < 2 {
			continue
		}
		list := make([]*inode, 0, len(m))
		for _, in := range m {
			sort.Slice(in.files, func(i, j int) bool { return in.files[i].path < in.files[j].path })
			list = append(list, in)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].first().path < list[j].first().path })
		out = append(out, list)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].first().path < out[j][0].first().path })
	return out
}

// processBucket hashes the inodes of one bucket and links each set of inodes with the same hash.
func (l *Linker) processBucket(ctx context.Context, inodes []*inode, log *slog.Logger, st *Stats) {
	st.Candidates += len(inodes)
	size := inodes[0].first().size

	sets := l.groupByHash(ctx, inodes, hashPartial, log, st)
	// For a small file the partial hash already covers every byte.
	if size > 2*partialChunk {
		var full [][]*inode
		for _, s := range sets {
			full = append(full, l.groupByHash(ctx, s, hashFull, log, st)...)
		}
		sets = full
	}
	for _, s := range sets {
		if ctx.Err() != nil {
			return
		}
		l.linkSet(s, log, st)
	}
}

func (l *Linker) groupByHash(ctx context.Context, inodes []*inode, kind hashKind, log *slog.Logger, st *Stats) [][]*inode {
	byHash := map[string][]*inode{}
	var order []string
	for _, r := range l.hashInodes(ctx, inodes, kind, st) {
		if r.ino == nil {
			continue
		}
		if r.err != nil {
			if !errors.Is(r.err, context.Canceled) {
				log.Error("hash failed", "path", r.ino.first().path, "err", r.err)
				st.Errors++
			}
			continue
		}
		if _, ok := byHash[r.hash]; !ok {
			order = append(order, r.hash)
		}
		byHash[r.hash] = append(byHash[r.hash], r.ino)
	}
	var out [][]*inode
	for _, h := range order {
		if len(byHash[h]) >= 2 {
			out = append(out, byHash[h])
		}
	}
	return out
}

// pickKeeper returns the index of the inode that the other inodes link to.
// The inode with the most links wins, because then the fewest paths change. Then the oldest file wins.
func pickKeeper(set []*inode) int {
	best := 0
	for i := 1; i < len(set); i++ {
		a, b := set[i].first(), set[best].first()
		switch {
		case a.nlink > b.nlink:
			best = i
		case a.nlink == b.nlink && a.mtime < b.mtime:
			best = i
		}
	}
	return best
}

// linkSet replaces every path of every inode in set, except the keeper, with a hardlink to the keeper.
func (l *Linker) linkSet(set []*inode, log *slog.Logger, st *Stats) {
	k := pickKeeper(set)
	keeper := set[k].first()
	for i, in := range set {
		if i == k {
			continue
		}
		replaced := 0
		for _, f := range in.files {
			if l.cfg.DryRun {
				log.Info("would link", "path", f.path, "target", keeper.path, "size", humanBytes(f.size))
				replaced++
				continue
			}
			if err := replaceWithLink(keeper, f); err != nil {
				log.Error("link failed", "path", f.path, "target", keeper.path, "err", err)
				st.Errors++
				continue
			}
			log.Info("linked", "path", f.path, "target", keeper.path, "size", humanBytes(f.size))
			replaced++
		}
		st.Linked += replaced
		// The data is free only when no other link to the inode is left.
		if uint64(replaced) == in.first().nlink {
			st.BytesReclaimed += in.first().size
		} else if replaced > 0 {
			log.Info("old inode still has links outside this group",
				"path", in.first().path, "links", in.first().nlink, "replaced", replaced)
		}
	}
}

// replaceWithLink makes path f a hardlink to keeper. It first checks that neither file changed since the scan.
// The new link gets a temporary name and then a rename puts it in place, so f is never missing.
func replaceWithLink(keeper, f fileInfo) error {
	now, err := lstat(keeper.path)
	if err != nil {
		return fmt.Errorf("stat target: %w", err)
	}
	if !keeper.sameContent(now) {
		return errors.New("target changed since the scan")
	}
	now, err = lstat(f.path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if !f.sameContent(now) {
		return errors.New("file changed since the scan")
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(f.path), tmpPrefix+hex.EncodeToString(rnd[:])+".tmp")
	if err := os.Link(keeper.path, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
