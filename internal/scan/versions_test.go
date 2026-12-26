package scan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// noTools hides version-manager commands and clears their settings, so a
// test sees only the fake home it builds.
func noTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, env := range []string{
		"SDKMAN_DIR", "ASDF_DATA_DIR", "ASDF_TOOL_VERSIONS_FILENAME", "ASDF_DEFAULT_TOOL_VERSIONS_FILENAME",
		"FNM_DIR", "XDG_DATA_HOME", "VOLTA_HOME", "PYENV_ROOT", "RBENV_ROOT", "NODENV_ROOT", "GOENV_ROOT",
	} {
		t.Setenv(env, "")
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not supported:", err)
	}
}

func TestSDKMANKeepsCurrentAndPath(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	c := filepath.Join(home, ".sdkman/candidates")
	for _, v := range []string{"java/17.0.9-tem", "java/21.0.5-tem", "java/23-open", "gradle/8.5", "gradle/8.10", "maven/3.9.6"} {
		write(t, filepath.Join(c, v, "bin/x"), 10)
	}
	symlink(t, filepath.Join(c, "java/21.0.5-tem"), filepath.Join(c, "java/current"))
	symlink(t, "8.10", filepath.Join(c, "gradle/current"))
	// `sdk use java 17.0.9-tem` in this shell puts it on PATH.
	t.Setenv("PATH", filepath.Join(c, "java/17.0.9-tem/bin"))

	got := labels(sdkmanVersions(context.Background(), home))
	want := []string{"gradle 8.5 (SDKMAN)", "java 23-open (SDKMAN)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestAsdfKeepsGlobalOrNewest(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	i := filepath.Join(home, ".asdf/installs")
	for _, v := range []string{"nodejs/18.20.0", "nodejs/20.19.6", "nodejs/22.21.1", "python/3.11.9", "python/3.12.4", "ruby/3.3.0"} {
		write(t, filepath.Join(i, v, "bin/x"), 10)
	}
	writeText(t, filepath.Join(home, ".tool-versions"), "# global\nnodejs 20.19.6 18.20.0  # two versions\n")

	got := labels(asdfVersions(context.Background(), home))
	want := []string{"nodejs 22.21.1 (asdf)", "python 3.11.9 (asdf)"} // python not global: newest kept
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestFnmKeepsAliases(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	root := filepath.Join(home, ".local/share/fnm")
	nv := filepath.Join(root, "node-versions")
	for _, v := range []string{"v18.20.0", "v20.19.6", "v22.21.1", "v24.1.0"} {
		write(t, filepath.Join(nv, v, "installation/bin/node"), 10)
	}
	symlink(t, filepath.Join(nv, "v20.19.6/installation"), filepath.Join(root, "aliases/default"))
	symlink(t, filepath.Join(nv, "v18.20.0/installation"), filepath.Join(root, "aliases/legacy"))
	// A shell switched to v24 through fnm's per-shell link.
	shell := filepath.Join(home, ".local/state/fnm_multishells/123_456")
	symlink(t, filepath.Join(nv, "v24.1.0/installation"), shell)
	t.Setenv("PATH", filepath.Join(shell, "bin"))

	got := labels(fnmVersions(context.Background(), home))
	want := []string{"Node v22.21.1 (fnm)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestVoltaKeepsPlatform(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	img := filepath.Join(home, ".volta/tools/image")
	for _, v := range []string{"node/18.20.0", "node/20.19.6", "npm/10.2.4", "npm/10.8.0", "yarn/1.22.19"} {
		write(t, filepath.Join(img, v, "bin/x"), 10)
	}
	writeText(t, filepath.Join(home, ".volta/tools/user/platform.json"),
		`{"node":{"runtime":"20.19.6","npm":"10.8.0"},"yarn":"1.22.19","pnpm":null}`)

	got := labels(voltaVersions(context.Background(), home))
	want := []string{"Node 18.20.0 (Volta)", "npm 10.2.4 (Volta)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	// Without a default platform nothing is offered.
	os.Remove(filepath.Join(home, ".volta/tools/user/platform.json"))
	if items := voltaVersions(context.Background(), home); len(items) != 0 {
		t.Errorf("got %q without platform.json", labels(items))
	}
}

func TestEnvManagersKeepSelected(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	for _, v := range []string{".rbenv/versions/3.2.2", ".rbenv/versions/3.3.0", ".goenv/versions/1.21.0", ".goenv/versions/1.22.0"} {
		write(t, filepath.Join(home, v, "bin/x"), 10)
	}
	writeText(t, filepath.Join(home, ".rbenv/version"), "3.3.0\n")
	// goenv has no version file: unknown selection, nothing offered.

	got := labels(envVersions(context.Background(), home))
	want := []string{"Ruby 3.2.2 (rbenv)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestGoSDKs(t *testing.T) {
	noTools(t)
	home := t.TempDir()
	sdk := filepath.Join(home, "sdk")
	for _, v := range []string{"go1.21.13", "go1.22.6", "go1.23.0"} {
		write(t, filepath.Join(sdk, v, "bin/go"), 10)
	}
	write(t, filepath.Join(sdk, "gotip/bin/go"), 10) // not a release: left alone
	gopath := filepath.Join(home, "go")
	write(t, filepath.Join(gopath, "bin/go1.21.13"), 10)

	vals := goEnvValues()
	saved := map[string]string{}
	for k, v := range vals {
		saved[k] = v
	}
	vals["GOROOT"] = filepath.Join(sdk, "go1.22.6")
	vals["GOPATH"] = gopath
	t.Cleanup(func() {
		for k := range vals {
			delete(vals, k)
		}
		for k, v := range saved {
			vals[k] = v
		}
	})

	items := goSDKs(context.Background(), home)
	got := labels(items)
	want := []string{"Go 1.21.13 (golang.org/dl)", "Go 1.23.0 (golang.org/dl)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	sort.Slice(items, func(a, b int) bool { return items[a].Label < items[b].Label })
	if err := items[0].Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(sdk, "go1.21.13")) || exists(filepath.Join(gopath, "bin/go1.21.13")) {
		t.Error("go1.21.13 or its wrapper was not removed")
	}
}

func TestReadToolVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".tool-versions")
	writeText(t, path, "nodejs 20.1.0\n\n# python 3.9\npython 3.12.4 system # comment\n")
	got := readToolVersions(path)
	want := map[string][]string{"nodejs": {"20.1.0"}, "python": {"3.12.4", "system"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}
