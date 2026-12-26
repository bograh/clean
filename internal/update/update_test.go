package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.1.7", "0.1.6", true},
		{"v0.2.0", "v0.1.9", true},
		{"v1.0.0", "v0.99.99", true},
		{"v0.1.6", "0.1.6", false},
		{"v0.1.5", "v0.1.6", false},
		{"v0.1.7", "dev", false},
		{"v0.1.7", "v0.0.0-20261226-abcdef", false},
		{"v0.1.7-rc1", "v0.1.6", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func tarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("hi"))
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write(body)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func fakeGitHub(t *testing.T, archiveName string, archive []byte, sum string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/bograh/clean/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/bograh/clean/releases/tag/v0.1.7", http.StatusFound)
	})
	mux.HandleFunc("/bograh/clean/releases/tag/v0.1.7", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/bograh/clean/releases/download/v0.1.7/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  %s\n", sum, archiveName)
	})
	mux.HandleFunc("/bograh/clean/releases/download/v0.1.7/"+archiveName, func(w http.ResponseWriter, r *http.Request) {
		w.Write(archive)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := baseURL
	baseURL = srv.URL
	t.Cleanup(func() { baseURL = old })
}

func TestLatestAndCheck(t *testing.T) {
	fakeGitHub(t, "x", nil, "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	tag, err := Latest(context.Background())
	if err != nil || tag != "v0.1.7" {
		t.Fatalf("Latest() = %q, %v", tag, err)
	}
	if got, err := Check(context.Background(), "0.1.6"); err != nil || got != "v0.1.7" {
		t.Fatalf("Check(0.1.6) = %q, %v", got, err)
	}
	if got, _ := Check(context.Background(), "0.1.7"); got != "" {
		t.Fatalf("Check(0.1.7) = %q, want none", got)
	}
	if got, _ := Check(context.Background(), "dev"); got != "" {
		t.Fatalf("Check(dev) = %q, want none", got)
	}
}

func TestApply(t *testing.T) {
	name := "clean_0.1.7_linux_amd64.tar.gz"
	archive := tarGz(t, "clean", []byte("new binary"))
	sum := sha256.Sum256(archive)
	fakeGitHub(t, name, archive, hex.EncodeToString(sum[:]))

	exe := filepath.Join(t.TempDir(), "clean")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := apply(context.Background(), "v0.1.7", exe, "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "new binary" {
		t.Fatalf("exe = %q", got)
	}
}

func TestApplyChecksumMismatch(t *testing.T) {
	name := "clean_0.1.7_linux_amd64.tar.gz"
	fakeGitHub(t, name, tarGz(t, "clean", []byte("evil")), "00")

	exe := filepath.Join(t.TempDir(), "clean")
	os.WriteFile(exe, []byte("old binary"), 0o755)
	if err := apply(context.Background(), "v0.1.7", exe, "linux", "amd64"); err == nil {
		t.Fatal("want checksum error")
	}
	if got, _ := os.ReadFile(exe); string(got) != "old binary" {
		t.Fatalf("exe changed to %q", got)
	}
}
