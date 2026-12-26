package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bograh/clean/internal/scan"
	"github.com/bograh/clean/internal/update"
)

var (
	accent   = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	bold     = lipgloss.NewStyle().Bold(true)
	dim      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	good     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	bad      = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	title    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("6")).Padding(0, 1)
	cursorSt = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	sizeSt   = lipgloss.NewStyle().Bold(true)
)

// Lines used by the header (2) and footer (status + help + blank = 3).
const chrome = 5

func (m *Model) listHeight() int {
	h := m.height - chrome
	if m.wslHint() != "" {
		h-- // the WSL line under the status bar
	}
	return max(3, h)
}

func (m *Model) View() tea.View {
	var body string
	switch m.phase {
	case phaseScanning:
		body = m.viewScanning()
	case phaseBrowse:
		body = m.viewBrowse()
	case phaseConfirm:
		body = m.viewConfirm()
	case phaseDeleting:
		body = m.viewDeleting()
	case phaseDone:
		body = m.viewDone()
	case phaseWSL:
		body = m.viewWSL()
	case phaseDockerVM:
		body = m.viewDockerVM()
	}
	v := tea.NewView(m.header() + "\n" + m.updateBanner() + "\n" + body)
	v.AltScreen = true
	v.WindowTitle = "clean"
	return v
}

