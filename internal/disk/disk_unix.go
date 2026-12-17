//go:build !windows

package disk

import (
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

func usage(info fs.FileInfo) FileUsage {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return FileUsage{Bytes: info.Size(), Links: 1}
	}
	return FileUsage{
		Bytes: int64(st.Blocks) * 512, // st_blocks is always in 512-byte units
		Dev:   uint64(st.Dev),
		Ino:   uint64(st.Ino),
		Links: uint64(st.Nlink),
	}
}

func spaceOf(path string) (Space, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Space{}, err
	}
	bsize := uint64(st.Bsize)
	total := uint64(st.Blocks) * bsize
	return Space{
		Free:  uint64(st.Bavail) * bsize,
		Total: total,
		Used:  total - uint64(st.Bfree)*bsize,
	}, nil
}

func filesystemID(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return path
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return strconv.FormatUint(uint64(st.Dev), 10)
	}
	return path
}
