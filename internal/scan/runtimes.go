package scan

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// scanRuntimes finds installed language runtimes and toolchains that are not
// the default or currently active version, plus superseded editor server
// builds. The active/default version is never offered.
func scanRuntimes(ctx context.Context, _ Options) ([]Item, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil, skipped("no home directory")
	}

	finders := []func(context.Context, string) []Item{
		nvmVersions, rustupToolchains, miseVersions, envVersions, editorServers,
		sdkmanVersions, asdfVersions, fnmVersions, voltaVersions, goSDKs,
	}
	var (
		mu    sync.Mutex
		items []Item
		wg    sync.WaitGroup
	)
	for _, find := range finders {
		wg.Go(func() {
			found := find(ctx, home)
			mu.Lock()
			items = append(items, found...)
			mu.Unlock()
		})
	}
	wg.Wait()

	// Measure everything in parallel, dropping empty entries.
	var sized []Item
	for i := range items {
		wg.Go(func() { items[i].Size = dirSize(ctx, items[i].Detail) })
	}
	wg.Wait()
	for _, it := range items {
		if it.Size > 0 {
			if info, err := os.Stat(it.Detail); err == nil {
				it.ModTime = info.ModTime()
			}
			sized = append(sized, it)
		}
	}
	return sized, ctx.Err()
}

// runtimeItem builds an item whose Detail is the install path (used for sizing).
func runtimeItem(label, path string, remove func(context.Context) error) Item {
	if remove == nil {
		remove = func(context.Context) error { return forceRemove(path) }
	}
	return Item{Category: CatRuntimes, Label: label, Detail: path, remove: remove}
}

// subdirs lists real (non-symlink) directories inside dir.
func subdirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// --- nvm -----------------------------------------------------------------

func nvmVersions(_ context.Context, home string) []Item {
	nvmDir := os.Getenv("NVM_DIR")
	if nvmDir == "" {
		nvmDir = filepath.Join(home, ".nvm")
	}
	versionsDir := filepath.Join(nvmDir, "versions", "node")
	installed := subdirs(versionsDir)
	if len(installed) < 2 {
		return nil
	}
	sortVersions(installed)

	keep := map[string]bool{}
	if v := resolveNvmAlias(nvmDir, "default", installed, 0); v != "" {
		keep[v] = true
	}
	// The node on PATH right now, if nvm provides it.
	if p, err := exec.LookPath("node"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil && within(real, versionsDir) {
			rel, _ := filepath.Rel(versionsDir, real)
			keep[strings.Split(rel, string(filepath.Separator))[0]] = true
		}
	}
	if len(keep) == 0 {
		keep[installed[len(installed)-1]] = true // unknown default: keep newest
	}

	var items []Item
	for _, v := range installed {
		if !keep[v] {
			items = append(items, runtimeItem("Node "+v+" (nvm)", filepath.Join(versionsDir, v), nil))
		}
	}
	return items
}

// resolveNvmAlias turns an nvm alias ("default", "22", "lts/*", "node") into
// an installed version directory name, or "" if it can't be resolved.
func resolveNvmAlias(nvmDir, alias string, installed []string, depth int) string {
	if depth > 5 {
		return ""
	}
	alias = strings.TrimSpace(alias)
	if b, err := os.ReadFile(filepath.Join(nvmDir, "alias", alias)); err == nil {
		return resolveNvmAlias(nvmDir, string(b), installed, depth+1)
	}
	switch alias {
	case "node", "stable", "lts/*":
		return installed[len(installed)-1]
	}
	want := "v" + strings.TrimPrefix(alias, "v")
	best := ""
	for _, v := range installed { // sorted ascending: last match is newest
		if v == want || strings.HasPrefix(v, want+".") {
			best = v
		}
	}
	return best
}

// --- rustup ----------------------------------------------------------------

func rustupToolchains(ctx context.Context, home string) []Item {
	if !have("rustup") {
		return nil
	}
	out, err := run(ctx, 15*time.Second, "rustup", "toolchain", "list")
	if err != nil {
		return nil
	}
	rustupHome := os.Getenv("RUSTUP_HOME")
	if rustupHome == "" {
		rustupHome = filepath.Join(home, ".rustup")
	}
	var items []Item
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.Contains(line, "(") { // (default), (active), (override)
			continue
		}
		name := fields[0]
		items = append(items, runtimeItem("Rust toolchain "+name, filepath.Join(rustupHome, "toolchains", name),
			func(ctx context.Context) error {
				_, err := run(ctx, 2*time.Minute, "rustup", "toolchain", "uninstall", name)
				return err
			}))
	}
	return items
}

// --- mise ------------------------------------------------------------------

