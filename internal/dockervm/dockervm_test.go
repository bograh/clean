package dockervm

import (
	"strings"
	"testing"
)

func TestSumDF(t *testing.T) {
	out := `{"Type":"Images","Size":"2.5GB"}
{"Type":"Containers","Size":"10MB"}
{"Type":"Local Volumes","Size":"0B"}
{"Type":"Build Cache","Size":"1GB"}`
	if got := sumDF(out); got != 3_510_000_000 {
		t.Errorf("got %d", got)
	}
}

func TestReclaimable(t *testing.T) {
	if r := (Disk{FileSize: 100, Used: 30}).Reclaimable(); r != 70 {
		t.Errorf("got %d", r)
	}
	if r := (Disk{FileSize: 30, Used: 100}).Reclaimable(); r != 0 {
		t.Errorf("got %d, want 0", r)
	}
}

func TestCompactCommandsWindows(t *testing.T) {
	_, cmds := CompactCommands(Disk{Windows: true, Path: `C:\Users\o'b\AppData\Local\Docker\wsl\disk\docker_data.vhdx`})
	last := cmds[len(cmds)-1]
	want := `'select vdisk file="C:\Users\o''b\AppData\Local\Docker\wsl\disk\docker_data.vhdx"','attach vdisk readonly','compact vdisk','detach vdisk' | diskpart`
	if last != want {
		t.Errorf("got  %s\nwant %s", last, want)
	}
	if !strings.Contains(cmds[1], "wsl --shutdown") {
		t.Errorf("missing shutdown: %q", cmds)
	}
}

func TestCandidates(t *testing.T) {
	if c := unixCandidates("darwin", "/Users/a"); !strings.HasSuffix(c[0], "vms/0/data/Docker.raw") || !strings.Contains(c[0], "com.docker.docker") {
		t.Errorf("darwin: %q", c)
	}
	if c := windowsCandidates(""); c != nil {
		t.Errorf("empty LOCALAPPDATA: %q", c)
	}
}
