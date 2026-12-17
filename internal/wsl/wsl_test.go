package wsl

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestReclaimCommands(t *testing.T) {
	got := strings.Join(ReclaimCommands(Disk{Distro: "Ubuntu"}), "; ")
	want := "wsl --shutdown; wsl --manage 'Ubuntu' --set-sparse true; wsl --manage 'Ubuntu' --compact"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// Already sparse: no need to set it again.
	if got := ReclaimCommands(Disk{Distro: "it's", Sparse: true}); len(got) != 2 || got[1] != "wsl --manage 'it''s' --compact" {
		t.Errorf("sparse: %q", got)
	}
}

func TestReclaimable(t *testing.T) {
	if r := (Disk{FileSize: 100, LinuxUsed: 30}).Reclaimable(); r != 70 {
		t.Errorf("got %d", r)
	}
	if r := (Disk{FileSize: 30, LinuxUsed: 100}).Reclaimable(); r != 0 {
		t.Errorf("got %d, want 0", r)
	}
}

// TestInspectLive runs against the real distro when inside WSL.
func TestInspectLive(t *testing.T) {
	if !Available() || os.Getenv("CLEAN_LIVE") == "" {
		t.Skip("set CLEAN_LIVE=1 inside WSL")
	}
	d, err := Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v reclaimable=%d", d, d.Reclaimable())
	if d.FileSize <= 0 || d.LinuxUsed <= 0 || !strings.HasSuffix(strings.ToLower(d.VHDXPath), ".vhdx") {
		t.Errorf("implausible: %+v", d)
	}
}

// TestLaunchWindowLive opens (and immediately closes) a real PowerShell
// window running a harmless script, proving the detached launch works.
func TestLaunchWindowLive(t *testing.T) {
	if !Available() || os.Getenv("CLEAN_LIVE") == "" {
		t.Skip("set CLEAN_LIVE=1 inside WSL")
	}
	out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", "[IO.Path]::GetTempPath()").Output()
	if err != nil {
		t.Fatal(err)
	}
	winTmp := strings.TrimSpace(string(out))
	marker := winTmp + "clean-launch-test.txt"
	script := "Set-Content -LiteralPath " + psQuote(marker) + " -Value 'ok: héllo'"
	if err := launchWindow(context.Background(), script, false); err != nil {
		t.Fatal(err)
	}
	linuxMarker, _ := exec.Command("wslpath", marker).Output()
	path := strings.TrimSpace(string(linuxMarker))
	defer os.Remove(path)
	for range 50 {
		if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "ok") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("window script did not run")
}

// TestReclaimScriptParses checks the generated script with PowerShell's own
// parser, without running it.
func TestReclaimScriptParses(t *testing.T) {
	if !Available() || os.Getenv("CLEAN_LIVE") == "" {
		t.Skip("set CLEAN_LIVE=1 inside WSL")
	}
	d := Disk{Distro: "Ubuntu's", VHDXPath: `C:\Users\a b\ext4.vhdx`}
	check := "$e = $null; [void][System.Management.Automation.Language.Parser]::ParseInput(" +
		"[Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('" + encodePS(reclaimScript(d)) + "')), [ref]$null, [ref]$e); " +
		"if ($e) { $e | ForEach-Object { $_.Message }; exit 1 } else { 'parsed' }"
	out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", check).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "parsed") {
		t.Fatalf("script does not parse: %v\n%s\n---\n%s", err, out, reclaimScript(d))
	}
}
