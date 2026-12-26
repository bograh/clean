package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var goEnvValues = sync.OnceValue(func() map[string]string {
	keys := []string{"GOPATH", "GOMODCACHE", "GOCACHE", "GOROOT"}
	vals := map[string]string{}
	if have("go") {
		if out, err := run(context.Background(), 15*time.Second, "go", append([]string{"env"}, keys...)...); err == nil {
			for i, line := range strings.Split(out, "\n") {
				if i < len(keys) {
					vals[keys[i]] = strings.TrimSpace(line)
				}
			}
		}
	}
	// Fall back to the environment and Go's documented defaults, so caches
	// are still found when the go tool is missing or slow to answer.
	for _, k := range keys {
		if vals[k] == "" {
			vals[k] = os.Getenv(k)
		}
	}
	if vals["GOPATH"] == "" {
		if home, err := os.UserHomeDir(); err == nil {
			vals["GOPATH"] = filepath.Join(home, "go")
		}
	}
	if vals["GOMODCACHE"] == "" && vals["GOPATH"] != "" {
		first := strings.Split(vals["GOPATH"], string(os.PathListSeparator))[0]
		vals["GOMODCACHE"] = filepath.Join(first, "pkg", "mod")
	}
	if vals["GOCACHE"] == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			vals["GOCACHE"] = filepath.Join(dir, "go-build")
		}
	}
	return vals
})

// goEnv returns a value from `go env`, or "" if Go is unavailable.
func goEnv(key string) string { return goEnvValues()[key] }

// cacheSpec describes a global cache directory.
type cacheSpec struct {
	category Category
	label    string
	paths    func(ctx context.Context) []string // candidate locations; existing ones are used
}

