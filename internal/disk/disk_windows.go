//go:build windows

package disk

import (
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Windows doesn't expose allocation or hardlink counts through os.FileInfo,
// so files count at their apparent size.
func usage(info fs.FileInfo) FileUsage {
	return FileUsage{Bytes: info.Size(), Links: 1}
}

var getDiskFreeSpaceEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func spaceOf(path string) (Space, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return Space{}, err
	}
	var avail, total, free uint64
	r, _, callErr := getDiskFreeSpaceEx.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	if r == 0 {
		return Space{}, callErr
	}
	return Space{Free: avail, Total: total, Used: total - free}, nil
}

func filesystemID(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return strings.ToUpper(filepath.VolumeName(path))
}
