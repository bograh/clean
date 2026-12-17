package scan

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bograh/clean/internal/disk"
)

// sizeSem bounds the goroutines used to measure directories across all
// concurrent dirSize calls. Measuring is dominated by stat syscalls, so it
// benefits from more parallelism than there are CPUs.
var sizeSem = make(chan struct{}, max(8, runtime.NumCPU()*4))

// dirSize returns the disk space that deleting path would free: allocated
// blocks rather than apparent sizes, so sparse and small files are counted
// as the filesystem stores them. A hardlinked file only counts if all of its
// links are inside path; otherwise deleting path frees nothing (pnpm's
// node_modules link into a shared store, for example). Subdirectories are
// walked in parallel and symlinks are not followed.
func dirSize(ctx context.Context, path string) int64 {
	type inode struct{ dev, ino uint64 }
	type linked struct {
		bytes       int64
		seen, links uint64
	}
	var (
		total  atomic.Int64
		wg     sync.WaitGroup
		mu     sync.Mutex
		shared = map[inode]*linked{}
		walk   func(dir string)
	)
	walk = func(dir string) {
		defer wg.Done()
		if ctx.Err() != nil {
			return
		}
		f, err := os.Open(dir)
		if err != nil {
			return
		}
		entries, _ := f.ReadDir(-1)
		f.Close()
		for _, e := range entries {
			switch {
			case e.IsDir():
				sub := filepath.Join(dir, e.Name())
				wg.Add(1)
				select {
				case sizeSem <- struct{}{}:
					go func() {
						defer func() { <-sizeSem }()
						walk(sub)
					}()
				default: // pool is busy: walk inline rather than block
					walk(sub)
				}
			case e.Type().IsRegular():
				info, err := e.Info()
				if err != nil {
					continue
				}
				u := disk.Usage(info)
				if u.Links <= 1 {
					total.Add(u.Bytes)
					continue
				}
				mu.Lock()
				l := shared[inode{u.Dev, u.Ino}]
				if l == nil {
					l = &linked{bytes: u.Bytes, links: u.Links}
					shared[inode{u.Dev, u.Ino}] = l
				}
				l.seen++
				mu.Unlock()
			}
		}
	}
	wg.Add(1)
	walk(path)
	wg.Wait()
	for _, l := range shared {
		if l.seen >= l.links {
			total.Add(l.bytes)
		}
	}
	return total.Load()
}

// ConcurrentWriteError reports that a folder kept gaining new files while it
// was being deleted, typically because a build or tool was using it.
type ConcurrentWriteError struct {
	Path string
	Err  error
}

func (e *ConcurrentWriteError) Error() string {
	return "files were added while deleting (is a build running?); rescan to finish"
}

func (e *ConcurrentWriteError) Unwrap() error { return e.Err }

// removeAttempts and removeBackoff control how forceRemove retries.
var (
	removeAttempts = 4
	removeBackoff  = 250 * time.Millisecond
)

// forceRemove deletes path recursively, retrying on failure:
//   - Some tools (the Go module cache, for example) write read-only files and
//     directories, so before each retry everything is made writable.
//   - A running program may add files while the folder is being deleted,
//     making the final rmdir fail with "directory not empty"; waiting a
//     little and retrying usually outlasts it.
func forceRemove(path string) error {
	var err error
	for attempt := range removeAttempts {
		if attempt > 0 {
			makeWritable(path)
			if attempt > 1 {
				time.Sleep(time.Duration(attempt-1) * removeBackoff)
			}
		}
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
	}
	if isNotEmpty(err) {
		return &ConcurrentWriteError{Path: path, Err: err}
	}
	return err
}

// makeWritable adds owner write permission to everything under path.
func makeWritable(path string) {
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil {
			mode := info.Mode().Perm() | 0o600
			if d.IsDir() {
				mode |= 0o700
			}
			_ = os.Chmod(p, mode)
		}
		return nil
	})
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// run executes a command and returns its trimmed stdout.
func run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", &cmdError{name: name, stderr: strings.TrimSpace(string(ee.Stderr))}
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

type cmdError struct{ name, stderr string }

func (e *cmdError) Error() string { return e.name + ": " + e.stderr }

func have(tool string) bool {
	_, err := exec.LookPath(tool)
	return err == nil
}

// parseHumanSize parses sizes as printed by Docker ("4.1kB", "1.2GB",
// "439MB (100%)"). Docker uses decimal units. Returns -1 when unparseable.
func parseHumanSize(s string) int64 {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	if s == "" || s == "N/A" {
		return -1
	}
	i := 0
	for i < len(s) && (s[i] == '.' || (s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return -1
	}
	mult := map[string]float64{
		"": 1, "b": 1,
		"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}[strings.ToLower(s[i:])]
	if mult == 0 {
		return -1
	}
	return int64(n * mult)
}

// HumanSize formats bytes using decimal units, matching Docker and macOS.
func HumanSize(n int64) string {
	if n < 0 {
		return "?"
	}
	const unit = 1000
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return strconv.FormatFloat(float64(n)/float64(div), 'f', 1, 64) + " " + string("kMGTP"[exp]) + "B"
}

// HumanAge formats the time since t compactly: "3d", "5mo", "2y".
func HumanAge(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return "now"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	case d < 30*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	case d < 365*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24/30)) + "mo"
	default:
		return strconv.Itoa(int(d.Hours()/24/365)) + "y"
	}
}
