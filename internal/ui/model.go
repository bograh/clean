// Package ui is the Bubble Tea interface for browsing and cleaning scan results.
package ui

import (
	"context"
	"fmt"
	"sort"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/bograh/clean/internal/dockervm"
	"github.com/bograh/clean/internal/scan"
	"github.com/bograh/clean/internal/sysinfo"
	"github.com/bograh/clean/internal/update"
	"github.com/bograh/clean/internal/wsl"
)

// Config is what the UI needs to run.
type Config struct {
	Sys    sysinfo.Info
	Opts   scan.Options
	DryRun bool

	Version      string // shown in the header
	CheckUpdates bool   // look for a newer release on GitHub
}

type phase int

const (
	phaseScanning phase = iota
	phaseBrowse
	phaseConfirm
	phaseDeleting
	phaseDone
	phaseWSL
	phaseDockerVM
)

type entry struct {
	item     scan.Item
	selected bool
}

type group struct {
	info     scan.CategoryInfo
	entries  []*entry
	expanded bool
}

func (g *group) size() int64 {
	var n int64
	for _, e := range g.entries {
		if e.item.Size > 0 {
			n += e.item.Size
		}
	}
	return n
}

func (g *group) selectedCount() int {
	n := 0
	for _, e := range g.entries {
		if e.selected {
			n++
		}
	}
	return n
}

// row is one visible line in the browser: a group header (entry == -1) or an entry.
type row struct{ group, entry int }

type scannerState struct {
	name  string
	done  bool
	err   error
	count int
	took  time.Duration
}

// Messages.
type (
	scanDoneMsg struct {
		index int
		items []scan.Item
		err   error
		took  time.Duration
	}
	deleteDoneMsg struct {
		e   *entry
		err error
	}
	sudoMsg struct{ err error }
)

// Model is the root Bubble Tea model.
type Model struct {
	cfg     Config
	phase   phase
	spinner spinner.Model
	width   int
	height  int

	ctx    context.Context
	cancel context.CancelFunc

	// scanning
	scanners []scan.Scanner
	states   []scannerState
	progress *scan.Progress
	started  time.Time
	scanTook time.Duration
	results  []scan.Item

	// browsing
	groups []*group
	cursor int
	offset int

	// confirming
	sudoNote string // why system items were deselected, if they were

	// deleting
	delTotal int
	delDone  int
	freed    int64
	failures []failure

	// disk space, measured right before and after deleting
	spaceNow    []fsSpace
	spaceBefore []fsSpace
	spaceAfter  []fsSpace

	// WSL virtual disk (nil outside WSL or until inspected)
	wslDisk    *wsl.Disk
	wslErr     error
	wslLoading bool
	wslReturn  phase // phase to go back to from the WSL screen
	wslNote    string
	wslNoteErr bool

	// Docker Desktop VM disk, inspected after Docker items are deleted
	deletedDocker bool
	dockerDisk    *dockervm.Disk
	dockerErr     error
	dockerLoading bool
	dockerNote    string
	dockerNoteErr bool

	// self-update
	updateChecking bool
	updateCheckErr error
	updateChecked  bool   // the check finished (successfully or not)
	updateTag      string // newer release available, e.g. "v0.2.0"
	updating       bool
	updateNote     string
	updateErr      bool
}

type failure struct {
	label string
	err   error
}

// New returns a model that starts scanning immediately.
func New(cfg Config) *Model {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Model{
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(accent)),
		width:   80,
		height:  24,
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.startScan(), m.spinner.Tick, m.inspectWSL(), m.checkUpdate())
}

type (
	updateCheckMsg struct {
		tag string
		err error
	}
	updateDoneMsg struct{ err error }
)

func (m *Model) checkUpdate() tea.Cmd {
	if !m.cfg.CheckUpdates {
		return nil
	}
	if !update.IsRelease(m.cfg.Version) {
		return nil // dev build: nothing to compare against
	}
	m.updateChecking = true
	ctx, current := m.ctx, m.cfg.Version
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		tag, err := update.Check(ctx, current)
		return updateCheckMsg{tag, err}
	}
}

