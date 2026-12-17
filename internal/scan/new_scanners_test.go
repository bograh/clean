package scan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestIgnoredBuildOutput(t *testing.T) {
	if !have("git") {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	repo := filepath.Join(root, "app")
	write(t, filepath.Join(repo, ".gitignore"), 0)
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("dist/\nbin/\n/out\n.venv\n"), 0o644)
	write(t, filepath.Join(repo, "dist/bundle.js"), 100)             // ignored: offered
	write(t, filepath.Join(repo, "dist/node_modules/x/i.js"), 50)    // inside ignored dist: counted once, in dist
	write(t, filepath.Join(repo, "build/main.go"), 10)               // not ignored: source, never offered
	write(t, filepath.Join(repo, "build/package.json"), 1)           //
	write(t, filepath.Join(repo, "build/node_modules/y/i.js"), 70)   // still found as node_modules
	write(t, filepath.Join(repo, "bin/tool"), 30)                    // ignored, but...
	write(t, filepath.Join(repo, "bin/keep.sh"), 5)                  // ...has a tracked file: not offered
	write(t, filepath.Join(repo, "out/a"), 40)                       // ignored: offered
	write(t, filepath.Join(repo, ".venv/lib/__pycache__/x.pyc"), 20) // ignored venv: offered, pycache not separate
	write(t, filepath.Join(root, "norepo/dist/a.js"), 10)            // not in a repo: not offered
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".gitignore", "build/main.go", "build/package.json")
	git(t, repo, "add", "-f", "bin/keep.sh")
	git(t, repo, "commit", "-qm", "init")

	items, err := scanProjects(context.Background(), Options{Roots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, it := range items {
		rel, _ := filepath.Rel(root, it.Label)
		got[string(it.Category)+" "+filepath.ToSlash(rel)] = it.Size
	}
	blk := blockSize(t)
	want := map[string]int64{
		"build_output app/dist":               2 * blk, // bundle.js + the node_modules inside it
		"build_output app/out":                1 * blk,
		"build_output app/.venv":              1 * blk,
		"node_modules app/build/node_modules": 1 * blk,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestOutermostAndOverlaps(t *testing.T) {
	sep := string(filepath.Separator)
	got := outermost([]string{"/a/b" + sep + "c", "/a/b", "/a/bc", "/d"})
	want := []string{"/a/b", "/a/bc", "/d"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outermost = %v, want %v", got, want)
	}
	covered := []string{"/c/go-build", "/c/pnpm/store"}
	for path, wantOverlap := range map[string]bool{
		"/c/go-build": true, "/c/pnpm": true, "/c/go-build/x": true, "/c/go": false, "/c/pip": false,
	} {
		if overlaps(path, covered) != wantOverlap {
			t.Errorf("overlaps(%q) = %v", path, !wantOverlap)
		}
	}
	if !isAncestorOrSelf("/home/u", "/home/u") || !isAncestorOrSelf("/home", "/home/u") || isAncestorOrSelf("/home/u/code", "/home/u") {
		t.Error("isAncestorOrSelf wrong")
	}
}

func TestSortVersions(t *testing.T) {
	vs := []string{"v22.1.0", "v20.19.6", "v9.11.2", "v22.21.1", "v20.2.0"}
	sortVersions(vs)
	want := []string{"v9.11.2", "v20.2.0", "v20.19.6", "v22.1.0", "v22.21.1"}
	if !reflect.DeepEqual(vs, want) {
		t.Errorf("got %v", vs)
	}
}

func TestResolveNvmAlias(t *testing.T) {
	dir := t.TempDir()
	installed := []string{"v18.20.0", "v20.19.6", "v22.1.0", "v22.21.1"}
	write(t, filepath.Join(dir, "alias/lts/jod"), 0)
	os.WriteFile(filepath.Join(dir, "alias/lts/jod"), []byte("v22.21.1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "alias/lts/*"), []byte("lts/jod\n"), 0o644)
	cases := map[string]string{
		"22": "v22.21.1", "v20.19.6": "v20.19.6", "20.19.6": "v20.19.6", "18": "v18.20.0",
		"lts/*": "v22.21.1", "node": "v22.21.1", "16": "", "2": "",
	}
	for alias, want := range cases {
		if got := resolveNvmAlias(dir, alias, installed, 0); got != want {
			t.Errorf("resolve(%q) = %q, want %q", alias, got, want)
		}
	}
}

func TestNvmKeepsDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NVM_DIR", "")
	for _, v := range []string{"v18.20.0", "v20.19.6", "v22.21.1"} {
		write(t, filepath.Join(home, ".nvm/versions/node", v, "bin/node"), 10)
	}
	os.MkdirAll(filepath.Join(home, ".nvm/alias"), 0o755)
	os.WriteFile(filepath.Join(home, ".nvm/alias/default"), []byte("20\n"), 0o644)
	var labels []string
	for _, it := range nvmVersions(context.Background(), home) {
		labels = append(labels, it.Label)
	}
	sort.Strings(labels)
	want := []string{"Node v18.20.0 (nvm)", "Node v22.21.1 (nvm)"}
	if !reflect.DeepEqual(labels, want) {
		t.Errorf("got %v, want %v (default v20 must be kept)", labels, want)
	}
}

func TestEditorServersKeepNewest(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".vscode-server/bin")
	for i, c := range []string{"old1111111111", "new2222222222", "mid3333333333"} {
		p := filepath.Join(bin, c)
		write(t, filepath.Join(p, "node"), 10)
		ts := time.Now().Add(time.Duration([]int{-3, 0, -1}[i]) * time.Hour)
		os.Chtimes(p, ts, ts)
	}
	var labels []string
	for _, it := range editorServers(context.Background(), home) {
		labels = append(labels, it.Label)
	}
	sort.Strings(labels)
	want := []string{"VS Code server mid3333333", "VS Code server old1111111"}
	if !reflect.DeepEqual(labels, want) {
		t.Errorf("got %v, want %v", labels, want)
	}
}
