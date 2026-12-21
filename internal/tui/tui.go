// Package tui implements the interactive terminal UI.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yteraoka/stel/internal/source"
)

type mode int

const (
	modeCategories mode = iota
	modeItems
	modeConfirm
	modeDeleting
)

type category struct {
	src      source.Source
	items    []source.Item
	selected map[int]bool
	err      error
	scanning bool
	scanned  bool
	gen      int
}

func (c *category) selection() (n int, size int64) {
	for i := range c.selected {
		n++
		size += c.items[i].Size
	}
	return
}

// Model is the bubbletea model.
type Model struct {
	ctx    context.Context
	dryRun bool
	cats   []*category

	mode    mode
	cursor  int // category cursor
	coffset int
	icursor int // item cursor
	ioffset int

	width, height int
	frame         int

	// deletion
	queue    []int
	cancel   context.CancelFunc // cancels the running deletion
	canceled bool
	done     int
	failed   []string
	freed    int64
	message  string
}

type scanDoneMsg struct {
	cat   int
	gen   int
	items []source.Item
	err   error
}

type deletedMsg struct {
	idx int
	err error
}

type tickMsg struct{}

// New returns a new model.
func New(ctx context.Context, sources []source.Source, dryRun bool) *Model {
	m := &Model{ctx: ctx, dryRun: dryRun, width: 80, height: 24}
	for _, s := range sources {
		m.cats = append(m.cats, &category{src: s, selected: map[int]bool{}})
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	for i := range m.cats {
		cmds = append(cmds, m.scan(i))
	}
	return tea.Batch(cmds...)
}

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) scan(i int) tea.Cmd {
	c := m.cats[i]
	c.gen++
	c.scanning = true
	c.err = nil
	gen, ctx, scan := c.gen, m.ctx, c.src.Scan
	return func() tea.Msg {
		items, err := scan(ctx)
		return scanDoneMsg{cat: i, gen: gen, items: items, err: err}
	}
}

func (m *Model) anyScanning() bool {
	for _, c := range m.cats {
		if c.scanning {
			return true
		}
	}
	return false
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.frame++
		return m, tick()
	case scanDoneMsg:
		c := m.cats[msg.cat]
		if msg.gen != c.gen {
			return m, nil
		}
		c.items, c.err, c.scanning, c.scanned = msg.items, msg.err, false, true
		c.selected = map[int]bool{}
		if msg.cat == m.cursor && m.mode == modeItems {
			m.icursor = min(m.icursor, max(0, len(c.items)-1))
		}
		return m, nil
	case deletedMsg:
		return m.onDeleted(msg)
	case tea.KeyPressMsg:
		return m.onKey(msg)
	}
	return m, nil
}

func (m *Model) onKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.mode {
	case modeCategories:
		return m.onCategoryKey(key)
	case modeItems:
		return m.onItemKey(key)
	case modeConfirm:
		switch key {
		case "y", "Y":
			return m.startDelete()
		case "n", "N", "esc", "q":
			m.mode = modeItems
		}
	case modeDeleting:
		if key == "esc" && !m.canceled {
			m.canceled = true
			if m.cancel != nil {
				m.cancel()
			}
		}
	}
	return m, nil
}

func (m *Model) onCategoryKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "esc":
		return m, tea.Quit
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
	case "down", "j":
		m.cursor = min(len(m.cats)-1, m.cursor+1)
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.cats) - 1
	case "enter", "right", "l":
		m.mode, m.icursor, m.ioffset, m.message = modeItems, 0, 0, ""
	case "r":
		return m, m.scan(m.cursor)
	case "R":
		var cmds []tea.Cmd
		for i := range m.cats {
			cmds = append(cmds, m.scan(i))
		}
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

