//go:build unix

// fileinfo.go holds fileInfo.

package linker

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// fileInfo is one path and the inode data that the linker compares.
type fileInfo struct {
	path  string
	dev   uint64
	ino   uint64
	size  int64
	mtime int64
	nlink uint64
	uid   uint32
	gid   uint32
	perm  fs.FileMode
}

func lstat(path string) (fileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return fileInfo{}, err
	}
	return fromFileInfo(path, fi)
}

func fromFileInfo(path string, fi fs.FileInfo) (fileInfo, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileInfo{}, fmt.Errorf("%s: no unix stat data", path)
	}
	return fileInfo{
		path:  path,
		dev:   uint64(st.Dev),
		ino:   uint64(st.Ino),
		size:  fi.Size(),
		mtime: fi.ModTime().UnixNano(),
		nlink: uint64(st.Nlink),
		uid:   st.Uid,
		gid:   st.Gid,
		perm:  fi.Mode().Perm(),
	}, nil
}

// sameContent tells if b is still the same inode with the same size and mtime as a.
func (a fileInfo) sameContent(b fileInfo) bool {
	return a.dev == b.dev && a.ino == b.ino && a.size == b.size && a.mtime == b.mtime
}
