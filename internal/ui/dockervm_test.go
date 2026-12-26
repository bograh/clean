package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bograh/clean/internal/dockervm"
	"github.com/bograh/clean/internal/scan"
)

func TestDockerVMAfterDelete(t *testing.T) {
	m := New(Config{})
	e := &entry{item: scan.Item{Category: scan.CatDockerImages, Label: "img", Size: 1}, selected: true}
	m.groups = []*group{{entries: []*entry{e}}}
	m.phase, m.delTotal = phaseDeleting, 1
	m.Update(deleteDoneMsg{e: e})
	if !m.deletedDocker || m.phase != phaseDone || !m.dockerLoading {
		t.Fatalf("deletedDocker=%v phase=%v loading=%v", m.deletedDocker, m.phase, m.dockerLoading)
	}
	m.Update(dockerVMMsg{disk: dockervm.Disk{Path: "/x/Docker.raw", FileSize: 20e9, Used: 5e9}})
	if v := m.viewDone(); !strings.Contains(v, "Docker Desktop's disk file is still 20.0 GB") {
		t.Fatalf("done view lacks the Docker note:\n%s", v)
	}
	m.Update(keyPress("v"))
	if m.phase != phaseDockerVM || !strings.Contains(m.viewDockerVM(), "fstrim") {
		t.Fatalf("phase=%v view:\n%s", m.phase, m.viewDockerVM())
	}
	m.Update(keyPress("esc"))
	if m.phase != phaseDone {
		t.Fatalf("esc went to %v", m.phase)
	}
}

func keyPress(s string) tea.KeyPressMsg {
	switch s {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}
