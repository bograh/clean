// Package scan finds reclaimable developer artifacts: dependency folders,
// build output, tool caches, app caches, old editor extensions, the trash
// and unused Docker resources.
package scan

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Category groups items of the same kind.
type Category string

const (
	CatNodeModules    Category = "node_modules"
	CatJSBuild        Category = "js_build"
	CatBuildOutput    Category = "build_output"
	CatRustTarget     Category = "rust_target"
	CatPython         Category = "python"
	CatGoCache        Category = "go_cache"
	CatPkgCache       Category = "pkg_cache"
	CatUserCache      Category = "user_cache"
	CatAppCache       Category = "app_cache"
	CatRuntimes       Category = "runtimes"
	CatEditorExt      Category = "editor_extensions"
	CatMobile         Category = "mobile"
	CatTrash          Category = "trash"
	CatSystem         Category = "system"
	CatDockerImages   Category = "docker_images"
	CatDockerStopped  Category = "docker_stopped"
	CatDockerRunning  Category = "docker_running"
	CatDockerVolumes  Category = "docker_volumes"
	CatDockerBuildCch Category = "docker_build_cache"
)

// CategoryInfo describes a category for display.
type CategoryInfo struct {
	ID    Category
	Title string
	Desc  string
	// Risky categories hold things that cannot be recreated by a rebuild or
	// re-download (running containers, volume data).
	Risky bool
}

// Categories lists every category in display order.
var Categories = []CategoryInfo{
	{ID: CatNodeModules, Title: "Node modules", Desc: "node_modules folders; restore with npm/yarn/pnpm install"},
	{ID: CatJSBuild, Title: "JS framework build output", Desc: ".next, .nuxt, .svelte-kit, .turbo, .parcel-cache, .angular"},
	{ID: CatBuildOutput, Title: "Git-ignored build output", Desc: "dist, build, out, bin/obj, coverage, .venv, .gradle, .terraform... that git ignores"},
	{ID: CatRustTarget, Title: "Rust build output", Desc: "Cargo target/ folders; restore with cargo build"},
	{ID: CatPython, Title: "Python caches", Desc: "__pycache__, .pytest_cache, .mypy_cache, .ruff_cache, .tox"},
	{ID: CatGoCache, Title: "Go caches", Desc: "Go build/test cache and module download cache"},
	{ID: CatPkgCache, Title: "Package manager caches", Desc: "npm, yarn, pnpm, bun, pip, cargo, gradle, maven download caches"},
	{ID: CatUserCache, Title: "Other app caches", Desc: "Everything else in your cache folder; apps rebuild it (close them first)"},
	{ID: CatAppCache, Title: "Electron & browser caches", Desc: "Cache, Code Cache, GPUCache... of Slack, Discord, VS Code, Chrome and other Chromium apps; close them first"},
	{ID: CatRuntimes, Title: "Old runtime versions", Desc: "Node, Rust, Java, Python, Ruby, Go... versions that aren't your default; old editor servers"},
	{ID: CatEditorExt, Title: "Old editor extensions", Desc: "Old versions of VS Code, Cursor and Windsurf extensions that an update replaced"},
	{ID: CatMobile, Title: "Xcode & Android", Desc: "DerivedData, old device support, simulator caches, Android emulators"},
	{ID: CatSystem, Title: "System files (sudo)", Desc: "Archived system logs, package manager caches, disabled snap revisions; runs as root through sudo"},
	{ID: CatTrash, Title: "Trash", Desc: "Files you already deleted; they can't be restored afterwards", Risky: true},
	{ID: CatDockerImages, Title: "Docker images without containers", Desc: "Docker/Podman images no container (running or stopped) uses"},
	{ID: CatDockerStopped, Title: "Docker stopped containers", Desc: "Exited or created containers"},
	{ID: CatDockerRunning, Title: "Docker running containers", Desc: "Will be stopped and removed", Risky: true},
	{ID: CatDockerVolumes, Title: "Docker unused volumes", Desc: "Volumes no container is using; their data is deleted", Risky: true},
	{ID: CatDockerBuildCch, Title: "Docker build cache", Desc: "BuildKit cache not used by a running build"},
}

// Info returns the CategoryInfo for c.
func (c Category) Info() CategoryInfo {
	for _, ci := range Categories {
		if ci.ID == c {
			return ci
		}
	}
	return CategoryInfo{ID: c, Title: string(c)}
}

// Item is one reclaimable thing.
type Item struct {
	Category Category
	Label    string    // path, image name, container name...
	Detail   string    // extra context shown next to the label
	Size     int64     // bytes; negative when unknown
	ModTime  time.Time // last modification, zero when unknown
	Warning  string    // shown in the confirmation step
	Sudo     string    // the command run as root to delete it, if any

	remove func(ctx context.Context) error
}

// Remove deletes the item.
func (i Item) Remove(ctx context.Context) error {
	if i.remove == nil {
		return errors.New("item cannot be removed")
	}
	return i.remove(ctx)
}

// Options configure a scan.
type Options struct {
	Roots    []string // directories to search for project artifacts
	MaxDepth int      // max directory depth below each root (0 = unlimited)
	Progress *Progress
}

// Progress counters are updated during a scan and may be read concurrently.
type Progress struct {
	DirsVisited atomic.Int64
	Found       atomic.Int64 // project folders found
	Measured    atomic.Int64 // project folders whose size is known
}

// Scanner produces items.
type Scanner struct {
	Name string
	Run  func(ctx context.Context, opts Options) ([]Item, error)
}

// SkippedError reports that a scanner did not apply (e.g. tool not installed).
type SkippedError struct{ Reason string }

func (e SkippedError) Error() string { return e.Reason }

func skipped(format string, a ...any) error { return SkippedError{Reason: fmt.Sprintf(format, a...)} }

// IsSkipped reports whether err is a SkippedError.
func IsSkipped(err error) bool {
	var s SkippedError
	return errors.As(err, &s)
}

// Scanners returns every scanner.
func Scanners() []Scanner {
	return []Scanner{
		{Name: "projects", Run: scanProjects},
		{Name: "caches", Run: scanCaches},
		{Name: "runtimes", Run: scanRuntimes},
		{Name: "app caches", Run: scanAppCaches},
		{Name: "extensions", Run: scanEditorExtensions},
		{Name: "trash", Run: scanTrash},
		{Name: "system", Run: scanSystem},
		{Name: "mobile", Run: scanMobile},
		{Name: "docker", Run: scanDocker},
		{Name: "podman", Run: scanPodman},
	}
}