func (m *Model) header() string {
	left := title.Render("clean")
	if v := m.cfg.Version; v != "" {
		if update.IsRelease(v) && !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		left += " " + accent.Render(v)
	}
	left += " " + dim.Render(m.cfg.Sys.String())
	if m.cfg.DryRun {
		left += " " + warn.Render("[dry run]")
	}
	roots := make([]string, len(m.cfg.Opts.Roots))
	for i, r := range m.cfg.Opts.Roots {
		roots[i] = tildify(r)
	}
	right := "scanning " + strings.Join(roots, ", ")
	if len(m.spaceNow) > 0 {
		right += " · " + scan.HumanSize(totalFree(m.spaceNow)) + " free"
	}
	right = dim.Render(right)
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

// updateBanner is the line under the header: an update offer or its outcome.
func (m *Model) updateBanner() string {
	var s string
	switch {
	case m.updating:
		s = " " + m.spinner.View() + " Updating to " + m.updateTag + "…"
	case m.updateNote != "" && m.updateErr:
		s = " " + bad.Render("✗ "+m.updateNote)
	case m.updateNote != "":
		s = " " + good.Render("✓ "+m.updateNote)
	case m.updateTag != "":
		s = " " + warn.Render("↑ clean "+m.updateTag+" is available.")
		if m.updateKeyActive() {
			s += " Press " + bold.Render("u") + " to update."
		}
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(s) // one line, so the layout below doesn't move
}

// updateCheckLine shows the update check in the scanning list, like a scanner.
func (m *Model) updateCheckLine() string {
	switch {
	case m.updateChecking:
		return fmt.Sprintf(" %s updates %s", m.spinner.View(), dim.Render("checking GitHub for a newer release"))
	case !m.updateChecked:
		return ""
	case m.updateCheckErr != nil:
		line := fmt.Sprintf(" %s updates %s", dim.Render("–"), dim.Render("couldn't check: "+m.updateCheckErr.Error()))
		return lipgloss.NewStyle().MaxWidth(m.width).Render(line) // network errors are long
	case m.updateTag != "":
		return fmt.Sprintf(" %s updates %s", warn.Render("↑"), warn.Render(m.updateTag+" is available · press u to update"))
	default:
		return fmt.Sprintf(" %s updates %s", good.Render("✓"), dim.Render("you have the latest version"))
	}
}

func (m *Model) viewScanning() string {
	var b strings.Builder
	for _, s := range m.states {
		switch {
		case !s.done:
			fmt.Fprintf(&b, " %s %s", m.spinner.View(), s.name)
			if s.name == "projects" {
				b.WriteString(dim.Render(fmt.Sprintf("  %d dirs · %d found · %d measured",
					m.progress.DirsVisited.Load(), m.progress.Found.Load(), m.progress.Measured.Load())))
			}
		case scan.IsSkipped(s.err):
			fmt.Fprintf(&b, " %s %s %s", dim.Render("–"), s.name, dim.Render("skipped: "+s.err.Error()))
		case s.err != nil:
			fmt.Fprintf(&b, " %s %s %s", bad.Render("✗"), s.name, bad.Render(s.err.Error()))
		default:
			fmt.Fprintf(&b, " %s %s %s", good.Render("✓"), s.name,
				dim.Render(fmt.Sprintf("%d items · %s", s.count, s.took.Round(100*time.Millisecond))))
		}
		b.WriteString("\n")
	}
	if line := m.updateCheckLine(); line != "" {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" + dim.Render(" elapsed "+time.Since(m.started).Round(time.Second).String()+" · q quit"))
	return b.String()
}

func (m *Model) viewBrowse() string {
	rs := m.rows()
	var b strings.Builder

	if len(rs) == 0 {
		b.WriteString(good.Render(" Nothing to clean. ✨") + "\n")
		b.WriteString(m.scanNotes())
		b.WriteString("\n" + dim.Render(" r rescan · q quit"))
		return b.String()
	}

	h := m.listHeight()
	end := min(len(rs), m.offset+h)
	for i := m.offset; i < end; i++ {
		b.WriteString(m.renderRow(rs[i], i == m.cursor))
		b.WriteString("\n")
	}
	for i := end - m.offset; i < h; i++ {
		b.WriteString("\n")
	}

	n, size := m.selection()
	var total int64
	for _, g := range m.groups {
		total += g.size()
	}
	status := fmt.Sprintf(" %s selected of %s reclaimable", sizeSt.Render(scan.HumanSize(size)), scan.HumanSize(total))
	if n > 0 {
		status += dim.Render(fmt.Sprintf(" (%d items)", n))
	}
	if notes := m.inlineNotes(); notes != "" {
		status += "  " + notes
	}
	if len(rs) > h {
		status += dim.Render(fmt.Sprintf("  %d/%d", m.cursor+1, len(rs)))
	}
	b.WriteString(status + "\n")
	if hint := m.wslHint(); hint != "" {
		b.WriteString(hint + "\n")
	}
	b.WriteString(dim.Render(" ↑↓ move · space select · →← expand · e expand all · a all in group · n none · enter clean · r rescan · q quit"))
	return b.String()
}

func (m *Model) renderRow(r row, active bool) string {
	g := m.groups[r.group]
	pointer := "  "
	if active {
		pointer = cursorSt.Render("❯ ")
	}

	if r.entry < 0 {
		sel := g.selectedCount()
		box := "[ ]"
		switch {
		case sel == len(g.entries):
			box = accent.Render("[x]")
		case sel > 0:
			box = accent.Render("[-]")
		}
		arrow := "▸"
		if g.expanded {
			arrow = "▾"
		}
		name := g.info.Title
		if g.info.Risky {
			name += " !"
		}
		padded := fmt.Sprintf("%-36s", name)
		if g.info.Risky {
			padded = bold.Render(strings.TrimSuffix(strings.TrimRight(padded, " "), " !")) + warn.Render(" !") +
				strings.Repeat(" ", len(padded)-len(name))
		} else {
			padded = bold.Render(padded)
		}
		unit := "items"
		if len(g.entries) == 1 {
			unit = "item"
		}
		count := dim.Render(fmt.Sprintf("%4d %-5s", len(g.entries), unit))
		right := sizeSt.Render(fmt.Sprintf("%9s", scan.HumanSize(g.size())))
		left := fmt.Sprintf("%s%s %s %s %s", pointer, arrow, box, padded, count)
		if active && !g.expanded {
			if avail := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 4; avail > 10 {
				left += dim.Render("  " + truncRight(g.info.Desc, avail))
			}
		}
		return m.justify(left, right)
	}

	e := g.entries[r.entry]
	box := "[ ]"
	if e.selected {
		box = accent.Render("[x]")
	}
	right := fmt.Sprintf("%9s", scan.HumanSize(e.item.Size))
	meta := ""
	if age := scan.HumanAge(e.item.ModTime); age != "" {
		meta = fmt.Sprintf("%4s", age)
	}
	rightW := len(right) + 2 + len(meta)
	prefix := fmt.Sprintf("%s    %s ", pointer, box)
	avail := m.width - lipgloss.Width(prefix) - rightW - 2
	label := tildify(e.item.Label)
	detail := e.item.Detail
	if strings.HasPrefix(detail, "/") || strings.Contains(detail, string(filepath.Separator)) {
		detail = tildify(detail)
	}
	text := truncLeft(label, avail)
	if detail != "" && lipgloss.Width(text)+3 < avail {
		text += dim.Render("  " + truncRight(detail, avail-lipgloss.Width(text)-2))
	}
	if active {
		text = bold.Render(text)
	}
	return m.justify(prefix+text, dim.Render(meta)+"  "+right)
}

// justify pads between left and right so right is flush with the edge.
func (m *Model) justify(left, right string) string {
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 1
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) inlineNotes() string {
	var parts []string
	for _, s := range m.states {
		if s.err != nil && !scan.IsSkipped(s.err) {
			parts = append(parts, bad.Render(s.name+" failed"))
		} else if s.err != nil {
			parts = append(parts, dim.Render(s.name+": "+s.err.Error()))
		}
	}
	return strings.Join(parts, dim.Render(" · "))
}

func (m *Model) scanNotes() string {
	var b strings.Builder
	for _, s := range m.states {
		if s.err != nil {
			fmt.Fprintf(&b, " %s\n", dim.Render(s.name+": "+s.err.Error()))
		}
	}
	return b.String()
}

func (m *Model) viewConfirm() string {
	n, size := m.selection()
	var b strings.Builder
	verb := "Delete"
	if m.cfg.DryRun {
		verb = "Simulate deleting"
	}
	fmt.Fprintf(&b, " %s %s items, freeing about %s?\n\n", verb, bold.Render(fmt.Sprint(n)), sizeSt.Render(scan.HumanSize(size)))

	var warnings []string
	for _, g := range m.groups {
		cnt, sz := 0, int64(0)
		for _, e := range g.entries {
			if e.selected {
				cnt++
				sz += max(0, e.item.Size)
				if e.item.Warning != "" {
					warnings = append(warnings, e.item.Warning)
				}
			}
		}
		if cnt > 0 {
			fmt.Fprintf(&b, "   %-36s %4d  %9s\n", g.info.Title, cnt, scan.HumanSize(sz))
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\n")
		limit := max(1, m.height-chrome-len(m.groups)-8)
		for i, w := range warnings {
			if i == limit {
				fmt.Fprintf(&b, "   %s\n", warn.Render(fmt.Sprintf("…and %d more", len(warnings)-limit)))
				break
			}
			fmt.Fprintf(&b, "   %s %s\n", warn.Render("!"), w)
		}
	}
	var cmds []string
	for _, e := range m.selectedEntries() {
		if e.item.Sudo != "" {
			cmds = append(cmds, e.item.Sudo)
		}
	}
	if len(cmds) > 0 {
		b.WriteString("\n   " + bold.Render("Runs as root:") + "\n")
		limit := max(1, m.height-chrome-len(m.groups)-len(warnings)-12)
		for i, c := range cmds {
			if i == limit {
				fmt.Fprintf(&b, "     %s\n", dim.Render(fmt.Sprintf("…and %d more", len(cmds)-limit)))
				break
			}
			fmt.Fprintf(&b, "     %s\n", dim.Render(c))
		}
		if m.sudoSelected() > 0 && !m.cfg.DryRun {
			b.WriteString("   " + dim.Render("sudo may ask for your password first.") + "\n")
		}
	}
	if m.sudoNote != "" {
		fmt.Fprintf(&b, "\n   %s %s\n", warn.Render("!"), m.sudoNote)
	}
	b.WriteString("\n " + bold.Render("y") + " confirm · " + bold.Render("n") + " go back")
	return b.String()
}

func (m *Model) viewDeleting() string {
	w := min(40, max(10, m.width-30))
	filled := 0
	if m.delTotal > 0 {
		filled = w * m.delDone / m.delTotal
	}
	bar := accent.Render(strings.Repeat("█", filled)) + dim.Render(strings.Repeat("░", w-filled))
	return fmt.Sprintf(" %s Cleaning %s %d/%d  %s freed\n", m.spinner.View(), bar, m.delDone, m.delTotal, scan.HumanSize(m.freed))
}

func (m *Model) viewDone() string {
	var b strings.Builder
	ok := m.delTotal - len(m.failures)
	verb := "Freed"
	if m.cfg.DryRun {
		verb = "Would free"
	}
	fmt.Fprintf(&b, " %s %s %s across %d items.\n", good.Render("✓"), verb, sizeSt.Render(scan.HumanSize(m.freed)), ok)
	if len(m.spaceBefore) > 0 && len(m.spaceAfter) > 0 && !m.cfg.DryRun {
		before, after := totalFree(m.spaceBefore), totalFree(m.spaceAfter)
		fmt.Fprintf(&b, "   %s\n", dim.Render(fmt.Sprintf("Free space: %s → %s (%+.1f GB measured)",
			scan.HumanSize(before), scan.HumanSize(after), float64(after-before)/1e9)))
	}
	if m.wslWorthReclaiming() {
		d := m.wslDisk
		note := fmt.Sprintf("Windows doesn't get this space back yet: the WSL disk file is still %s while Linux uses %s.",
			scan.HumanSize(d.FileSize), scan.HumanSize(d.LinuxUsed))
		if d.Sparse {
			note = fmt.Sprintf("The WSL disk file (%s) shrinks as WSL releases space; Linux uses %s.", scan.HumanSize(d.FileSize), scan.HumanSize(d.LinuxUsed))
		}
		b.WriteString("\n" + indent(warn.Width(max(30, m.width-4)).Render(note), " ") + "\n")
		b.WriteString(" Press " + bold.Render("w") + " to give " + sizeSt.Render(scan.HumanSize(d.Reclaimable())) + " back to Windows.\n")
	}
	b.WriteString(m.dockerDoneNote())
	if len(m.failures) > 0 {
		fmt.Fprintf(&b, "\n %s\n", bad.Render(fmt.Sprintf("%d failed:", len(m.failures))))
		limit := max(1, (m.height-chrome-6)/2) // two lines per failure
		for i, f := range m.failures {
			if i == limit {
				fmt.Fprintf(&b, "   …and %d more\n", len(m.failures)-limit)
				break
			}
			reason := dim.Width(max(20, m.width-6)).Render(f.err.Error()) // wrap, don't cut
			fmt.Fprintf(&b, "   %s\n%s\n", truncLeft(tildify(f.label), m.width-4), indent(reason, "     "))
		}
	}
	help := " any key back to list · r rescan · q quit"
	if m.wslWorthReclaiming() {
		help = " w reclaim WSL disk ·" + help
	}
	if m.dockerWorthReclaiming() {
		help = " v Docker Desktop disk ·" + help
	}
	b.WriteString("\n" + dim.Render(help))
	return b.String()
}

var home, _ = os.UserHomeDir()

func tildify(p string) string {
	if home != "" && strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// indent prefixes every line of s.
func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

// truncLeft keeps the end of s (the most specific part of a path).
func truncLeft(s string, w int) string {
	if w <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return "…" + string(r[len(r)-w+1:])
}

func truncRight(s string, w int) string {
	if w <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}
