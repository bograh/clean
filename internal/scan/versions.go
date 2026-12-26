package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// This file finds old versions installed by SDKMAN, asdf, fnm and Volta,
// and Go SDKs installed with golang.org/dl. As with the other runtime
// finders, a manager's default version and any version on PATH are kept.

// pinWarning is shown for managers where a project file can ask for a
// version that is no longer the default.
func pinWarning(spec, file string) string {
	return spec + " is not your default, but a project's " + file + " may still use it"
}

// onPath returns the names of the folders directly inside dir that PATH
// points into, after resolving symlinks (such as SDKMAN's current, or fnm's
// per-shell links).
func onPath(dir string) map[string]bool {
	keep := map[string]bool{}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		if within(p, dir) {
			rel, _ := filepath.Rel(dir, p)
			keep[strings.Split(rel, string(filepath.Separator))[0]] = true
		}
	}
	return keep
}

// newest returns the highest version in vs.
func newest(vs []string) string {
	sorted := append([]string(nil), vs...)
	sortVersions(sorted)
	return sorted[len(sorted)-1]
}

// --- SDKMAN ----------------------------------------------------------------

func sdkmanDir(home string) string {
	if d := os.Getenv("SDKMAN_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".sdkman")
}

// sdkmanVersions finds candidate versions (Java, Gradle, Maven, Kotlin...)
// other than each candidate's current one. Candidates without a current
// version are left alone.
func sdkmanVersions(_ context.Context, home string) []Item {
	candidates := filepath.Join(sdkmanDir(home), "candidates")
	var items []Item
	for _, tool := range subdirs(candidates) {
		dir := filepath.Join(candidates, tool)
		versions := subdirs(dir) // skips the "current" symlink
		if len(versions) < 2 {
			continue
		}
		keep := onPath(dir)
		if target, err := os.Readlink(filepath.Join(dir, "current")); err == nil {
			keep[filepath.Base(target)] = true
		}
		if len(keep) == 0 {
			continue
		}
		for _, v := range versions {
			if keep[v] {
				continue
			}
			it := runtimeItem(tool+" "+v+" (SDKMAN)", filepath.Join(dir, v), nil)
			it.Warning = pinWarning(tool+" "+v, ".sdkmanrc")
			items = append(items, it)
		}
	}
	return items
}

// --- asdf ------------------------------------------------------------------

func asdfDir(home string) string {
	if d := os.Getenv("ASDF_DATA_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".asdf")
}

// asdfVersions finds installed versions that aren't set in the global
// .tool-versions. For a tool the global file doesn't mention, the newest
// version is kept.
func asdfVersions(_ context.Context, home string) []Item {
	installs := filepath.Join(asdfDir(home), "installs")
	tools := subdirs(installs)
	if len(tools) == 0 {
		return nil
	}
	name := os.Getenv("ASDF_TOOL_VERSIONS_FILENAME")
	if name == "" {
		name = os.Getenv("ASDF_DEFAULT_TOOL_VERSIONS_FILENAME")
	}
	if name == "" {
		name = ".tool-versions"
	}
	global := readToolVersions(filepath.Join(home, filepath.Base(name)))

	var items []Item
	for _, tool := range tools {
		dir := filepath.Join(installs, tool)
		versions := subdirs(dir)
		if len(versions) < 2 {
			continue
		}
		keep := onPath(dir)
		for _, v := range global[tool] {
			keep[v] = true
		}
		if len(global[tool]) == 0 {
			keep[newest(versions)] = true
		}
		for _, v := range versions {
			if keep[v] {
				continue
			}
			spec := tool + " " + v
			it := runtimeItem(spec+" (asdf)", filepath.Join(dir, v), func(ctx context.Context) error {
				if have("asdf") { // also removes the version's shims
					_, err := run(ctx, 2*time.Minute, "asdf", "uninstall", tool, v)
					return err
				}
				return forceRemove(filepath.Join(dir, v))
			})
			it.Warning = pinWarning(spec, ".tool-versions")
			items = append(items, it)
		}
	}
	return items
}

// readToolVersions parses a .tool-versions file: "<tool> <version>..." per
// line, with # comments.
func readToolVersions(path string) map[string][]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if fields := strings.Fields(line); len(fields) > 1 {
			out[fields[0]] = append(out[fields[0]], fields[1:]...)
		}
	}
	return out
}

// --- fnm -------------------------------------------------------------------

