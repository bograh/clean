package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bograh/clean/internal/dockervm"
	"github.com/bograh/clean/internal/scan"
)

// --- Docker Desktop VM disk ---------------------------------------------------

type (
	dockerVMMsg struct {
		disk dockervm.Disk
		err  error
	}
	dockerVMNoteMsg struct {
		note string
		err  error
	}
)

func isDocker(c scan.Category) bool {
	switch c {
	case scan.CatDockerImages, scan.CatDockerStopped, scan.CatDockerRunning, scan.CatDockerVolumes, scan.CatDockerBuildCch:
		return true
	}
	return false
}

func (m *Model) inspectDockerVM() tea.Cmd {
	m.dockerLoading = true
	ctx := m.ctx
	return func() tea.Msg {
		d, err := dockervm.Inspect(ctx)
		return dockerVMMsg{disk: d, err: err}
	}
}

// dockerWorthReclaiming reports whether Docker items were just deleted and
// Docker Desktop's disk file holds enough unused space to mention.
func (m *Model) dockerWorthReclaiming() bool {
	return m.deletedDocker && m.dockerDisk != nil && m.dockerDisk.Reclaimable() >= 1e9
}

func (m *Model) dockerKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.phase = phaseDone
	case "r":
		m.dockerNote = ""
		return m, m.inspectDockerVM()
	case "c":
		if m.dockerDisk == nil {
			return m, nil
		}
		_, cmds := dockervm.CompactCommands(*m.dockerDisk)
		sep := "\n"
		if m.dockerDisk.Windows {
			sep = "\r\n"
		}
		text, ctx := strings.Join(cmds, sep)+sep, m.ctx
		return m, func() tea.Msg {
			if err := dockervm.CopyToClipboard(ctx, text); err != nil {
				return dockerVMNoteMsg{err: fmt.Errorf("copy to clipboard: %w", err)}
			}
			return dockerVMNoteMsg{note: "Copied."}
		}
	}
	return m, nil
}

func (m *Model) viewDockerVM() string {
	var b strings.Builder
	b.WriteString(" " + bold.Render("Docker Desktop disk") + "\n\n")
	if m.dockerDisk == nil {
		switch {
		case m.dockerLoading:
			b.WriteString(" " + m.spinner.View() + " Inspecting the Docker Desktop disk…\n")
		case m.dockerErr != nil:
			b.WriteString(" " + bad.Render(m.dockerErr.Error()) + "\n")
		}
		b.WriteString("\n" + dim.Render(" r retry · esc back"))
		return b.String()
	}
	d := *m.dockerDisk
	row := func(label, value string, style lipgloss.Style, note string) {
		fmt.Fprintf(&b, "   %-26s %s  %s\n", label, style.Render(fmt.Sprintf("%10s", value)), dim.Render(note))
	}
	plain := lipgloss.NewStyle()
	row("Disk file on the host", scan.HumanSize(d.FileSize), plain, truncLeft(d.Path, max(10, m.width-44)))
	row("Used by Docker", scan.HumanSize(d.Used), plain, "images, containers, volumes, build cache")
	row("Unused space in the file", "~"+scan.HumanSize(d.Reclaimable()), sizeSt, "")
	b.WriteString("\n")

	wrap := dim.Width(max(30, m.width-4))
	where, cmds := dockervm.CompactCommands(d)
	explain := "Deleting images and volumes frees space inside Docker Desktop's VM, but the disk file keeps its size until the free space is trimmed."
	if d.Windows {
		explain = "Deleting images and volumes frees space inside Docker Desktop's VM, but docker_data.vhdx keeps its size until it is compacted. Docker Desktop has to be closed for this."
	}
	b.WriteString(indent(wrap.Render(explain+" Run these in "+where+":"), " ") + "\n\n")
	for _, c := range cmds {
		b.WriteString("   " + accent.Render(c) + "\n")
	}
	b.WriteString("\n")
	if m.dockerNote != "" {
		style := good
		if m.dockerNoteErr {
			style = bad
		}
		b.WriteString(" " + style.Render(m.dockerNote) + "\n\n")
	}
	b.WriteString(dim.Render(" c copy commands · r refresh · esc back"))
	return b.String()
}

// dockerDoneNote is shown on the done screen after Docker items were deleted.
func (m *Model) dockerDoneNote() string {
	if !m.dockerWorthReclaiming() {
		return ""
	}
	d := m.dockerDisk
	note := fmt.Sprintf("Docker Desktop's disk file is still %s while Docker uses %s.", scan.HumanSize(d.FileSize), scan.HumanSize(d.Used))
	return "\n" + indent(warn.Width(max(30, m.width-4)).Render(note), " ") + "\n" +
		" Press " + bold.Render("v") + " to see how to give ~" + sizeSt.Render(scan.HumanSize(d.Reclaimable())) + " back to the host.\n"
}
