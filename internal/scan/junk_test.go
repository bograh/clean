package scan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
)

func writeText(t *testing.T, path, text string) {
	t.Helper()
	write(t, path, 0)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExtDirName(t *testing.T) {
	cases := map[string][2]string{
		"ms-python.python-2024.1.0":                     {"ms-python.python", "2024.1.0"},
		"redhat.java-1.54.0-linux-x64":                  {"redhat.java", "1.54.0"},
		"vscjava.vscode-java-pack-0.30.5":               {"vscjava.vscode-java-pack", "0.30.5"},
		"rust-lang.rust-analyzer-0.4.2000-darwin-arm64": {"rust-lang.rust-analyzer", "0.4.2000"},
		"esbenp.prettier-vscode-11.0.0-beta.1":          {"esbenp.prettier-vscode", "11.0.0-beta.1"},
	}
	for name, want := range cases {
		m := extDirName.FindStringSubmatch(name)
		if m == nil || m[1] != want[0] || m[2] != want[1] {
			t.Errorf("%s: got %q, want %q", name, m, want)
		}
	}
	for _, name := range []string{".obsolete", "extensions.json", "noversion.ext"} {
		if extDirName.MatchString(name) {
			t.Errorf("%s should not match", name)
		}
	}
}

func TestOldExtensionsWithManifest(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{
		"a.one-1.0.0", "a.one-1.2.0", // 1.0.0 is in use, 1.2.0 isn't (half-finished update?)
		"b.two-2.0.0", "b.two-3.0.0-linux-x64", // 3.0.0 in use: 2.0.0 is old
		"c.three-1.0.0", "c.three-2.0.0", // neither listed: unsure, keep both
		"d.four-1.0.0", // marked obsolete: uninstalled
		"e.five-5.0.0", // single version in use
	} {
		write(t, filepath.Join(dir, n, "package.json"), 10)
	}
	writeText(t, filepath.Join(dir, "extensions.json"), `[
	 {"identifier":{"id":"a.one"},"version":"1.0.0","relativeLocation":"a.one-1.0.0"},
	 {"identifier":{"id":"b.two"},"version":"3.0.0","location":{"path":"/c:/x/b.two-3.0.0-linux-x64"}},
	 {"identifier":{"id":"e.five"},"version":"5.0.0","relativeLocation":"e.five-5.0.0"}]`)
	writeText(t, filepath.Join(dir, ".obsolete"), `{"d.four-1.0.0":true,"e.five-5.0.0":true}`)

	got := labels(oldExtensions(dir, "VS Code"))
	want := []string{"a.one 1.2.0 (VS Code)", "b.two 2.0.0 (VS Code)", "d.four 1.0.0 (VS Code)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestOldExtensionsWithoutManifest(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.one-1.9.0", "a.one-1.10.0", "a.one-1.2.0", "b.two-1.0.0"} {
		write(t, filepath.Join(dir, n, "package.json"), 10)
	}
	got := labels(oldExtensions(dir, "Cursor"))
	want := []string{"a.one 1.2.0 (Cursor)", "a.one 1.9.0 (Cursor)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestChromiumCaches(t *testing.T) {
	base := t.TempDir()
	// An Electron app with a session partition.
	writeText(t, filepath.Join(base, "Slack/Preferences"), `{"x":1}`)
	write(t, filepath.Join(base, "Slack/Cache/Cache_Data/f"), 10)
	write(t, filepath.Join(base, "Slack/GPUCache/f"), 10)
	write(t, filepath.Join(base, "Slack/Local Storage/leveldb/f"), 10) // data: kept
	write(t, filepath.Join(base, "Slack/Partitions/team1/Code Cache/js/f"), 10)
	write(t, filepath.Join(base, "Slack/Partitions/team1/IndexedDB/f"), 10)
	// VS Code.
	write(t, filepath.Join(base, "Code/Code Cache/f"), 10)
	write(t, filepath.Join(base, "Code/CachedData/abc/f"), 10)
	write(t, filepath.Join(base, "Code/User/settings.json"), 10)
	// A browser with profiles, one vendor level down.
	write(t, filepath.Join(base, "Google/Chrome/Local State"), 10)
	writeText(t, filepath.Join(base, "Google/Chrome/Default/Preferences"), `{}`)
	write(t, filepath.Join(base, "Google/Chrome/Default/Service Worker/CacheStorage/f"), 10)
	write(t, filepath.Join(base, "Google/Chrome/Default/Service Worker/Database/f"), 10)
	writeText(t, filepath.Join(base, "Google/Chrome/Profile 1/Preferences"), `{}`)
	write(t, filepath.Join(base, "Google/Chrome/Profile 1/Cache/f"), 10)
	// Not Chromium: a "Cache" folder alone, or a non-JSON Preferences file.
	write(t, filepath.Join(base, "someapp/Cache/f"), 10)
	writeText(t, filepath.Join(base, "otherapp/Preferences"), "key=value")
	write(t, filepath.Join(base, "otherapp/Cache/f"), 10)

	got := map[string][]string{}
	for _, root := range chromiumRoots(base) {
		var rels []string
		for _, p := range chromiumCaches(root) {
			rel, _ := filepath.Rel(root, p)
			rels = append(rels, filepath.ToSlash(rel))
		}
		sort.Strings(rels)
		got[appLabel(base, root)] = rels
	}
	want := map[string][]string{
		"Slack":         {"Cache", "GPUCache", "Partitions/team1/Code Cache"},
		"VS Code":       {"CachedData", "Code Cache"},
		"Google Chrome": {"Default/Service Worker/CacheStorage", "Profile 1/Cache"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestXDGTrash(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("freedesktop.org trash")
	}
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	trash := filepath.Join(data, "Trash")
	write(t, filepath.Join(trash, "files/report.pdf"), 100)
	write(t, filepath.Join(trash, "files/old-project/main.go"), 100)
	write(t, filepath.Join(trash, "info/report.pdf.trashinfo"), 10)
	write(t, filepath.Join(trash, "info/old-project.trashinfo"), 10)
	write(t, filepath.Join(trash, "directorysizes"), 10)

	items, err := scanTrash(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Label != "Trash" || items[0].Size <= 0 {
		t.Fatalf("got %+v", items)
	}
	if want := trash + " (2 items)"; items[0].Detail != want {
		t.Errorf("detail %q, want %q", items[0].Detail, want)
	}
	if err := items[0].Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"files", "info"} {
		entries, err := os.ReadDir(filepath.Join(trash, sub))
		if err != nil || len(entries) != 0 {
			t.Errorf("%s: %v entries, err %v; want an empty folder", sub, len(entries), err)
		}
	}
	if exists(filepath.Join(trash, "directorysizes")) {
		t.Error("directorysizes not removed")
	}
	if items, _ := scanTrash(context.Background(), Options{}); len(items) != 0 {
		t.Errorf("empty trash still offered: %+v", items)
	}
}
