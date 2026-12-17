package scan

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// projectMatch decides whether a directory is a reclaimable project artifact.
// It is only called for directories, with the directory's parent path.
type projectMatch struct {
	names    []string
	marker   string // file that must exist in the parent dir, "" for none
	category Category
}

var projectMatches = []projectMatch{
	{names: []string{"node_modules"}, category: CatNodeModules},
	{names: []string{"target"}, marker: "Cargo.toml", category: CatRustTarget},
	{names: []string{".next", ".nuxt", ".svelte-kit", ".turbo", ".parcel-cache", ".angular"}, marker: "package.json", category: CatJSBuild},
	{names: []string{"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox"}, category: CatPython},
}

// Directory names never descended into: they are big, not projects, or are
// virtualenvs full of __pycache__ folders that belong to installed packages.
var skipNames = map[string]bool{
	"venv": true, "site-packages": true, "vendor": true,
	"$RECYCLE.BIN": true, "System Volume Information": true,
}

func skipPaths() map[string]bool {
	skip := map[string]bool{}
	add := func(p string) {
		if p != "" {
			skip[filepath.Clean(p)] = true
		}
	}
	home, _ := os.UserHomeDir()
	// Global caches are reported by the caches scanner.
	for _, p := range strings.Split(goEnv("GOPATH"), string(os.PathListSeparator)) {
		if p != "" {
			add(filepath.Join(p, "pkg"))
		}
	}
	add(goEnv("GOMODCACHE"))
	add(goEnv("GOCACHE"))
	if cache, err := os.UserCacheDir(); err == nil {
		add(cache)
	}
	switch runtime.GOOS {
	case "darwin":
		for _, d := range []string{"Library", "Pictures", "Music", "Movies", "Applications"} {
			add(filepath.Join(home, d))
		}
	case "windows":
		for _, d := range []string{"AppData", "Pictures", "Music", "Videos"} {
			add(filepath.Join(home, d))
		}
	case "linux":
		// Pseudo filesystems, and WSL's mounted Windows drives (slow over 9p).
		for _, d := range []string{"/proc", "/sys", "/dev", "/run", "/mnt", "/snap"} {
			add(d)
		}
	}
	return skip
}

type found struct {
	path     string
	category Category
}

func scanProjects(ctx context.Context, opts Options) ([]Item, error) {
	skip := skipPaths()
	var hits []found
	var candidates []string // possible build output, confirmed with git below

	for _, root := range opts.Roots {
		root = filepath.Clean(root)
		rootDepth := strings.Count(root, string(filepath.Separator))
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if d != nil && d.IsDir() && p != root {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				return nil
			}
			if opts.Progress != nil {
				opts.Progress.DirsVisited.Add(1)
			}
			if p == root {
				return nil
			}
			// An explicitly requested root is never skipped, but everything
			// in the skip list below it is.
			if skip[p] {
				return filepath.SkipDir
			}
			if opts.MaxDepth > 0 && strings.Count(p, string(filepath.Separator))-rootDepth > opts.MaxDepth {
				return filepath.SkipDir
			}

			name := d.Name()
			for _, m := range projectMatches {
				for _, n := range m.names {
					if name != n {
						continue
					}
					if m.marker != "" && !exists(filepath.Join(filepath.Dir(p), m.marker)) {
						continue
					}
					hits = append(hits, found{path: p, category: m.category})
					if opts.Progress != nil {
						opts.Progress.Found.Add(1)
					}
					return filepath.SkipDir
				}
			}
			if isBuildOutputName(name) {
				candidates = append(candidates, p)
				if !descendIntoCandidate(name) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") || skipNames[name] {
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	// Ignored build folders swallow anything the walk found inside them
	// (a node_modules under an ignored "build", say), so it is counted once.
	ignored := confirmIgnored(ctx, candidates)
	if opts.Progress != nil {
		opts.Progress.Found.Add(int64(len(ignored)))
	}
	all := make([]found, 0, len(hits)+len(ignored))
	for _, p := range ignored {
		all = append(all, found{path: p, category: CatBuildOutput})
	}
	for _, h := range hits {
		inside := false
		for _, p := range ignored {
			if within(h.path, p) {
				inside = true
				break
			}
		}
		if !inside {
			all = append(all, h)
		}
	}

	items := sizeProjects(ctx, all, opts.Progress)
	// Drop empty folders (e.g. workspace node_modules holding only symlinks).
	nonEmpty := items[:0]
	for _, it := range items {
		if it.Size > 0 {
			nonEmpty = append(nonEmpty, it)
		}
	}
	return collapsePython(nonEmpty), nil
}

// sizeProjects measures each hit concurrently.
func sizeProjects(ctx context.Context, hits []found, progress *Progress) []Item {
	items := make([]Item, len(hits))
	sem := make(chan struct{}, max(4, runtime.NumCPU()*2))
	var wg sync.WaitGroup
	for i, h := range hits {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			it := Item{
				Category: h.category,
				Label:    h.path,
				Size:     dirSize(ctx, h.path),
				remove:   func(context.Context) error { return forceRemove(h.path) },
			}
			if info, err := os.Stat(h.path); err == nil {
				it.ModTime = info.ModTime()
			}
			items[i] = it
			if progress != nil {
				progress.Measured.Add(1)
			}
		}()
	}
	wg.Wait()
	return items
}

// collapsePython merges the many tiny __pycache__ folders of a project into
// one item per top-level directory that contains them, so the list stays
// readable. Other categories pass through untouched.
func collapsePython(items []Item) []Item {
	var out []Item
	groups := map[string][]Item{}
	for _, it := range items {
		if it.Category != CatPython || filepath.Base(it.Label) != "__pycache__" {
			out = append(out, it)
			continue
		}
		key := pythonProjectRoot(it.Label)
		groups[key] = append(groups[key], it)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		if len(g) == 1 {
			out = append(out, g[0])
			continue
		}
		merged := Item{
			Category: CatPython,
			Label:    filepath.Join(k, "**", "__pycache__"),
			Detail:   itoa(len(g)) + " folders",
		}
		paths := make([]string, len(g))
		for i, it := range g {
			merged.Size += it.Size
			if it.ModTime.After(merged.ModTime) {
				merged.ModTime = it.ModTime
			}
			paths[i] = it.Label
		}
		merged.remove = func(context.Context) error {
			for _, p := range paths {
				if err := forceRemove(p); err != nil {
					return err
				}
			}
			return nil
		}
		out = append(out, merged)
	}
	return out
}

// pythonProjectRoot walks up from a __pycache__ dir to the nearest folder with
// a Python project marker, falling back to the parent of the __pycache__.
func pythonProjectRoot(p string) string {
	dir := filepath.Dir(filepath.Dir(p))
	d := dir
	for range 5 {
		for _, m := range []string{"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", ".git"} {
			if exists(filepath.Join(d, m)) {
				return d
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return dir
}

func itoa(n int) string { return strconv.Itoa(n) }
