//go:build !unix

package dockervm

import "os"

func allocated(fi os.FileInfo) int64 { return fi.Size() }
