package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var goEnvValues = sync.OnceValue(func() map[string]string {
	keys := []string{"GOPATH", "GOMODCACHE", "GOCACHE"}
	vals := map[string]string{}
	if have("go") {
		if out, err := run(context.Background(), 15*time.Second, "go", "env", keys[0], keys[1], keys[2]); err == nil {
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
	switch runtime.GOOS {
	case "windows":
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
	}

	var (
		mu    sync.Mutex
		items []Item
		wg    sync.WaitGroup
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
	return items, ctx.Err()
}

func pipTool() string {
	if have("pip3") {
		return "pip3"
	}
	return "pip"
}