func (m *Model) startUpdate() tea.Cmd {
	m.updating, m.updateNote = true, ""
	ctx, tag := m.ctx, m.updateTag
	return func() tea.Msg { return updateDoneMsg{update.Apply(ctx, tag)} }
}

func (m *Model) startScan() tea.Cmd {
	m.phase = phaseScanning
	m.scanners = scan.Scanners()
	m.states = make([]scannerState, len(m.scanners))
	m.progress = &scan.Progress{}
	m.results = nil
	m.started = time.Now()
	opts := m.cfg.Opts
	opts.Progress = m.progress

	cmds := make([]tea.Cmd, len(m.scanners))
	for i, s := range m.scanners {
		m.states[i].name = s.Name
		ctx := m.ctx
		cmds[i] = func() tea.Msg {
			t := time.Now()
			items, err := s.Run(ctx, opts)
			return scanDoneMsg{index: i, items: items, err: err, took: time.Since(t)}
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampScroll()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case scanDoneMsg:
		st := &m.states[msg.index]
		st.done, st.err, st.count, st.took = true, msg.err, len(msg.items), msg.took
		m.results = append(m.results, msg.items...)
		if m.allScanned() {
			m.scanTook = time.Since(m.started)
			m.spaceNow = m.measureSpace()
			m.buildGroups()
			m.phase = phaseBrowse
		}
		return m, nil

	case deleteDoneMsg:
		m.delDone++
		if msg.err != nil {
			m.failures = append(m.failures, failure{label: msg.e.item.Label, err: msg.err})
		} else {
			if msg.e.item.Size > 0 {
				m.freed += msg.e.item.Size
			}
			if isDocker(msg.e.item.Category) && !m.cfg.DryRun {
				m.deletedDocker = true
			}
			if m.cfg.DryRun {
				msg.e.selected = false // nothing was deleted; keep it listed
			} else {
				m.dropEntry(msg.e)
			}
		}
		if m.delDone == m.delTotal {
			m.phase = phaseDone
			m.spaceAfter = m.measureSpace()
			m.spaceNow = m.spaceAfter
			cmds := []tea.Cmd{m.inspectWSL()} // has the disk file shrunk? (only if sparse)
			if m.deletedDocker {
				cmds = append(cmds, m.inspectDockerVM())
			}
			return m, tea.Batch(cmds...)
		}
		return m, nil

	case sudoMsg:
		if msg.err == nil && scan.SudoReady() {
			return m, m.startDelete()
		}
		// No password: keep everything else, without the system items.
		n := 0
		for _, e := range m.selectedEntries() {
			if e.item.NeedsSudo() {
				e.selected = false
				n++
			}
		}
		m.sudoNote = fmt.Sprintf("sudo didn't get a password, so %d system %s deselected.", n, plural(n, "item was", "items were"))
		if count, _ := m.selection(); count == 0 {
			m.phase = phaseBrowse
		}
		return m, nil

	case wslMsg:
		m.wslLoading = false
		if msg.err != nil {
			m.wslErr = msg.err
		} else {
			m.wslDisk, m.wslErr = &msg.disk, nil
		}
		m.clampScroll() // the WSL hint line changes the list height
		return m, nil

	case dockerVMMsg:
		m.dockerLoading = false
		if msg.err != nil {
			m.dockerDisk, m.dockerErr = nil, msg.err
		} else {
			m.dockerDisk, m.dockerErr = &msg.disk, nil
		}
		return m, nil

	case dockerVMNoteMsg:
		m.dockerNote, m.dockerNoteErr = msg.note, msg.err != nil
		if msg.err != nil {
			m.dockerNote = msg.err.Error()
		}
		return m, nil

	case wslActionMsg:
		m.wslNote, m.wslNoteErr = msg.note, msg.err != nil
		if msg.err != nil {
			m.wslNote = msg.err.Error()
		}
		return m, m.inspectWSL()

	case updateCheckMsg:
		m.updateChecking, m.updateChecked = false, true
		m.updateTag, m.updateCheckErr = msg.tag, msg.err
		return m, nil

	case updateDoneMsg:
		m.updating = false
		if msg.err != nil {
			m.updateNote, m.updateErr = "Update failed: "+msg.err.Error(), true
		} else {
			m.updateNote, m.updateErr = "Updated to "+m.updateTag+". Restart clean to use it.", false
			m.updateTag = ""
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) allScanned() bool {
	for _, s := range m.states {
		if !s.done {
			return false
		}
	}
	return true
}

func (m *Model) buildGroups() {
	byCat := map[scan.Category][]*entry{}
	for _, it := range m.results {
		byCat[it.Category] = append(byCat[it.Category], &entry{item: it})
	}
	m.groups = nil
	for _, ci := range scan.Categories {
		es := byCat[ci.ID]
		if len(es) == 0 {
			continue
		}
		sort.SliceStable(es, func(a, b int) bool { return es[a].item.Size > es[b].item.Size })
		m.groups = append(m.groups, &group{info: ci, entries: es})
	}
	m.cursor, m.offset = 0, 0
}

func (m *Model) dropEntry(target *entry) {
	for gi, g := range m.groups {
		for i, e := range g.entries {
			if e == target {
				g.entries = append(g.entries[:i], g.entries[i+1:]...)
				if len(g.entries) == 0 {
					m.groups = append(m.groups[:gi], m.groups[gi+1:]...)
				}
				return
			}
		}
	}
}

// rows flattens groups into visible rows.
func (m *Model) rows() []row {
	var rs []row
	for gi, g := range m.groups {
		rs = append(rs, row{gi, -1})
		if g.expanded {
			for ei := range g.entries {
				rs = append(rs, row{gi, ei})
			}
		}
	}
	return rs
}

func (m *Model) selection() (count int, size int64) {
	for _, g := range m.groups {
		for _, e := range g.entries {
			if e.selected {
				count++
				if e.item.Size > 0 {
					size += e.item.Size
				}
			}
		}
	}
	return
}

func (m *Model) selectedEntries() []*entry {
	var out []*entry
	for _, g := range m.groups {
		for _, e := range g.entries {
			if e.selected {
				out = append(out, e)
			}
		}
	}
	return out
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		m.cancel()
		return m, tea.Quit
	}
	if key == "u" && m.updateTag != "" && !m.updating && m.updateKeyActive() {
		return m, m.startUpdate()
	}

	switch m.phase {
	case phaseScanning:
		if key == "q" || key == "esc" {
			m.cancel()
			return m, tea.Quit
		}

	case phaseBrowse:
		return m.browseKey(key)

	case phaseConfirm:
		switch key {
		case "y", "Y":
			m.sudoNote = ""
			if !m.cfg.DryRun && m.sudoSelected() > 0 && !scan.SudoReady() {
				// Hand the terminal to sudo to ask for the password.
				return m, tea.ExecProcess(scan.SudoPrompt(), func(err error) tea.Msg { return sudoMsg{err} })
			}
			return m, m.startDelete()
		case "n", "N", "esc", "q":
			m.sudoNote = ""
			m.phase = phaseBrowse
		}

	case phaseDeleting:
		// Deletions run to completion; ctrl+c above aborts.

	case phaseWSL:
		return m.wslKey(key)

	case phaseDockerVM:
		return m.dockerKey(key)

	case phaseDone:
		switch key {
		case "q", "esc":
			return m, tea.Quit
		case "r":
			return m, m.startScan()
		case "w":
			if wsl.Available() {
				return m, m.openWSL()
			}
			m.phase = phaseBrowse
			m.clampScroll()
		case "v":
			if m.dockerWorthReclaiming() {
				m.dockerNote = ""
				m.phase = phaseDockerVM
				return m, nil
			}
			m.phase = phaseBrowse
			m.clampScroll()
		default:
			m.phase = phaseBrowse
			m.clampScroll()
		}
	}
	return m, nil
}

func (m *Model) browseKey(key string) (tea.Model, tea.Cmd) {
	rs := m.rows()
	if len(rs) == 0 {
		switch key {
		case "q", "esc":
			return m, tea.Quit
		case "r":
			return m, m.startScan()
		}
		return m, nil
	}
	cur := rs[min(m.cursor, len(rs)-1)]
	g := m.groups[cur.group]

	switch key {
	case "q", "esc":
		return m, tea.Quit
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "pgup", "ctrl+u":
		m.cursor -= m.listHeight()
	case "pgdown", "ctrl+d":
		m.cursor += m.listHeight()
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(rs) - 1
	case "right", "l":
		g.expanded = true
	case "left", "h":
		if g.expanded {
			g.expanded = false
			m.cursor = m.headerRow(cur.group)
		}
	case "tab":
		g.expanded = !g.expanded
		m.cursor = m.headerRow(cur.group)
	case "space", "x":
		if cur.entry < 0 {
			setAll(g, g.selectedCount() < len(g.entries))
		} else {
			e := g.entries[cur.entry]
			e.selected = !e.selected
			m.cursor++ // advance, like most file pickers
		}
	case "a":
		setAll(g, g.selectedCount() < len(g.entries))
	case "n":
		for _, g := range m.groups {
			setAll(g, false)
		}
	case "e":
		expand := false
		for _, g := range m.groups {
			if !g.expanded {
				expand = true
			}
		}
		for _, g := range m.groups {
			g.expanded = expand
		}
		m.cursor = m.headerRow(cur.group)
	case "r":
		return m, m.startScan()
	case "w":
		if wsl.Available() {
			return m, m.openWSL()
		}
	case "enter", "d":
		if n, _ := m.selection(); n > 0 {
			m.phase = phaseConfirm
		}
	}
	m.clampScroll()
	return m, nil
}

// updateKeyActive reports whether u starts an update in the current phase
// (not while confirming, deleting or on the WSL screen, which have keys of their own).
func (m *Model) updateKeyActive() bool {
	return m.phase == phaseScanning || m.phase == phaseBrowse || m.phase == phaseDone
}

func setAll(g *group, v bool) {
	for _, e := range g.entries {
		e.selected = v
	}
}

func (m *Model) headerRow(gi int) int {
	for i, r := range m.rows() {
		if r.group == gi && r.entry < 0 {
			return i
		}
	}
	return 0
}

func (m *Model) clampScroll() {
	n := len(m.rows())
	m.cursor = max(0, min(m.cursor, n-1))
	h := m.listHeight()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	m.offset = max(0, min(m.offset, n-h))
}

// sudoSelected counts the selected items that are deleted through sudo.
func (m *Model) sudoSelected() int {
	n := 0
	for _, e := range m.selectedEntries() {
		if e.item.NeedsSudo() {
			n++
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (m *Model) startDelete() tea.Cmd {
	entries := m.selectedEntries()
	m.phase = phaseDeleting
	m.delTotal, m.delDone, m.freed, m.failures = len(entries), 0, 0, nil
	m.deletedDocker, m.dockerDisk, m.dockerErr = false, nil, nil
	m.spaceBefore, m.spaceAfter = m.measureSpace(), nil
	if len(entries) == 0 {
		m.phase = phaseDone
		return nil
	}

	sem := make(chan struct{}, 4)
	cmds := make([]tea.Cmd, len(entries))
	for i, e := range entries {
		cmds[i] = func() tea.Msg {
			sem <- struct{}{}
			defer func() { <-sem }()
			if m.cfg.DryRun {
				time.Sleep(150 * time.Millisecond)
				return deleteDoneMsg{e: e}
			}
			return deleteDoneMsg{e: e, err: e.item.Remove(m.ctx)}
		}
	}
	return tea.Batch(cmds...)
}
