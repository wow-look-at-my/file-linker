// cache.go holds cacheEntry.

package linker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// cacheEntry holds the hashes of one inode. Size and Mtime make a stale entry miss.
type cacheEntry struct {
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
	Partial string `json:"partial,omitempty"`
	Full    string `json:"full,omitempty"`
}

// hashCache maps "dev:ino" to the hashes of that inode.
// The daemon keeps it in memory between scans, and in a file when a path is set.
type hashCache struct {
	mu      sync.Mutex
	path    string
	entries map[string]*cacheEntry
	used    map[string]bool
	dirty   bool
}

func newHashCache(path string) (*hashCache, error) {
	c := &hashCache{path: path, entries: map[string]*cacheEntry{}, used: map[string]bool{}}
	if path == "" {
		return c, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cache file: %w", err)
	}
	if err := json.Unmarshal(b, &c.entries); err != nil {
		return nil, fmt.Errorf("cache file %s is corrupt (delete it to start again): %w", path, err)
	}
	return c, nil
}

func cacheKey(f fileInfo) string {
	return fmt.Sprintf("%d:%d", f.dev, f.ino)
}

func (c *hashCache) get(f fileInfo) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cacheKey(f)
	c.used[k] = true
	e := c.entries[k]
	if e == nil || e.Size != f.size || e.Mtime != f.mtime {
		return nil
	}
	return e
}

func (c *hashCache) put(f fileInfo, partial, full string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cacheKey(f)
	c.used[k] = true
	e := c.entries[k]
	if e == nil || e.Size != f.size || e.Mtime != f.mtime {
		e = &cacheEntry{Size: f.size, Mtime: f.mtime}
		c.entries[k] = e
	}
	if partial != "" {
		e.Partial = partial
	}
	if full != "" {
		e.Full = full
	}
	c.dirty = true
}

// finishCycle drops the entries that no scan of this cycle used, then writes the file.
func (c *hashCache) finishCycle() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if !c.used[k] {
			delete(c.entries, k)
			c.dirty = true
		}
	}
	c.used = map[string]bool{}
	if c.path == "" || !c.dirty {
		return nil
	}
	b, err := json.Marshal(c.entries)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".file-linker-cache-*")
	if err != nil {
		return fmt.Errorf("write cache file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write cache file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write cache file: %w", err)
	}
	if err := os.Rename(tmp.Name(), c.path); err != nil {
		return fmt.Errorf("write cache file: %w", err)
	}
	c.dirty = false
	return nil
}

func (c *hashCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