func scanCaches(ctx context.Context, _ Options) ([]Item, error) {
	home, _ := os.UserHomeDir()
	userCache, _ := os.UserCacheDir() // ~/.cache, ~/Library/Caches, %LocalAppData%
	localAppData := os.Getenv("LOCALAPPDATA")

	// fromCmd asks a tool where its cache lives, falling back to defaults.
	fromCmd := func(tool string, args []string, suffix string, defaults ...string) func(context.Context) []string {
		return func(ctx context.Context) []string {
			if have(tool) {
				if out, err := run(ctx, 5*time.Second, tool, args...); err == nil && out != "" && !strings.Contains(out, "\n") {
					return []string{filepath.Join(out, suffix)}
				}
			}
			return defaults
		}
	}
	fixed := func(paths ...string) func(context.Context) []string {
		return func(context.Context) []string { return paths }
	}
	envOr := func(env, def string) string {
		if v := os.Getenv(env); v != "" {
			return v
		}
		return def
	}

	cargoHome := envOr("CARGO_HOME", filepath.Join(home, ".cargo"))
	gradleHome := envOr("GRADLE_USER_HOME", filepath.Join(home, ".gradle"))

	npmDefault := filepath.Join(home, ".npm", "_cacache")
	yarnDefault := filepath.Join(userCache, "yarn")
	pnpmDefault := filepath.Join(home, ".local", "share", "pnpm", "store")
	pipDefault := filepath.Join(userCache, "pip")
	pubDefault := filepath.Join(home, ".pub-cache")
	brewDefault := filepath.Join(userCache, "Homebrew")
	composerDefault := filepath.Join(userCache, "composer")
	denoDefault := filepath.Join(userCache, "deno")
	switch runtime.GOOS {
	case "windows":
		pubDefault = filepath.Join(localAppData, "Pub", "Cache")
		composerDefault = filepath.Join(localAppData, "Composer")
		denoDefault = filepath.Join(localAppData, "deno")
		npmDefault = filepath.Join(localAppData, "npm-cache", "_cacache")
		yarnDefault = filepath.Join(localAppData, "Yarn", "Cache")
		pnpmDefault = filepath.Join(localAppData, "pnpm", "store")
		pipDefault = filepath.Join(localAppData, "pip", "Cache")
	case "darwin":
		yarnDefault = filepath.Join(userCache, "Yarn")
		pnpmDefault = filepath.Join(home, "Library", "pnpm", "store")
	}

	specs := []cacheSpec{
		{CatGoCache, "Go build & test cache", fixed(goEnv("GOCACHE"))},
		{CatGoCache, "Go module cache", fixed(goEnv("GOMODCACHE"))},
		{CatPkgCache, "npm cache", fromCmd("npm", []string{"config", "get", "cache"}, "_cacache", npmDefault)},
		{CatPkgCache, "Yarn cache", fromCmd("yarn", []string{"cache", "dir"}, "", yarnDefault)},
		{CatPkgCache, "pnpm store", fromCmd("pnpm", []string{"store", "path"}, "", pnpmDefault)},
		{CatPkgCache, "Bun cache", fixed(filepath.Join(home, ".bun", "install", "cache"))},
		{CatPkgCache, "pip cache", fromCmd(pipTool(), []string{"cache", "dir"}, "", pipDefault)},
		{CatPkgCache, "uv cache", fromCmd("uv", []string{"cache", "dir"}, "", filepath.Join(userCache, "uv"))},
		{CatPkgCache, "Cargo registry cache", fixed(filepath.Join(cargoHome, "registry", "cache"), filepath.Join(cargoHome, "registry", "src"))},
		{CatPkgCache, "Cargo git checkouts", fixed(filepath.Join(cargoHome, "git", "checkouts"))},
		{CatPkgCache, "Gradle caches", fixed(filepath.Join(gradleHome, "caches"))},
		{CatPkgCache, "Maven repository", fixed(filepath.Join(home, ".m2", "repository"))},
		{CatPkgCache, "NuGet packages", fixed(envOr("NUGET_PACKAGES", filepath.Join(home, ".nuget", "packages")))},
		{CatPkgCache, "Dart/Flutter pub cache", fixed(envOr("PUB_CACHE", pubDefault))},
		{CatPkgCache, "Conda package cache", condaPkgs(home)},
		{CatPkgCache, "Homebrew cache", fromCmd("brew", []string{"--cache"}, "", brewDefault)},
		{CatPkgCache, "Cabal packages", fixed(filepath.Join(home, ".cabal", "packages"))},
		{CatPkgCache, "Composer cache", fixed(composerDefault)},
		{CatPkgCache, "Deno cache", fixed(denoDefault)},
		{CatPkgCache, "SDKMAN downloads", fixed(filepath.Join(sdkmanDir(home), "archives"), filepath.Join(sdkmanDir(home), "tmp"))},
		{CatPkgCache, "asdf downloads", fixed(filepath.Join(asdfDir(home), "downloads"))},
		{CatPkgCache, "Volta downloads", fixed(filepath.Join(voltaDir(home), "tools", "inventory"))},
	}

	var (
		mu      sync.Mutex
		items   []Item
		covered []string // cache dirs reported by a named spec
		wg      sync.WaitGroup
	)
	for _, spec := range specs {
		wg.Go(func() {
			var paths []string
			seen := map[string]bool{}
			for _, p := range spec.paths(ctx) {
				if p == "" || !filepath.IsAbs(p) || seen[p] || !isDir(p) {
					continue
				}
				seen[p] = true
				paths = append(paths, p)
			}
			if len(paths) == 0 {
				return
			}
			mu.Lock()
			covered = append(covered, paths...)
			mu.Unlock()
			it := Item{
				Category: spec.category,
				Label:    spec.label,
				Detail:   strings.Join(paths, ", "),
				remove: func(context.Context) error {
					for _, p := range paths {
						if err := forceRemove(p); err != nil {
							return err
						}
					}
					return nil
				},
			}
			for _, p := range paths {
				it.Size += dirSize(ctx, p)
				if info, err := os.Stat(p); err == nil && info.ModTime().After(it.ModTime) {
					it.ModTime = info.ModTime()
				}
			}
			if it.Size == 0 {
				return
			}
			mu.Lock()
			items = append(items, it)
			mu.Unlock()
		})
	}
	wg.Wait()
	items = append(items, otherCaches(ctx, covered)...)
	return items, ctx.Err()
}

