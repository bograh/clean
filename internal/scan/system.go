package scan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bograh/clean/internal/disk"
)

// Root-owned junk on Linux: archived journal logs, package manager download
// caches and disabled snap revisions. These are deleted by running the
// system's own tool as root (through sudo when clean isn't root), so the
// tool keeps its bookkeeping straight.

// sudoCmd is the command an item runs as root.
type sudoCmd []string

func (c sudoCmd) String() string {
	if os.Geteuid() == 0 {
		return strings.Join(c, " ")
	}
	return "sudo " + strings.Join(c, " ")
}

// asRoot runs cmd as root: directly when clean already runs as root,
// otherwise through sudo, which must already have credentials (the UI asks
// for the password first; see SudoPrompt).
func asRoot(ctx context.Context, timeout time.Duration, cmd sudoCmd) error {
	name, args := cmd[0], cmd[1:]
	if os.Geteuid() != 0 {
		name, args = "sudo", append([]string{"-n", "--"}, cmd...)
	}
	_, err := run(ctx, timeout, name, args...)
	return err
}

// rootItem builds an item that is deleted by running cmd as root.
func rootItem(label, detail string, size int64, cmd sudoCmd, timeout time.Duration) Item {
	return Item{
		Category: CatSystem,
		Label:    label,
		Detail:   detail,
		Size:     size,
		Sudo:     cmd.String(),
		remove:   func(ctx context.Context) error { return asRoot(ctx, timeout, cmd) },
	}
}

// NeedsSudo reports whether removing the item runs sudo, which needs the
// user's password unless sudo has cached credentials.
func (i Item) NeedsSudo() bool { return i.Sudo != "" && os.Geteuid() != 0 }

// SudoReady reports whether sudo can run without asking for a password.
func SudoReady() bool {
	return exec.Command("sudo", "-n", "true").Run() == nil
}

// SudoPrompt returns a command that asks for the user's password and
// caches sudo credentials; run it in the foreground terminal.
func SudoPrompt() *exec.Cmd {
	return exec.Command("sudo", "-v", "-p", "[clean] password for %u, to clean system files: ")
}