func (m *Model) onItemKey(key string) (tea.Model, tea.Cmd) {
	c := m.cats[m.cursor]
	n := len(c.items)
	page := max(1, m.listHeight())
	switch key {
	case "q", "esc", "left", "h", "backspace":
		m.mode, m.message = modeCategories, ""
	case "up", "k":
		m.icursor = max(0, m.icursor-1)
	case "down", "j":
		m.icursor = min(max(0, n-1), m.icursor+1)
	case "pgup", "ctrl+b":
		m.icursor = max(0, m.icursor-page)
	case "pgdown", "ctrl+f":
		m.icursor = min(max(0, n-1), m.icursor+page)
	case "home", "g":
		m.icursor = 0
	case "end", "G":
		m.icursor = max(0, n-1)
	case "space", " ":
		if n > 0 && !c.items[m.icursor].Locked && !c.scanning {
			if c.selected[m.icursor] {
				delete(c.selected, m.icursor)
			} else {
				c.selected[m.icursor] = true
			}
			m.icursor = min(n-1, m.icursor+1)
		}
	case "a":
		if !c.scanning {
			for i, it := range c.items {
				if !it.Locked {
					c.selected[i] = true
				}
			}
		}
	case "A":
		c.selected = map[int]bool{}
	case "d", "enter":
		if len(c.selected) > 0 && !c.scanning {
			m.mode = modeConfirm
		}
	case "r":
		m.message = ""
		return m, m.scan(m.cursor)
	}
	return m, nil
}

func (m *Model) selectedIndexes() []int {
	c := m.cats[m.cursor]
	var idx []int
	for i := range c.items {
		if c.selected[i] {
			idx = append(idx, i)
		}
	}
	return idx
}

func (m *Model) startDelete() (tea.Model, tea.Cmd) {
	c := m.cats[m.cursor]
	idx := m.selectedIndexes()
	if m.dryRun {
		n, size := c.selection()
		m.message = fmt.Sprintf("[dry-run] %s not deleted (%s)", plural(n, "item"), source.FormatSize(size))
		c.selected = map[int]bool{}
		m.mode = modeItems
		return m, nil
	}
	m.mode, m.queue, m.done, m.failed, m.freed, m.canceled = modeDeleting, idx, 0, nil, 0, false
	return m, m.deleteNext()
}

func (m *Model) deleteNext() tea.Cmd {
	if len(m.queue) == 0 {
		return nil
	}
	i := m.queue[0]
	it := m.cats[m.cursor].items[i]
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	return func() tea.Msg {
		defer cancel()
		var err error
		if it.Delete == nil {
			err = fmt.Errorf("no delete method defined")
		} else {
			err = it.Delete(ctx)
		}
		return deletedMsg{idx: i, err: err}
	}
}

func (m *Model) onDeleted(msg deletedMsg) (tea.Model, tea.Cmd) {
	c := m.cats[m.cursor]
	it := c.items[msg.idx]
	m.queue = m.queue[1:]
	m.done++
	switch {
	case m.canceled && errors.Is(msg.err, context.Canceled):
		m.failed = append(m.failed, it.Name+": canceled")
	case msg.err != nil:
		m.failed = append(m.failed, fmt.Sprintf("%s: %v", it.Name, msg.err))
	default:
		m.freed += it.Size
	}
	skipped := 0
	if m.canceled {
		skipped, m.queue = len(m.queue), nil
	}
	if len(m.queue) > 0 {
		return m, m.deleteNext()
	}
	m.mode, m.cancel = modeItems, nil
	m.message = fmt.Sprintf("Deleted %s, freed about %s", plural(m.done-len(m.failed), "item"), source.FormatSize(m.freed))
	if m.canceled {
		m.message = "Canceled. " + m.message
		if skipped > 0 {
			m.message += fmt.Sprintf(", %d skipped", skipped)
		}
	}
	if len(m.failed) > 0 {
		m.message += fmt.Sprintf(", %d failed:\n  %s", len(m.failed), strings.Join(m.failed, "\n  "))
	}
	return m, m.scan(m.cursor)
}

// ---- view ----

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#5A56E0")).Padding(0, 1)
	dryRunStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color("#F5C542")).Padding(0, 1)
	cursorStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7D79FF"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#808080"))
	warnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#F5A742"))
	errStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5F5F"))
	sizeStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#5FD7AF"))
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF87D7")).Bold(true)
	helpStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#6C6C6C"))
	boxStyle      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#FF5F5F")).Padding(0, 1)
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m *Model) spinner() string { return spinnerFrames[m.frame%len(spinnerFrames)] }

