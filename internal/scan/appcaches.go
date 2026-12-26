package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// chromiumCacheDirs are the folders Chromium (and so every Electron app)
// keeps in a profile purely as caches. Chromium recreates them on start;
// cookies, local storage, IndexedDB and settings are never touched.
var chromiumCacheDirs = []string{
	"Cache",
	"Code Cache",
	"GPUCache",
	"DawnCache",
	"DawnGraphiteCache",
	"DawnWebGPUCache",
	"GraphiteDawnCache",
	"GrShaderCache",
	"ShaderCache",
	filepath.Join("Service Worker", "CacheStorage"),
	filepath.Join("Service Worker", "ScriptCache"),
	// VS Code and its forks: compiled code of earlier versions and
	// downloaded extension packages.
	"CachedData",
	"CachedExtensionVSIXs",
}

// appNames gives friendlier names to well-known app folders.
var appNames = map[string]string{
	"Code":                   "VS Code",
	"Code - Insiders":        "VS Code Insiders",
	"Code - OSS":             "Code - OSS",
	"VSCodium":               "VSCodium",
	"google-chrome":          "Google Chrome",
	"google-chrome-beta":     "Google Chrome Beta",
	"google-chrome-unstable": "Google Chrome Dev",
	"chromium":               "Chromium",
	"microsoft-edge":         "Microsoft Edge",
	"discord":                "Discord",
}

// scanAppCaches finds the caches that Electron apps (Slack, Discord, VS Code,
// Teams...) and Chromium browsers keep next to their settings, outside the
// user cache folder: ~/.config on Linux, ~/Library/Application Support on
// macOS and %AppData% / %LocalAppData% on Windows.
func scanAppCaches(ctx context.Context, _ Options) ([]Item, error) {
	var bases []string
	if dir, err := os.UserConfigDir(); err == nil {
		bases = append(bases, dir)
	}
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			bases = append(bases, dir)
		}
	}
	if len(bases) == 0 {
		return nil, skipped("no config directory")
	}
	userCache, _ := os.UserCacheDir()

	var (
		mu    sync.Mutex
		items []Item
		wg    sync.WaitGroup
	)
	for _, base := range bases {
		for _, root := range chromiumRoots(base) {
			if runtime.GOOS != "windows" && userCache != "" && (root == userCache || within(root, userCache)) {
				continue // already offered as an app cache folder
			}
			wg.Go(func() {
				paths := chromiumCaches(root)
				if len(paths) == 0 {
					return
				}
				size, mod := measure(ctx, paths)
				if size < minOtherCache {
					return
				}
				it := Item{
					Category: CatAppCache,
					Label:    appLabel(base, root),
					Detail:   root,
					Size:     size,
					ModTime:  mod,
					remove:   removeAll(paths),
				}
				mu.Lock()
				items = append(items, it)
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	return items, ctx.Err()
}

// chromiumRoots lists the app folders under base that hold a Chromium
// profile: base/<app> (Electron apps), base/<vendor>/<app> (browsers on
// macOS and Windows), and on Windows base/<vendor>/<app>/User Data.
func chromiumRoots(base string) []string {
	var roots []string
	for _, app := range subdirs(base) {
		dir := filepath.Join(base, app)
		if isChromiumRoot(dir) {
			roots = append(roots, dir)
			continue
		}
		for _, sub := range subdirs(dir) {
			inner := filepath.Join(dir, sub)
			switch {
			case isChromiumRoot(inner):
				roots = append(roots, inner)
			case runtime.GOOS == "windows" && isChromiumRoot(filepath.Join(inner, "User Data")):
				roots = append(roots, filepath.Join(inner, "User Data"))
			}
		}
	}
	return roots
}

// isChromiumRoot reports whether dir is a Chromium user-data folder: it
// holds a profile itself (Electron apps) or the browser-wide Local State.
func isChromiumRoot(dir string) bool {
	return isChromiumProfile(dir) || isFile(filepath.Join(dir, "Local State"))
}

// isChromiumProfile reports whether dir looks like a Chromium profile.
func isChromiumProfile(dir string) bool {
	return isJSONFile(filepath.Join(dir, "Preferences")) ||
		isRealDir(filepath.Join(dir, "GPUCache")) ||
		isRealDir(filepath.Join(dir, "Code Cache"))
}

// chromiumCaches returns the cache folders of the user-data folder root:
// those of root itself, of each browser profile in it (Default,
// Profile 1...) and of each Electron session partition.
func chromiumCaches(root string) []string {
	profiles := []string{root}
	for _, name := range subdirs(root) {
		if p := filepath.Join(root, name); isChromiumProfile(p) {
			profiles = append(profiles, p)
		}
	}
	for _, name := range subdirs(filepath.Join(root, "Partitions")) {
		profiles = append(profiles, filepath.Join(root, "Partitions", name))
	}
	var paths []string
	for _, p := range profiles {
		for _, c := range chromiumCacheDirs {
			if dir := filepath.Join(p, c); isRealDir(dir) {
				paths = append(paths, dir)
			}
		}
	}
	return paths
}

func appLabel(base, root string) string {
	rel, err := filepath.Rel(base, root)
	if err != nil {
		return root
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if parts[len(parts)-1] == "User Data" {
		parts = parts[:len(parts)-1]
	}
	if name, ok := appNames[parts[0]]; ok && len(parts) == 1 {
		return name
	}
	return strings.Join(parts, " ")
}

// measure returns the space deleting paths would free and their newest
// modification time.
func measure(ctx context.Context, paths []string) (int64, time.Time) {
	var (
		total int64
		mod   time.Time
	)
	for _, p := range paths {
		total += dirSize(ctx, p)
		if info, err := os.Stat(p); err == nil && info.ModTime().After(mod) {
			mod = info.ModTime()
		}
	}
	return total, mod
}

// removeAll returns a remover that deletes every path.
func removeAll(paths []string) func(context.Context) error {
	paths = append([]string(nil), paths...)
	sort.Strings(paths)
	return func(context.Context) error {
		for _, p := range paths {
			if err := forceRemove(p); err != nil {
				return err
			}
		}
		return nil
	}
}

// isRealDir reports whether path is a directory and not a symlink to one.
func isRealDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// isJSONFile reports whether path is a file that starts like a JSON object,
// as Chromium's Preferences does.
func isJSONFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 64)
	n, _ := f.Read(buf)
	return strings.HasPrefix(strings.TrimSpace(string(buf[:n])), "{")
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
