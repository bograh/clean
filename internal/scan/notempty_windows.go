//go:build windows

package scan

import (
	"errors"
	"syscall"
)

// errorDirNotEmpty is ERROR_DIR_NOT_EMPTY from winerror.h.
const errorDirNotEmpty = syscall.Errno(145)

func isNotEmpty(err error) bool {
	return errors.Is(err, errorDirNotEmpty)
}
