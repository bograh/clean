package scan

import (
	"os"
	"reflect"
	"testing"
)

func TestDisabledSnaps(t *testing.T) {
	out := `Name    Version   Rev    Tracking       Publisher    Notes
core22  20261022  3129   latest/stable  canonical**  base,disabled
core22  20261106  3177   latest/stable  canonical**  base
go      1.27.4    11411  latest/stable  canonical**  disabled,classic
go      1.27.5    11438  latest/stable  canonical**  classic
snapd   2.77.1    28254  latest/stable  canonical**  snapd,disabled
mytool  0.1       x1     -              me           disabled
lxd     5.21      29351  5.21/stable    canonical**  -`
	got := disabledSnaps(out)
	want := []snapRev{
		{"core22", "20261022", "3129"},
		{"go", "1.27.4", "11411"},
		{"snapd", "2.77.1", "28254"},
		{"mytool", "0.1", "x1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestIsArchivedJournal(t *testing.T) {
	for name, want := range map[string]bool{
		"system.journal":    false, // active
		"user-1000.journal": false,
		"system@000662b881287b6c-34fbc736b86e6f72.journal~":                        true,
		"system@6c1f0e1b2a4d4f0e9c3f1a2b3c4d5e6f-0000000000000001-0005e1.journal":  true,
		"user-1000@6c1f0e1b2a4d4f0e9c3f1a2b3c4d5e6f-00000000000001-0005e1.journal": true,
		"system@x.journal.tmp": false,
	} {
		if isArchivedJournal(name) != want {
			t.Errorf("%s: got %v", name, !want)
		}
	}
}

func TestSudoCmdString(t *testing.T) {
	got := sudoCmd{"snap", "remove", "go", "--revision=1"}.String()
	want := "sudo snap remove go --revision=1"
	if os.Geteuid() == 0 {
		want = "snap remove go --revision=1"
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
