package scan

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestParseHumanSize(t *testing.T) {
	cases := map[string]int64{
		"0B": 0, "4.1kB": 4100, "439MB": 439e6, "1.2GB (53%)": 1.2e9,
		"13.06GB": 13.06e9, "N/A": -1, "": -1, "abc": -1, "1MiB": 1 << 20,
	}
	for in, want := range cases {
		if got := parseHumanSize(in); got != want {
			t.Errorf("parseHumanSize(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{-1: "?", 0: "0 B", 999: "999 B", 1500: "1.5 kB", 15.3e9: "15.3 GB"}
	for in, want := range cases {
		if got := HumanSize(in); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", in, got, want)
		}
	}
}

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanProjects(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "web/package.json"), 10)
	write(t, filepath.Join(root, "web/node_modules/react/index.js"), 1000)
	write(t, filepath.Join(root, "web/node_modules/react/node_modules/x/i.js"), 500) // nested: counted in parent only
	write(t, filepath.Join(root, "web/.next/cache/a"), 300)
	write(t, filepath.Join(root, "notjs/.next/a"), 300) // no package.json: ignored
	write(t, filepath.Join(root, "crate/Cargo.toml"), 10)
	write(t, filepath.Join(root, "crate/target/debug/bin"), 2000)
	write(t, filepath.Join(root, "java/target/classes/A.class"), 100) // no Cargo.toml: ignored
	write(t, filepath.Join(root, ".hidden/node_modules/a.js"), 100)   // hidden dirs are skipped
	write(t, filepath.Join(root, "py/pyproject.toml"), 1)
	write(t, filepath.Join(root, "py/pkg/__pycache__/a.pyc"), 50)
	write(t, filepath.Join(root, "py/pkg/sub/__pycache__/b.pyc"), 50)
	write(t, filepath.Join(root, "py/venv/lib/__pycache__/c.pyc"), 50) // virtualenv: skipped
	if err := os.MkdirAll(filepath.Join(root, "empty/node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}

	items, err := scanProjects(context.Background(), Options{Roots: []string{root}, Progress: &Progress{}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, it := range items {
		rel, _ := filepath.Rel(root, it.Label)
		got[string(it.Category)+" "+filepath.ToSlash(rel)] = it.Size
	}
	// Sizes are allocated blocks: every small test file occupies one block.
	blk := blockSize(t)
	want := map[string]int64{
		"node_modules web/node_modules": 2 * blk,
		"js_build web/.next":            1 * blk,
		"rust_target crate/target":      1 * blk,
		"python py/**/__pycache__":      2 * blk,
	}
	if len(got) != len(want) {
		keys := make([]string, 0, len(got))
		for k := range got {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		t.Fatalf("got items:\n  %s", strings.Join(keys, "\n  "))
	}
	for k, size := range want {
		if got[k] != size {
			t.Errorf("%s: size %d, want %d (present=%v)", k, got[k], size, got[k] != 0)
		}
	}

	// Removing the merged python item deletes every __pycache__ it covers.
	for _, it := range items {
		if it.Category == CatPython {
			if err := it.Remove(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, p := range []string{"py/pkg/__pycache__", "py/pkg/sub/__pycache__"} {
		if exists(filepath.Join(root, p)) {
			t.Errorf("%s still exists", p)
		}
	}
	if !exists(filepath.Join(root, "py/pyproject.toml")) {
		t.Error("project file was removed")
	}
}

// blockSize is the space one small file occupies on the test filesystem.
func blockSize(t *testing.T) int64 {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f"), 1)
	return dirSize(context.Background(), dir)
}

func TestDirSizeHardlinks(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "store/pkg.js"), 10000)
	write(t, filepath.Join(root, "own/own.js"), 10)
	if err := os.Link(filepath.Join(root, "store/pkg.js"), filepath.Join(root, "own/linked.js")); err != nil {
		t.Skip("hardlinks not supported:", err)
	}
	ctx := context.Background()
	blk := blockSize(t)
	pkg := dirSize(ctx, filepath.Join(root, "store")) // still has 2 links, one elsewhere: frees nothing
	own := dirSize(ctx, filepath.Join(root, "own"))
	all := dirSize(ctx, root)
	if pkg != 0 {
		t.Errorf("store alone = %d, want 0 (its file is still linked from own/)", pkg)
	}
	if own != blk {
		t.Errorf("own = %d, want %d (only its unshared file)", own, blk)
	}
	if want := own + 3*blk; all != want { // 10000 bytes = 3 blocks, counted once
		t.Errorf("root = %d, want %d", all, want)
	}
}

func TestMaxDepth(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a/node_modules/x"), 10)
	write(t, filepath.Join(root, "a/b/c/d/node_modules/x"), 10)
	items, _ := scanProjects(context.Background(), Options{Roots: []string{root}, MaxDepth: 2})
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
}

func TestForceRemoveReadOnly(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mod")
	write(t, filepath.Join(dir, "pkg@v1/file.go"), 10)
	// Mimic the Go module cache: read-only files and directories.
	os.Chmod(filepath.Join(dir, "pkg@v1/file.go"), 0o444)
	os.Chmod(filepath.Join(dir, "pkg@v1"), 0o555)
	if err := forceRemove(dir); err != nil {
		t.Fatal(err)
	}
	if exists(dir) {
		t.Fatal("dir still exists")
	}
}