func miseVersions(ctx context.Context, _ string) []Item {
	if !have("mise") {
		return nil
	}
	out, err := run(ctx, 20*time.Second, "mise", "ls", "--installed", "--json")
	if err != nil {
		return nil
	}
	var tools map[string][]struct {
		Version     string `json:"version"`
		InstallPath string `json:"install_path"`
		Active      bool   `json:"active"`
	}
	if json.Unmarshal([]byte(out), &tools) != nil {
		return nil
	}
	var items []Item
	for tool, versions := range tools {
		for _, v := range versions {
			if v.Active || v.InstallPath == "" {
				continue
			}
			if fi, err := os.Lstat(v.InstallPath); err != nil || !fi.IsDir() {
				continue // symlinked aliases like "latest"
			}
			spec := tool + "@" + v.Version
			it := runtimeItem(tool+" "+v.Version+" (mise)", v.InstallPath, func(ctx context.Context) error {
				_, err := run(ctx, 2*time.Minute, "mise", "uninstall", spec)
				return err
			})
			it.Warning = spec + " is not active here, but a project's mise config may still pin it"
			items = append(items, it)
		}
	}
	return items
}

// --- pyenv, rbenv, nodenv, goenv -------------------------------------------

// envManager describes a *env-style version manager: versions live in
// <root>/versions/<version> and the selected one is in <root>/version.
type envManager struct {
	tool, rootEnv, dir, lang string
}

var envManagers = []envManager{
	{"pyenv", "PYENV_ROOT", ".pyenv", "Python"},
	{"rbenv", "RBENV_ROOT", ".rbenv", "Ruby"},
	{"nodenv", "NODENV_ROOT", ".nodenv", "Node"},
	{"goenv", "GOENV_ROOT", ".goenv", "Go"},
}

func envVersions(ctx context.Context, home string) []Item {
	var items []Item
	for _, m := range envManagers {
		items = append(items, m.versions(ctx, home)...)
	}
	return items
}

func (m envManager) versions(ctx context.Context, home string) []Item {
	root := os.Getenv(m.rootEnv)
	if root == "" {
		root = filepath.Join(home, m.dir)
	}
	versionsDir := filepath.Join(root, "versions")
	installed := subdirs(versionsDir)
	if len(installed) == 0 {
		return nil
	}

	var selected string
	if have(m.tool) {
		selected, _ = run(ctx, 10*time.Second, m.tool, "version-name")
	}
	if selected == "" {
		b, _ := os.ReadFile(filepath.Join(root, "version"))
		selected = string(b)
	}
	keep := map[string]bool{}
	for _, v := range strings.FieldsFunc(selected, func(r rune) bool { return r == ':' || r == '\n' || r == ' ' }) {
		keep[strings.TrimSpace(v)] = true
	}
	if len(keep) == 0 {
		return nil // can't tell which one is in use
	}

	var items []Item
	for _, v := range installed {
		if !keep[v] {
			items = append(items, runtimeItem(m.lang+" "+v+" ("+m.tool+")", filepath.Join(versionsDir, v), nil))
		}
	}
	return items
}

// --- VS Code-style remote servers -------------------------------------------

// editorServers finds old server builds left behind by VS Code, Cursor and
// similar editors when they connect to WSL, SSH or containers. Each update
// installs a new build next to the old ones; the newest is kept.
func editorServers(_ context.Context, home string) []Item {
	editors := map[string]string{
		".vscode-server":          "VS Code",
		".vscode-server-insiders": "VS Code Insiders",
		".cursor-server":          "Cursor",
		".windsurf-server":        "Windsurf",
		".vscodium-server":        "VSCodium",
	}
	var items []Item
	for dir, name := range editors {
		base := filepath.Join(home, dir)
		for _, container := range []string{filepath.Join(base, "bin"), filepath.Join(base, "cli", "servers")} {
			builds := subdirs(container)
			if len(builds) < 2 {
				continue
			}
			type build struct {
				name string
				mod  time.Time
			}
			var bs []build
			for _, b := range builds {
				if info, err := os.Stat(filepath.Join(container, b)); err == nil {
					bs = append(bs, build{b, info.ModTime()})
				}
			}
			sort.Slice(bs, func(i, j int) bool { return bs[i].mod.After(bs[j].mod) })
			for _, b := range bs[1:] { // keep the newest
				id := strings.TrimPrefix(b.name, "Stable-")
				if len(id) > 10 {
					id = id[:10]
				}
				items = append(items, runtimeItem(name+" server "+id, filepath.Join(container, b.name), nil))
			}
		}
	}
	return items
}

// sortVersions sorts "v20.1.0"-style names by numeric components.
func sortVersions(vs []string) {
	parse := func(v string) []int {
		var nums []int
		for _, p := range strings.Split(strings.TrimPrefix(v, "v"), ".") {
			n := 0
			for _, c := range p {
				if c < '0' || c > '9' {
					break
				}
				n = n*10 + int(c-'0')
			}
			nums = append(nums, n)
		}
		return nums
	}
	sort.SliceStable(vs, func(i, j int) bool {
		a, b := parse(vs[i]), parse(vs[j])
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
}
