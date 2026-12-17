package scan

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Folder names that are usually generated build output, dependency installs
// or tool caches. Names like "build" or "bin" are ambiguous on their own, so
// a candidate is only offered when git confirms it is ignored and nothing
// inside it is tracked.
var buildOutputNames = map[string]bool{
	"dist": true, "build": true, "out": true, "bin": true, "obj": true,
	"coverage": true, ".nyc_output": true, "storybook-static": true,
	"venv": true, ".venv": true,
	".gradle": true, ".terraform": true, ".dart_tool": true, ".expo": true,
	".zig-cache": true, "zig-cache": true, "zig-out": true,
	"_build": true, ".build": true, ".output": true, ".vercel": true,
	".serverless": true, ".vite": true, ".cache": true, ".docusaurus": true,
	".astro": true, ".wrangler": true, ".pnpm-store": true,
}

func isBuildOutputName(name string) bool {
	return buildOutputNames[name] || strings.HasPrefix(name, "cmake-build-")
}

// descendIntoCandidate reports whether the walk should keep looking inside a
// candidate folder. Visible names like "build" can hold real source (and
// nested projects) when they turn out not to be ignored; hidden folders and
// virtualenvs never do.
func descendIntoCandidate(name string) bool {
	return !strings.HasPrefix(name, ".") && name != "venv"
}

// confirmIgnored returns the candidates that git ignores and that contain no
// tracked files, outermost only.
func confirmIgnored(ctx context.Context, candidates []string) []string {
	if len(candidates) == 0 || !have("git") {
		return nil
	}
	home, _ := os.UserHomeDir()

	byRepo := map[string][]string{}
	repoOf := map[string]string{} // memo: dir -> repo root ("" for none)
	for _, c := range candidates {
		repo := findRepo(filepath.Dir(c), repoOf)
		// A repo at (or above) the home directory is usually a dotfiles
		// setup that ignores everything; trusting it would offer ~/bin.
		if repo == "" || isAncestorOrSelf(repo, home) {
			continue
		}
		byRepo[repo] = append(byRepo[repo], c)
	}

	var confirmed []string
	for repo, paths := range byRepo {
		if ctx.Err() != nil {
			return nil
		}
		confirmed = append(confirmed, ignoredInRepo(ctx, repo, paths)...)
	}
	return outermost(confirmed)
}

func ignoredInRepo(ctx context.Context, repo string, paths []string) []string {
	out, err := runStdin(ctx, 30*time.Second, strings.Join(paths, "\n")+"\n",
		"git", "-C", repo, "check-ignore", "--stdin")
	if err != nil || out == "" { // exit status 1 just means "none ignored"
		return nil
	}
	ignored := strings.Split(out, "\n")

	// Belt and braces: drop any folder that has tracked files inside it.
	args := append([]string{"-C", repo, "ls-files", "-z", "--"}, ignored...)
	tracked, err := runStdin(ctx, 30*time.Second, "", "git", args...)
	if err != nil {
		return nil
	}
	if tracked == "" {
		return ignored
	}
	var keep []string
	for _, dir := range ignored {
		rel, err := filepath.Rel(repo, dir)
		if err != nil {
			continue
		}
		prefix := filepath.ToSlash(rel) + "/"
		hasTracked := false
		for _, f := range strings.Split(tracked, "\x00") {
			if strings.HasPrefix(f, prefix) {
				hasTracked = true
				break
			}
		}
		if !hasTracked {
			keep = append(keep, dir)
		}
	}
	return keep
}

// findRepo returns the nearest ancestor of dir (inclusive) containing .git.
func findRepo(dir string, memo map[string]string) string {
	var visited []string
	repo := ""
	for d := dir; ; {
		if r, ok := memo[d]; ok {
			repo = r
			break
		}
		visited = append(visited, d)
		if exists(filepath.Join(d, ".git")) {
			repo = d
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	for _, v := range visited {
		memo[v] = repo
	}
	return repo
}

// isAncestorOrSelf reports whether a is b or a parent directory of b.
func isAncestorOrSelf(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && (rel == "." || !strings.HasPrefix(rel, ".."))
}

// within reports whether p is strictly inside dir.
func within(p, dir string) bool {
	return p != dir && strings.HasPrefix(p, dir+string(filepath.Separator))
}

// outermost drops paths that are inside another path in the list.
func outermost(paths []string) []string {
	sort.Strings(paths)
	var out []string
	for _, p := range paths {
		if len(out) > 0 && (p == out[len(out)-1] || within(p, out[len(out)-1])) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// runStdin runs a command with the given stdin and returns trimmed stdout.
func runStdin(ctx context.Context, timeout time.Duration, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return strings.TrimRight(stdout.String(), "\n\x00"), err
}
