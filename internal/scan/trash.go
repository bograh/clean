package scan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// trashBin is a trash folder whose contents can be emptied.
type trashBin struct {
	label string
	dir   string   // the folder shown and measured
	parts []string // subfolders whose entries are deleted; empty means dir itself
	files string   // the subfolder holding the deleted files, for counting
	keep  []string // entry names to keep (e.g. desktop.ini)
}

// scanTrash finds the user's trash: the freedesktop.org Trash on Linux,
// ~/.Trash on macOS and the Recycle Bin of each drive on Windows. Emptying
// deletes the files in it but keeps the trash folder itself.
func scanTrash(ctx context.Context, _ Options) ([]Item, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil, skipped("no home directory")
	}
	var bins []trashBin
	switch runtime.GOOS {
	case "darwin":
		dir := filepath.Join(home, ".Trash")
		if _, err := os.ReadDir(dir); errors.Is(err, fs.ErrPermission) {
			return nil, skipped("no access to ~/.Trash (give your terminal Full Disk Access)")
		}
		bins = append(bins, trashBin{label: "Trash", dir: dir})
	case "windows":
		bins = recycleBins()
	default:
		bins = append(bins, xdgTrash(home))
	}

	var items []Item
	for _, b := range bins {
		if !isRealDir(b.dir) {
			continue
		}
		size := dirSize(ctx, b.dir)
		n := countEntries(b)
		if size == 0 || n == 0 {
			continue
		}
		it := Item{
			Category: CatTrash,
			Label:    b.label,
			Detail:   fmt.Sprintf("%s (%d %s)", b.dir, n, plural(n, "item", "items")),
			Size:     size,
			Warning:  fmt.Sprintf("%s: %d deleted %s can't be restored afterwards", b.label, n, plural(n, "item", "items")),
			remove:   b.empty,
		}
		if info, err := os.Stat(b.dir); err == nil {
			it.ModTime = info.ModTime()
		}
		items = append(items, it)
	}
	return items, ctx.Err()
}

// xdgTrash is the home trash of the freedesktop.org Trash specification,
// used by GNOME, KDE and most Linux file managers.
func xdgTrash(home string) trashBin {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" || !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "Trash")
	return trashBin{
		label: "Trash",
		dir:   dir,
		parts: []string{"files", "info", "expunged"},
		files: "files",
	}
}

// recycleBins lists the current user's Recycle Bin folder on every drive.
func recycleBins() []trashBin {
	u, err := user.Current()
	if err != nil || !strings.HasPrefix(u.Uid, "S-") {
		return nil
	}
	var bins []trashBin
	for d := 'A'; d <= 'Z'; d++ {
		dir := fmt.Sprintf(`%c:\$Recycle.Bin\%s`, d, u.Uid)
		if isRealDir(dir) {
			bins = append(bins, trashBin{
				label: fmt.Sprintf("Recycle Bin (%c:)", d),
				dir:   dir,
				keep:  []string{"desktop.ini"},
			})
		}
	}
	return bins
}

// countEntries counts the deleted items in the bin.
func countEntries(b trashBin) int {
	dir := b.dir
	if b.files != "" {
		dir = filepath.Join(b.dir, b.files)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if b.kept(e.Name()) {
			continue
		}
		// The Recycle Bin stores each item as a $I (info) and $R (data) pair.
		if runtime.GOOS == "windows" && strings.HasPrefix(e.Name(), "$I") {
			continue
		}
		n++
	}
	return n
}

func (b trashBin) kept(name string) bool {
	for _, k := range b.keep {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// empty deletes everything in the bin, leaving its folders in place.
func (b trashBin) empty(context.Context) error {
	parts := b.parts
	if len(parts) == 0 {
		parts = []string{""}
	}
	var errs []error
	for _, part := range parts {
		dir := filepath.Join(b.dir, part)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		for _, e := range entries {
			if b.kept(e.Name()) {
				continue
			}
			if err := forceRemove(filepath.Join(dir, e.Name())); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(b.parts) > 0 {
		// The spec's size cache would be stale now.
		_ = os.Remove(filepath.Join(b.dir, "directorysizes"))
	}
	return errors.Join(errs...)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
