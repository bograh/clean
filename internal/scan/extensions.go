package scan

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sync"
)

// extensionDirs maps editor extension folders (relative to home) to the
// editor's name. The *-server folders belong to remote (WSL, SSH, container)
// installs.
var extensionDirs = map[string]string{
	".vscode":                 "VS Code",
	".vscode-insiders":        "VS Code Insiders",
	".vscode-oss":             "VSCodium",
	".cursor":                 "Cursor",
	".windsurf":               "Windsurf",
	".vscode-server":          "VS Code server",
	".vscode-server-insiders": "VS Code Insiders server",
	".vscodium-server":        "VSCodium server",
	".cursor-server":          "Cursor server",
	".windsurf-server":        "Windsurf server",
}

// extDirName matches extension folders: <publisher>.<name>-<version>, where
// the version may have a pre-release part and be followed by a target
// platform such as -linux-x64.
var extDirName = regexp.MustCompile(`^([^.]+\.[^.]+?)-(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+?)?)(?:-(?:win32|linux|alpine|darwin|web)-[a-z0-9]+)?$`)

// scanEditorExtensions finds extension folders that VS Code-style editors
// left behind: older versions of an extension after it updated, and
// extensions marked as uninstalled. The version the editor uses is never
// offered.
func scanEditorExtensions(ctx context.Context, _ Options) ([]Item, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil, skipped("no home directory")
	}
	var items []Item
	for dir, editor := range extensionDirs {
		items = append(items, oldExtensions(filepath.Join(home, dir, "extensions"), editor)...)
	}

	var wg sync.WaitGroup
	for i := range items {
		wg.Go(func() { items[i].Size, items[i].ModTime = measure(ctx, []string{items[i].Detail}) })
	}
	wg.Wait()
	var out []Item
	for _, it := range items {
		if it.Size > 0 {
			out = append(out, it)
		}
	}
	return out, ctx.Err()
}

// oldExtensions lists the leftover extension folders in dir.
//
// The editor records the folders it uses in extensions.json. When that file
// can be read, a folder is offered only if the editor doesn't use it and
// either another version of the same extension is in use or the editor has
// marked it obsolete. Without extensions.json, every version but the newest
// of each extension is offered.
func oldExtensions(dir, editor string) []Item {
	names := subdirs(dir)
	if len(names) == 0 {
		return nil
	}
	inUse, known := extensionsInUse(dir)
	obsolete := obsoleteExtensions(dir)

	type ext struct{ dir, version string }
	byID := map[string][]ext{}
	for _, n := range names {
		if m := extDirName.FindStringSubmatch(n); m != nil {
			byID[m[1]] = append(byID[m[1]], ext{n, m[2]})
		}
	}

	offer := map[string]bool{}
	for _, n := range names {
		if obsolete[n] && !inUse[n] {
			offer[n] = true // uninstalled
		}
	}
	for _, exts := range byID {
		if len(exts) < 2 {
			continue
		}
		if known {
			used := false
			for _, e := range exts {
				used = used || inUse[e.dir]
			}
			if !used {
				continue // can't tell which version is current: keep all
			}
			for _, e := range exts {
				if !inUse[e.dir] {
					offer[e.dir] = true
				}
			}
			continue
		}
		versions := make([]string, len(exts))
		for i, e := range exts {
			versions[i] = e.version
		}
		sortVersions(versions)
		newest := versions[len(versions)-1]
		for _, e := range exts {
			if e.version != newest {
				offer[e.dir] = true
			}
		}
	}

	var items []Item
	for n := range offer {
		label := n
		if m := extDirName.FindStringSubmatch(n); m != nil {
			label = m[1] + " " + m[2]
		}
		p := filepath.Join(dir, n)
		items = append(items, Item{
			Category: CatEditorExt,
			Label:    label + " (" + editor + ")",
			Detail:   p,
			remove:   func(context.Context) error { return forceRemove(p) },
		})
	}
	return items
}

// extensionsInUse reads the folders listed in dir/extensions.json. known is
// false when the file is missing or unreadable.
func extensionsInUse(dir string) (inUse map[string]bool, known bool) {
	b, err := os.ReadFile(filepath.Join(dir, "extensions.json"))
	if err != nil {
		return nil, false
	}
	var entries []struct {
		RelativeLocation string `json:"relativeLocation"`
		Location         struct {
			Path string `json:"path"`
		} `json:"location"`
	}
	if json.Unmarshal(b, &entries) != nil {
		return nil, false
	}
	inUse = map[string]bool{}
	for _, e := range entries {
		switch {
		case e.RelativeLocation != "":
			inUse[e.RelativeLocation] = true
		case e.Location.Path != "":
			inUse[path.Base(e.Location.Path)] = true // a URI path, always '/'
		}
	}
	return inUse, true
}

// obsoleteExtensions reads dir/.obsolete, where the editor marks folders it
// will delete on its next start.
func obsoleteExtensions(dir string) map[string]bool {
	b, err := os.ReadFile(filepath.Join(dir, ".obsolete"))
	if err != nil {
		return nil
	}
	var m map[string]bool
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}
