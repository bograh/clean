//go:build unix

package dockervm

import (
	"os"
	"syscall"
)

// allocated is the space the file takes on disk; Docker.raw is sparse, so
// its apparent size is far larger.
func allocated(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}
