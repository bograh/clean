package ui

import (
	"errors"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestHeaderVersionAndUpdateBanner(t *testing.T) {
	m := New(Config{Version: "0.1.6"})
	m.phase = phaseBrowse
	if h := m.header(); !strings.Contains(h, "v0.1.6") {
		t.Fatalf("header %q lacks version", h)
	}
	if b := m.updateBanner(); b != "" {
		t.Fatalf("banner without update = %q", b)
	}
	m.Update(updateCheckMsg{tag: "v0.1.7"})
	b := m.updateBanner()
	if !strings.Contains(b, "v0.1.7 is available") || !strings.Contains(b, "u") {
		t.Fatalf("banner = %q", b)
	}
	m.phase = phaseConfirm // u means nothing here
	if strings.Contains(m.updateBanner(), "Press") {
		t.Fatal("offered u on the confirm screen")
	}
	m.width = 20
	if w := lipgloss.Width(m.updateBanner()); w > 20 {
		t.Fatalf("banner is %d wide in a 20-column terminal", w)
	}
	m.width = 80
	m.Update(updateDoneMsg{})
	if b := m.updateBanner(); !strings.Contains(b, "Restart clean") || m.updateTag != "" {
		t.Fatalf("after update banner = %q", b)
	}
	if lines := strings.Count(m.View().Content, "\n"); lines < 2 {
		t.Fatal("view lost the header/banner lines")
	}
}

func TestUpdateCheckLineWhileScanning(t *testing.T) {
	m := New(Config{Version: "0.1.6", CheckUpdates: true})
	if m.checkUpdate() == nil || !strings.Contains(m.updateCheckLine(), "checking") {
		t.Fatalf("no check line while checking: %q", m.updateCheckLine())
	}
	m.Update(updateCheckMsg{})
	if !strings.Contains(m.updateCheckLine(), "latest version") {
		t.Fatalf("up to date line = %q", m.updateCheckLine())
	}
	m.Update(updateCheckMsg{tag: "v0.1.8"})
	if !strings.Contains(m.updateCheckLine(), "v0.1.8 is available") {
		t.Fatalf("available line = %q", m.updateCheckLine())
	}
	m.width = 30
	m.Update(updateCheckMsg{err: errors.New(strings.Repeat("dial tcp: no route ", 10))})
	if l := m.updateCheckLine(); !strings.Contains(l, "couldn't check") || lipgloss.Width(l) > 30 {
		t.Fatalf("error line = %q", l)
	}

	dev := New(Config{Version: "dev", CheckUpdates: true})
	if dev.checkUpdate() != nil || dev.updateCheckLine() != "" {
		t.Fatal("dev build checked for updates")
	}
}
