// Package disk measures real disk usage (allocated blocks, hardlink aware)
// and filesystem free space.
package disk

import "io/fs"

// FileUsage describes the space a file occupies on disk.
type FileUsage struct {
	Bytes int64  // allocated bytes (apparent size where allocation is unknown)
	Dev   uint64 // device, with Ino identifying the file across hardlinks
	Ino   uint64
	Links uint64 // number of hardlinks; 1 when unknown
}

// Usage returns the on-disk usage of the file described by info.
func Usage(info fs.FileInfo) FileUsage { return usage(info) }

// Space describes a filesystem.
type Space struct {
	Free  uint64 // bytes available to the current user
	Total uint64
	Used  uint64
}

// SpaceOf returns free and total space of the filesystem holding path.
func SpaceOf(path string) (Space, error) { return spaceOf(path) }

// FilesystemID identifies the filesystem holding path, so callers can avoid
// reporting the same filesystem twice.
func FilesystemID(path string) string { return filesystemID(path) }
