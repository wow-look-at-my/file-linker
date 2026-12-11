// hash.go holds partialChunk.

package linker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sync"
)

// partialChunk is the size of the head and of the tail that the partial hash reads.
const partialChunk = 64 * 1024

type hashKind int

const (
	hashPartial hashKind = iota
	hashFull
)

// partialHash hashes the first and the last partialChunk bytes of the file.
func partialHash(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, partialChunk)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return "", err
	}
	h.Write(buf[:n])
	if size > 2*partialChunk {
		n, err := f.ReadAt(buf, size-partialChunk)
		if err != nil && err != io.EOF {
			return "", err
		}
		h.Write(buf[:n])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// fullHash hashes the whole file. It stops when ctx is done.
func fullHash(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, ctxReader{ctx, f}, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type hashResult struct {
	ino  *inode
	hash string
	err  error
}

// hashInodes hashes one path of each inode with a pool of workers. The cache supplies a hash when it can.
func (l *Linker) hashInodes(ctx context.Context, inodes []*inode, kind hashKind, st *Stats) []hashResult {
	results := make([]hashResult, len(inodes))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range l.cfg.HashWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				in := inodes[i]
				f := in.files[0]
				res := hashResult{ino: in}
				if e := l.cache.get(f); e != nil && (kind == hashPartial && e.Partial != "" || kind == hashFull && e.Full != "") {
					res.hash = e.Partial
					if kind == hashFull {
						res.hash = e.Full
					}
					results[i] = res
					continue
				}
				var read int64
				if kind == hashPartial {
					res.hash, res.err = partialHash(f.path, f.size)
					read = min(f.size, 2*partialChunk)
				} else {
					res.hash, res.err = fullHash(ctx, f.path)
					read = f.size
				}
				if res.err == nil {
					if kind == hashPartial {
						l.cache.put(f, res.hash, "")
					} else {
						l.cache.put(f, "", res.hash)
					}
					mu.Lock()
					st.BytesHashed += read
					mu.Unlock()
				}
				results[i] = res
			}
		}()
	}
	for i := range inodes {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}
