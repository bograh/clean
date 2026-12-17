package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bograh/clean/internal/disk"
	"github.com/bograh/clean/internal/scan"
	"github.com/bograh/clean/internal/wsl"
)

// fsSpace is the free space of one filesystem clean deletes from.
type fsSpace struct {
	path  string // a directory on it, for display
	space disk.Space
}

// measureSpace reports free space on each distinct filesystem holding the
// home directory or a scan root.
func (m *Model) measureSpace() []fsSpace {
	paths := []string{}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, home)
	}
	paths = append(paths, m.cfg.Opts.Roots...)
	seen := map[string]bool{}
	var out []fsSpace
	for _, p := range paths {
		id := disk.FilesystemID(p)
		if seen[id] {
			continue
		}
		seen[id] = true
		if sp, err := disk.SpaceOf(p); err == nil {
			out = append(out, fsSpace{path: p, space: sp})
		}
	}
	return out
}

func totalFree(spaces []fsSpace) int64 {
	var n int64
	for _, s := range spaces {
		n += int64(s.space.Free)
	}
	return n
}

// --- WSL -------------------------------------------------------------------

type (
	wslMsg struct {
		disk wsl.Disk
		err  error
	}
	wslActionMsg struct {
		note string
		err  error
	}
)

func (m *Model) inspectWSL() tea.Cmd {
	if !wsl.Available() {
		return nil
	}
	m.wslLoading = true
	ctx := m.ctx
	return func() tea.Msg {
		d, err := wsl.Inspect(ctx)
		return wslMsg{disk: d, err: err}
	}
}

// wslWorthReclaiming reports whether the WSL disk file holds enough unused
// space to be worth mentioning.
func (m *Model) wslWorthReclaiming() bool {
	return m.wslDisk != nil && m.wslDisk.Reclaimable() >= 1e9
}

func (m *Model) openWSL() tea.Cmd {
	m.wslReturn = m.phase
	m.wslNote, m.wslNoteErr = "", false
	m.phase = phaseWSL
	if m.wslDisk == nil && !m.wslLoading {
		return m.inspectWSL() // the first attempt failed or never ran
	}
	return nil
}

func (m *Model) wslKey(key string) (tea.Model, tea.Cmd) {
	if m.wslDisk == nil {
		switch key {
		case "esc", "q":
			m.phase = m.wslReturn
		case "r":
			return m, m.inspectWSL()
		}
		return m, nil
	}
	d := *m.wslDisk
	ctx := m.ctx
	switch key {
	case "esc", "q":
		m.phase = m.wslReturn
	case "o":
		m.wslNote = "Opening a PowerShell window…"
		return m, func() tea.Msg {
			if err := wsl.OpenReclaimWindow(ctx, d); err != nil {
				return wslActionMsg{err: err}
			}
			return wslActionMsg{note: "Opened a PowerShell window. Save your work in WSL, then press Enter in that window."}
		}
	case "c":
		return m, func() tea.Msg {
			text := strings.Join(wsl.ReclaimCommands(d), "\r\n") + "\r\n"
			if err := wsl.CopyToClipboard(ctx, text); err != nil {
				return wslActionMsg{err: fmt.Errorf("copy to clipboard: %w", err)}
			}
			return wslActionMsg{note: "Copied. Paste into PowerShell on Windows (not in WSL)."}
		}
	case "t":
		if !d.Sparse {
			return m, nil
		}
		// sudo may prompt for a password, so hand it the terminal.
		cmd := exec.Command("sudo", "fstrim", "-v", "/")
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
			if err != nil {
				return wslActionMsg{err: fmt.Errorf("fstrim: %w", err)}
			}
			return wslActionMsg{note: "Trimmed. Windows gets the freed space back as WSL releases it."}
		})
	case "r":
		return m, m.inspectWSL()
	}
	return m, nil
}

func (m *Model) viewWSL() string {
	var b strings.Builder
	b.WriteString(" " + bold.Render("WSL disk") + "\n\n")
	if m.wslDisk == nil {
		switch {
		case m.wslLoading:
			b.WriteString(" " + m.spinner.View() + " Inspecting the WSL disk…\n")
		case m.wslErr != nil:
			b.WriteString(" " + bad.Render(m.wslErr.Error()) + "\n")
		}
		b.WriteString("\n" + dim.Render(" r retry · esc back"))
		return b.String()
	}
	d := *m.wslDisk
	// Pad before styling: colour codes would throw off %10s.
	row := func(label, value string, style lipgloss.Style, note string) {
		fmt.Fprintf(&b, "   %-26s %s  %s\n", label, style.Render(fmt.Sprintf("%10s", value)), dim.Render(note))
	}
	plain := lipgloss.NewStyle()
	row("Disk file on Windows", scan.HumanSize(d.FileSize), plain, truncLeft(d.VHDXPath, max(10, m.width-44)))
	row("Used by Linux ("+d.Distro+")", scan.HumanSize(d.LinuxUsed), plain, "")
	row("Unused space in the file", scan.HumanSize(d.Reclaimable()), sizeSt, "")
	if d.Sparse {
		row("Sparse", "on", good, "space is given back to Windows as Linux frees it")
	} else {
		row("Sparse", "off", warn, "the file only grows; deleting files in Linux frees nothing on Windows")
	}
	b.WriteString("\n")

	wrap := dim.Width(max(30, m.width-4))
	b.WriteString(indent(wrap.Render("Shrinking the file needs WSL shut down. That closes every WSL terminal, this one included, and stops running builds and containers. These commands run in PowerShell on Windows:"), " ") + "\n\n")
	for _, c := range wsl.ReclaimCommands(d) {
		b.WriteString("   " + accent.Render(c) + "\n")
	}
	b.WriteString("\n")

	if m.wslNote != "" {
		style := good
		if m.wslNoteErr {
			style = bad
		}
		b.WriteString(" " + style.Render(m.wslNote) + "\n\n")
	}
	help := " o open PowerShell window (asks before shutting down) · c copy commands"
	if d.Sparse {
		help += " · t trim now (sudo)"
	}
	help += " · r refresh · esc back"
	b.WriteString(dim.Render(help))
	return b.String()
}

// wslHint is a one-line nudge shown when the WSL disk holds unused space.
func (m *Model) wslHint() string {
	if !m.wslWorthReclaiming() {
		return ""
	}
	d := m.wslDisk
	return warn.Render(" WSL: ") + fmt.Sprintf("Windows sees a %s disk file, Linux uses %s. ", scan.HumanSize(d.FileSize), scan.HumanSize(d.LinuxUsed)) +
		bold.Render("w") + " to give " + sizeSt.Render(scan.HumanSize(d.Reclaimable())) + " back to Windows"
}