// fnmDirs lists where fnm may keep its data.
func fnmDirs(home string) []string {
	if d := os.Getenv("FNM_DIR"); d != "" {
		return []string{d}
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	dirs := []string{filepath.Join(home, ".fnm"), filepath.Join(data, "fnm")}
	switch runtime.GOOS {
	case "darwin":
		dirs = append(dirs, filepath.Join(home, "Library", "Application Support", "fnm"))
	case "windows":
		if d := os.Getenv("APPDATA"); d != "" {
			dirs = append(dirs, filepath.Join(d, "fnm"))
		}
	}
	return dirs
}

// fnmVersions finds Node versions that no fnm alias (default or other)
// points to and that no shell is using.
func fnmVersions(_ context.Context, home string) []Item {
	var items []Item
	for _, root := range fnmDirs(home) {
		versionsDir := filepath.Join(root, "node-versions")
		versions := subdirs(versionsDir)
		if len(versions) < 2 {
			continue
		}
		keep := onPath(versionsDir)
		// Each alias is a symlink to node-versions/<version>/installation.
		aliases := filepath.Join(root, "aliases")
		entries, _ := os.ReadDir(aliases)
		for _, e := range entries {
			if real, err := filepath.EvalSymlinks(filepath.Join(aliases, e.Name())); err == nil {
				keep[filepath.Base(filepath.Dir(real))] = true
			}
		}
		if len(keep) == 0 {
			keep[newest(versions)] = true
		}
		for _, v := range versions {
			if !keep[v] {
				items = append(items, runtimeItem("Node "+v+" (fnm)", filepath.Join(versionsDir, v), nil))
			}
		}
	}
	return items
}

// --- Volta -----------------------------------------------------------------

func voltaDir(home string) string {
	if d := os.Getenv("VOLTA_HOME"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Volta")
		}
	}
	return filepath.Join(home, ".volta")
}

// voltaVersions finds Node, npm, Yarn and pnpm versions other than the
// default platform. Volta downloads a version again when a project pins it.
func voltaVersions(_ context.Context, home string) []Item {
	root := voltaDir(home)
	image := filepath.Join(root, "tools", "image")
	keep := voltaDefaults(filepath.Join(root, "tools", "user", "platform.json"))
	if keep == nil {
		return nil // no default set: can't tell what is in use
	}
	names := map[string]string{"node": "Node", "npm": "npm", "yarn": "Yarn", "pnpm": "pnpm"}
	var items []Item
	for tool, name := range names {
		dir := filepath.Join(image, tool)
		for _, v := range subdirs(dir) {
			if keep[tool] == v {
				continue
			}
			it := runtimeItem(name+" "+v+" (Volta)", filepath.Join(dir, v), nil)
			it.Warning = name + " " + v + " is not your default; projects that pin it will download it again"
			items = append(items, it)
		}
	}
	return items
}

// voltaDefaults reads the default tool versions from Volta's platform.json:
// {"node":{"runtime":"20.11.0","npm":"10.2.4"},"yarn":"1.22.19","pnpm":null}.
func voltaDefaults(path string) map[string]string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p struct {
		Node *struct {
			Runtime string  `json:"runtime"`
			NPM     *string `json:"npm"`
		} `json:"node"`
		Yarn *string `json:"yarn"`
		PNPM *string `json:"pnpm"`
	}
	if json.Unmarshal(b, &p) != nil || p.Node == nil || p.Node.Runtime == "" {
		return nil
	}
	keep := map[string]string{"node": p.Node.Runtime}
	for tool, v := range map[string]*string{"npm": p.Node.NPM, "yarn": p.Yarn, "pnpm": p.PNPM} {
		if v != nil {
			keep[tool] = *v
		}
	}
	return keep
}

// --- Go SDKs ---------------------------------------------------------------

// goSDKs finds Go versions installed with `go install golang.org/dl/goX.Y`
// and `goX.Y download`, which live in ~/sdk/goX.Y. The one that is the
// active GOROOT is kept. Removing a version also removes its goX.Y wrapper
// command from GOPATH/bin.
func goSDKs(_ context.Context, home string) []Item {
	sdk := filepath.Join(home, "sdk")
	goroot := goEnv("GOROOT")
	if real, err := filepath.EvalSymlinks(goroot); err == nil {
		goroot = real
	}
	var bins []string
	for _, p := range filepath.SplitList(goEnv("GOPATH")) {
		bins = append(bins, filepath.Join(p, "bin"))
	}
	if gobin := os.Getenv("GOBIN"); gobin != "" {
		bins = append(bins, gobin)
	}

	var items []Item
	for _, v := range subdirs(sdk) {
		path := filepath.Join(sdk, v)
		if !strings.HasPrefix(v, "go1") || !isDir(filepath.Join(path, "bin")) {
			continue
		}
		if real, err := filepath.EvalSymlinks(path); err == nil && goroot != "" && (real == goroot || within(goroot, real)) {
			continue
		}
		items = append(items, runtimeItem("Go "+strings.TrimPrefix(v, "go")+" (golang.org/dl)", path, func(context.Context) error {
			if err := forceRemove(path); err != nil {
				return err
			}
			for _, b := range bins {
				for _, name := range []string{v, v + ".exe"} {
					_ = os.Remove(filepath.Join(b, name))
				}
			}
			return nil
		}))
	}
	return items
}