func scanSystem(ctx context.Context, _ Options) ([]Item, error) {
	if runtime.GOOS != "linux" {
		return nil, skipped("Linux only")
	}
	if os.Geteuid() != 0 && !have("sudo") {
		return nil, skipped("sudo not installed")
	}
	finders := []func(context.Context) []Item{journalItems, packageCacheItems, snapItems}
	var (
		mu    sync.Mutex
		items []Item
		wg    sync.WaitGroup
	)
	for _, find := range finders {
		wg.Go(func() {
			found := find(ctx)
			mu.Lock()
			items = append(items, found...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return items, ctx.Err()
}

// --- systemd journal ---------------------------------------------------------

// journalDirs are where journald keeps logs: persistent, then volatile.
var journalDirs = []string{"/var/log/journal", "/run/log/journal"}

// journalItems offers the archived journal files. journald rotates the
// active file into an archived one (system@….journal) when it grows or on
// reboot; the active files, with the most recent logs, are kept.
func journalItems(ctx context.Context) []Item {
	if !have("journalctl") {
		return nil
	}
	var (
		size  int64
		files int
		mod   time.Time
	)
	for _, root := range journalDirs {
		for _, machine := range subdirs(root) {
			dir := filepath.Join(root, machine)
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !isArchivedJournal(e.Name()) {
					continue
				}
				info, err := e.Info()
				if err != nil {
					continue
				}
				size += disk.Usage(info).Bytes
				files++
				if info.ModTime().After(mod) {
					mod = info.ModTime()
				}
			}
		}
	}
	if size == 0 || ctx.Err() != nil {
		return nil
	}
	it := rootItem("Archived system logs (journald)",
		"/var/log/journal ("+strconv.Itoa(files)+" archived files; recent logs are kept)",
		size, sudoCmd{"journalctl", "--vacuum-time=1s"}, 2*time.Minute)
	it.ModTime = mod
	return []Item{it}
}

// isArchivedJournal matches journald's archived files: system@<ids>.journal,
// user-1000@<ids>.journal and the .journal~ files of unclean shutdowns.
func isArchivedJournal(name string) bool {
	return strings.Contains(name, "@") &&
		(strings.HasSuffix(name, ".journal") || strings.HasSuffix(name, ".journal~"))
}

// --- package manager caches ----------------------------------------------------

type pkgCache struct {
	tool  string   // must be installed
	label string   // shown in the list
	shown string   // shown as the item's location
	paths []string // measured
	cmd   sudoCmd  // empties the cache
}

var pkgCaches = []pkgCache{
	{"apt-get", "APT package cache", "/var/cache/apt", []string{"/var/cache/apt/archives", "/var/cache/apt/pkgcache.bin", "/var/cache/apt/srcpkgcache.bin"},
		sudoCmd{"apt-get", "clean"}},
	{"dnf", "DNF package cache", "/var/cache/dnf", []string{"/var/cache/dnf", "/var/cache/libdnf5"},
		sudoCmd{"dnf", "clean", "all"}},
	{"zypper", "Zypper package cache", "/var/cache/zypp/packages", []string{"/var/cache/zypp/packages"},
		sudoCmd{"zypper", "--non-interactive", "clean", "--all"}},
	// pacman -Scc can't be confirmed non-interactively, so the cached
	// packages are deleted directly.
	{"pacman", "Pacman package cache", "/var/cache/pacman/pkg", []string{"/var/cache/pacman/pkg"},
		sudoCmd{"find", "/var/cache/pacman/pkg", "-mindepth", "1", "-delete"}},
}

// packageCacheItems offers the downloaded packages that apt, dnf, zypper and
// pacman keep after installing them. They are downloaded again if needed.
func packageCacheItems(ctx context.Context) []Item {
	var items []Item
	for _, c := range pkgCaches {
		if !have(c.tool) {
			continue
		}
		var size int64
		var mod time.Time
		for _, p := range c.paths {
			info, err := os.Stat(p)
			if err != nil {
				continue
			}
			if info.IsDir() {
				size += dirSize(ctx, p)
			} else {
				size += disk.Usage(info).Bytes
			}
			if info.ModTime().After(mod) {
				mod = info.ModTime()
			}
		}
		if size < minOtherCache {
			continue
		}
		it := rootItem(c.label, c.shown, size, c.cmd, 5*time.Minute)
		it.ModTime = mod
		items = append(items, it)
	}
	return items
}

// --- snap ------------------------------------------------------------------

// snapItems offers disabled snap revisions: snapd keeps the previous
// revision of every snap after a refresh so it can roll back.
func snapItems(ctx context.Context) []Item {
	if !have("snap") {
		return nil
	}
	out, err := run(ctx, 30*time.Second, "snap", "list", "--all")
	if err != nil {
		return nil
	}
	var items []Item
	for _, rev := range disabledSnaps(out) {
		file := filepath.Join("/var/lib/snapd/snaps", rev.name+"_"+rev.rev+".snap")
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		it := rootItem("snap "+rev.name+" "+rev.version+" (rev "+rev.rev+")", file, disk.Usage(info).Bytes,
			sudoCmd{"snap", "remove", rev.name, "--revision=" + rev.rev}, 5*time.Minute)
		it.ModTime = info.ModTime()
		items = append(items, it)
	}
	return items
}

type snapRev struct{ name, version, rev string }

// disabledSnaps parses `snap list --all` for revisions whose Notes column
// says disabled.
func disabledSnaps(out string) []snapRev {
	var revs []snapRev
	for i, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 4 {
			continue
		}
		for _, note := range strings.Split(f[len(f)-1], ",") {
			if note == "disabled" {
				revs = append(revs, snapRev{name: f[0], version: f[1], rev: f[2]})
			}
		}
	}
	return revs
}