// minOtherCache hides tiny cache folders that aren't worth a row.
const minOtherCache = 1 << 20

// otherCaches lists each folder in the user's cache directory that a named
// spec above doesn't already report. By convention (XDG on Linux,
// ~/Library/Caches on macOS) apps can always rebuild what is in there.
// Windows has no such folder (os.UserCacheDir is all of %LocalAppData%),
// so there the temp folder is offered instead.
func otherCaches(ctx context.Context, covered []string) []Item {
	if runtime.GOOS == "windows" {
		return windowsTemp(ctx)
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil
	}

	var (
		mu    sync.Mutex
		items []Item
		wg    sync.WaitGroup
	)
	for _, e := range entries {
		if !e.IsDir() { // skips files and symlinks
			continue
		}
		name := e.Name()
		if runtime.GOOS == "darwin" && strings.HasPrefix(name, "com.apple.") {
			continue // system caches, often protected by SIP
		}
		path := filepath.Join(cacheDir, name)
		if overlaps(path, covered) {
			continue
		}
		wg.Go(func() {
			size := dirSize(ctx, path)
			if size < minOtherCache {
				return
			}
			it := Item{
				Category: CatUserCache,
				Label:    name,
				Detail:   path,
				Size:     size,
				remove:   func(context.Context) error { return forceRemove(path) },
			}
			if info, err := os.Stat(path); err == nil {
				it.ModTime = info.ModTime()
			}
			mu.Lock()
			items = append(items, it)
			mu.Unlock()
		})
	}
	wg.Wait()
	return items
}

// overlaps reports whether path is, contains, or is inside any covered path.
func overlaps(path string, covered []string) bool {
	for _, c := range covered {
		if c == path || within(c, path) || within(path, c) {
			return true
		}
	}
	return false
}

// windowsTemp offers the contents of %TEMP%. Files held open by running
// programs can't be deleted on Windows, so removal is best effort and the
// folder itself is kept.
func windowsTemp(ctx context.Context) []Item {
	dir := os.TempDir()
	size := dirSize(ctx, dir)
	if size < minOtherCache {
		return nil
	}
	return []Item{{
		Category: CatUserCache,
		Label:    "Temp folder",
		Detail:   dir + " (files in use are skipped)",
		Size:     size,
		remove: func(context.Context) error {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			for _, e := range entries {
				_ = forceRemove(filepath.Join(dir, e.Name()))
			}
			return nil
		},
	}}
}

// condaPkgs finds conda's package caches: `conda info --json` lists them in
// pkgs_dirs; otherwise the usual install locations are tried.
func condaPkgs(home string) func(context.Context) []string {
	return func(ctx context.Context) []string {
		for _, tool := range []string{"conda", "mamba"} {
			if !have(tool) {
				continue
			}
			out, err := run(ctx, 20*time.Second, tool, "info", "--json")
			if err != nil {
				continue
			}
			var info struct {
				PkgsDirs []string `json:"pkgs_dirs"`
			}
			if json.Unmarshal([]byte(out), &info) == nil && len(info.PkgsDirs) > 0 {
				return info.PkgsDirs
			}
		}
		var dirs []string
		for _, d := range []string{"miniconda3", "anaconda3", "miniforge3", "mambaforge"} {
			dirs = append(dirs, filepath.Join(home, d, "pkgs"))
		}
		return dirs
	}
}

func pipTool() string {
	if have("pip3") {
		return "pip3"
	}
	return "pip"
}