func (m *Model) View() tea.View {
	var s string
	switch m.mode {
	case modeCategories:
		s = m.viewCategories()
	case modeConfirm:
		s = m.viewConfirm()
	default:
		s = m.viewItems()
	}
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}

func (m *Model) header(sub string) string {
	h := titleStyle.Render("stel") + " " + sub
	if m.dryRun {
		h += " " + dryRunStyle.Render("DRY-RUN")
	}
	return h
}

// listHeight is the number of rows available for list entries.
func (m *Model) listHeight() int {
	return max(3, m.height-7)
}

func scroll(cursor, offset, height int) int {
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+height {
		return cursor - height + 1
	}
	return offset
}

// fit truncates or pads s to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func padLeft(s string, w int) string {
	if pad := w - ansi.StringWidth(s); pad > 0 {
		return strings.Repeat(" ", pad) + s
	}
	return s
}

func (m *Model) viewCategories() string {
	var b strings.Builder
	b.WriteString(m.header("clean up unneeded files") + "\n\n")

	h := m.listHeight()
	m.coffset = scroll(m.cursor, m.coffset, h)
	nameW := 32
	var total int64
	for _, c := range m.cats {
		total += source.Reclaimable(c.items)
	}
	for i := m.coffset; i < len(m.cats) && i < m.coffset+h; i++ {
		c := m.cats[i]
		prefix := "  "
		name := fit(c.src.Name, nameW)
		if i == m.cursor {
			prefix = cursorStyle.Render("> ")
			name = cursorStyle.Render(name)
		}
		var status string
		switch {
		case c.scanning && !c.scanned:
			status = dimStyle.Render(m.spinner() + " scanning...")
		case c.err != nil:
			status = errStyle.Render(fit("error: "+c.err.Error(), max(10, m.width-nameW-6)))
		case len(c.items) == 0:
			status = dimStyle.Render(padLeft("-", 10) + "  nothing to clean")
		default:
			size := sizeStyle.Render(padLeft(source.FormatSize(source.Reclaimable(c.items)), 10))
			status = size + dimStyle.Render("  "+plural(len(c.items), "item"))
			if c.scanning {
				status += " " + dimStyle.Render(m.spinner())
			}
			if n, sz := c.selection(); n > 0 {
				status += selectedStyle.Render(fmt.Sprintf("  (selected %d, %s)", n, source.FormatSize(sz)))
			}
		}
		b.WriteString(prefix + name + " " + status + "\n")
	}
	for i := len(m.cats) - m.coffset; i < h; i++ {
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(fit(m.cats[m.cursor].src.Desc, m.width)) + "\n")
	totalLine := "Total (may overlap across categories): " + sizeStyle.Render(source.FormatSize(total))
	if m.anyScanning() {
		totalLine += dimStyle.Render(" (scanning) " + m.spinner())
	}
	b.WriteString(totalLine + "\n")
	b.WriteString(helpStyle.Render("↑/↓ move  enter open  r rescan  R rescan all  q quit"))
	return b.String()
}

