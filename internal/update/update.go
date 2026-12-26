// Package update checks GitHub for a newer release of clean and replaces the
// running binary with it.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const repo = "bograh/clean"

// baseURL is the GitHub site; tests point it at a local server.
var baseURL = "https://github.com"

// CheckInterval is how long a check result is reused before asking GitHub again.
const CheckInterval = 24 * time.Hour

var client = &http.Client{
	Timeout: 60 * time.Second,
	// /releases/latest redirects to /releases/tag/<version>: read the
	// redirect instead of following it, like install.sh (no API token needed).
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if strings.HasSuffix(via[0].URL.Path, "/releases/latest") {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// Disabled reports whether update checks are turned off through the
// environment (CLEAN_NO_UPDATE_CHECK set to anything but "" or "0").
func Disabled() bool {
	v := os.Getenv("CLEAN_NO_UPDATE_CHECK")
	return v != "" && v != "0"
}

// Latest asks GitHub for the tag of the latest release, e.g. "v0.2.0".
func Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, baseURL+"/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" {
		return "", fmt.Errorf("no release found (HTTP %d)", resp.StatusCode)
	}
	tag := loc[strings.LastIndex(loc, "/")+1:]
	if _, ok := parse(tag); !ok {
		return "", fmt.Errorf("unexpected release tag %q", tag)
	}
	return tag, nil
}

type cache struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
}

func cachePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "clean", "update.json"), nil
}

// Check returns the latest release when it is newer than current, or "" when
// current is up to date or isn't a release build. GitHub is asked at most
// once per CheckInterval; in between the last answer is reused.
func Check(ctx context.Context, current string) (string, error) {
	if !IsRelease(current) {
		return "", nil
	}
	latest := ""
	path, perr := cachePath()
	if perr == nil {
		if data, err := os.ReadFile(path); err == nil {
			var c cache
			if json.Unmarshal(data, &c) == nil && time.Since(c.Checked) < CheckInterval && c.Checked.Before(time.Now().Add(time.Minute)) {
				latest = c.Latest
			}
		}
	}
	if latest == "" {
		var err error
		if latest, err = Latest(ctx); err != nil {
			return "", err
		}
		if perr == nil {
			if data, err := json.Marshal(cache{Checked: time.Now(), Latest: latest}); err == nil {
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				_ = os.WriteFile(path, data, 0o644)
			}
		}
	}
	if Newer(latest, current) {
		return latest, nil
	}
	return "", nil
}

// IsRelease reports whether v is a plain release version such as "0.1.6" or
// "v0.1.6" (not "dev", a pre-release or a Go pseudo-version).
func IsRelease(v string) bool {
	_, ok := parse(v)
	return ok
}

// Newer reports whether release version a is newer than b.
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Apply downloads release tag for this OS and CPU, verifies it against the
// release's checksums.txt and replaces the running executable with it.
func Apply(ctx context.Context, tag string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	return apply(ctx, tag, exe, runtime.GOOS, runtime.GOARCH)
}

func apply(ctx context.Context, tag, exe, goos, goarch string) error {
	if _, ok := parse(tag); !ok {
		return fmt.Errorf("bad version %q", tag)
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	ext, bin := "tar.gz", "clean"
	if goos == "windows" {
		ext, bin = "zip", "clean.exe"
	}
	archive := fmt.Sprintf("clean_%s_%s_%s.%s", strings.TrimPrefix(tag, "v"), goos, goarch, ext)
	base := baseURL + "/" + repo + "/releases/download/" + tag + "/"

	sums, err := fetch(ctx, base+"checksums.txt")
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == archive {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("no %s build in release %s", archive, tag)
	}
	data, err := fetch(ctx, base+archive)
	if err != nil {
		return fmt.Errorf("download %s: %w", archive, err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("checksum mismatch for %s", archive)
	}

	var newBin []byte
	if ext == "zip" {
		newBin, err = fromZip(data, bin)
	} else {
		newBin, err = fromTarGz(data, bin)
	}
	if err != nil {
		return err
	}
	return replace(exe, newBin)
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 200<<20))
}

func fromTarGz(data []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == name {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("%s not found in archive", name)
}

func fromZip(data []byte, name string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == name && !f.FileInfo().IsDir() {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("%s not found in archive", name)
}

// replace swaps exe for a new binary. The new file is written next to exe
// and renamed over it, so a failure leaves the old binary intact. Windows
// can't overwrite a running .exe but can rename it, so there the old one is
// moved aside to exe.old first (removed by Cleanup on the next run).
func replace(exe string, bin []byte) error {
	dir := filepath.Dir(exe)
	mode := os.FileMode(0o755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm() | 0o111
	}
	tmp, err := os.CreateTemp(dir, ".clean-update-*")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("%s isn't writable; rerun the install script (with sudo if needed) to update", dir)
		}
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		old := exe + ".old"
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), exe); err != nil {
			_ = os.Rename(old, exe)
			return err
		}
		return nil
	}
	return os.Rename(tmp.Name(), exe)
}

// Cleanup removes the binary a previous Windows update moved aside.
func Cleanup() {
	if runtime.GOOS != "windows" {
		return
	}
	if exe, err := os.Executable(); err == nil {
		_ = os.Remove(exe + ".old")
	}
}