func (m *Model) viewItems() string {
	c := m.cats[m.cursor]
	var b strings.Builder
	sub := c.src.Name
	if c.scanning {
		sub += " " + dimStyle.Render(m.spinner()+" scanning...")
	}
	b.WriteString(m.header(sub) + "\n")
	b.WriteString(dimStyle.Render(fit(c.src.Desc, m.width)) + "\n")

	h := m.listHeight() - 1
	switch {
	case c.err != nil:
		b.WriteString(errStyle.Render("error: "+c.err.Error()) + "\n")
		h--
	case len(c.items) == 0 && c.scanned:
		b.WriteString(dimStyle.Render("Nothing to clean") + "\n")
		h--
	}
	m.icursor = min(m.icursor, max(0, len(c.items)-1))
	m.ioffset = scroll(m.icursor, m.ioffset, h)

	const sizeW = 10
	nameW := max(20, (m.width-6-sizeW-2)*60/100)
	noteW := max(0, m.width-6-nameW-1-sizeW-2)
	rows := 0
	for i := m.ioffset; i < len(c.items) && i < m.ioffset+h; i++ {
		it := c.items[i]
		cur := "  "
		if i == m.icursor && m.mode == modeItems {
			cur = cursorStyle.Render("> ")
		}
		box := "[ ] "
		switch {
		case it.Locked:
			box = dimStyle.Render(" -  ")
		case c.selected[i]:
			box = selectedStyle.Render("[x] ")
		}
		name := fit(it.Name, nameW)
		switch {
		case it.Locked:
			name = dimStyle.Render(name)
		case c.selected[i]:
			name = selectedStyle.Render(name)
		case i == m.icursor:
			name = cursorStyle.Render(name)
		}
		size := sizeStyle.Render(padLeft(source.FormatSize(it.Size), sizeW))
		if it.Size == 0 {
			size = dimStyle.Render(padLeft("?", sizeW))
		}
		note := fit(it.Note, noteW)
		if it.Warn {
			note = warnStyle.Render(note)
		} else {
			note = dimStyle.Render(note)
		}
		b.WriteString(cur + box + name + " " + size + "  " + note + "\n")
		rows++
	}
	for ; rows < h; rows++ {
		b.WriteString("\n")
	}

	// footer
	if len(c.items) > 0 {
		b.WriteString(dimStyle.Render(fit(shortHome(c.items[m.icursor].Path), m.width)) + "\n")
	} else {
		b.WriteString("\n")
	}
	n, size := c.selection()
	status := fmt.Sprintf("Selected: %s / %s", plural(n, "item"), source.FormatSize(size))
	if n > 0 {
		status = selectedStyle.Render(status)
	}
	if m.mode == modeDeleting {
		status = warnStyle.Render(fmt.Sprintf("%s deleting... (%d/%d) %s", m.spinner(), m.done+1, m.done+len(m.queue), c.items[m.queue[0]].Name))
		if m.canceled {
			status = warnStyle.Render(fmt.Sprintf("%s canceling... waiting for %s to stop", m.spinner(), c.items[m.queue[0]].Name))
		}
	}
	b.WriteString(status + "\n")
	if m.message != "" {
		style := sizeStyle
		if len(m.failed) > 0 {
			style = errStyle
		} else if m.dryRun {
			style = warnStyle
		}
		b.WriteString(style.Render(m.message) + "\n")
	}
	if m.mode == modeDeleting {
		b.WriteString(helpStyle.Render("esc cancel"))
	} else {
		b.WriteString(helpStyle.Render("space select  a select all  A clear  d delete  r rescan  esc back"))
	}
	return b.String()
}

func (m *Model) viewConfirm() string {
	c := m.cats[m.cursor]
	idx := m.selectedIndexes()
	n, size := c.selection()

	var lines []string
	title := fmt.Sprintf("%s: Delete %s (%s)?", c.src.Name, plural(n, "item"), source.FormatSize(size))
	if m.dryRun {
		title = "[dry-run] " + title + " (nothing will be deleted)"
	}
	lines = append(lines, lipgloss.NewStyle().Bold(true).Render(title), "")
	maxRows := max(3, m.height-10)
	w := max(20, m.width-8)
	for k, i := range idx {
		if k >= maxRows {
			lines = append(lines, dimStyle.Render(fmt.Sprintf("... and %d more", len(idx)-k)))
			break
		}
		it := c.items[i]
		line := fmt.Sprintf("%s  %s", padLeft(source.FormatSize(it.Size), 10), it.Name)
		if it.Warn && it.Note != "" {
			line += warnStyle.Render("  ⚠ " + it.Note)
		}
		lines = append(lines, fit(line, w))
		lines = append(lines, dimStyle.Render(fit("            → "+it.Action, w)))
	}
	lines = append(lines, "", "y: delete  n: cancel")
	return m.header(c.src.Name) + "\n\n" + boxStyle.Render(strings.Join(lines, "\n"))
}

var homeDir = os.UserHomeDir

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func shortHome(p string) string {
	if h, err := homeDir(); err == nil && strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}
