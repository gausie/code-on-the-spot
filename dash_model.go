package main

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	dashAccent   = lipgloss.Color("#8B7CF6")
	dashRunning  = lipgloss.Color("#3DD68C")
	dashStopped  = lipgloss.Color("#7A7F8C")
	dashExited   = lipgloss.Color("#F2B33D")
	dashDim      = lipgloss.Color("#8A8F98")
	dashSelected = lipgloss.Color("#26233A")
)

// dashDeps is what the model does outside itself; tests replace it.
type dashDeps struct {
	load func() dashData
	head func(root string) string // the commit a new session starts from
	// run hands the terminal to spot with args in root until it exits,
	// then sends a dashDoneMsg.
	run func(root string, args []string) tea.Cmd
	now func() time.Time
}

type dashLoadedMsg struct{ data dashData }

// dashDoneMsg ends a child; err is its last message when it failed.
type dashDoneMsg struct{ err string }

type dashMode int

const (
	dashList dashMode = iota
	dashPickRepo
	dashPickHarness
	dashName
)

type dashAct int

const (
	actItem dashAct = iota // a session card, or an option of a picker
	actNew
	actRefresh
	actPower
	actQuit
	actBack
	actStart
)

// dashHit is a tappable area: rows y to y+h-1, columns x0 to x1-1.
type dashHit struct {
	y, h, x0, x1 int
	act          dashAct
	index        int
}

// dashLine is a line of the scrolling list; item is the card or option it
// belongs to, or -1.
type dashLine struct {
	text string
	item int
}

type dashButton struct {
	label   string
	act     dashAct
	primary bool
}

type dashRef struct{ repo, session int }

var dashHarnessInfo = map[string]string{
	"claude": "Claude Code", "codex": "Codex", "agy": "Antigravity", "opencode": "OpenCode", "shell": "a bash shell",
}

const dashDefaultWidth = 46

type dashModel struct {
	deps            dashDeps
	data            dashData
	loaded, loading bool
	err             string // the last child's error
	width, height   int
	sel             int // the selected card
	offset          int // the first list line shown
	mode            dashMode
	opt             int // the highlighted option of a picker
	repo            int // the new session's repository, in data.Repos
	harness         string
	head            string
	name            textinput.Model
	nameErr         string
	spin            spinner.Model
	hits            []dashHit // from the last View
}

func newDashModel(deps dashDeps) *dashModel {
	name := textinput.New()
	name.Prompt = "› "
	name.Placeholder = "optional"
	name.CharLimit = 64
	return &dashModel{
		deps: deps,
		name: name,
		spin: spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(dashAccent))),
	}
}

func (m *dashModel) Init() tea.Cmd { return m.reload() }

func (m *dashModel) reload() tea.Cmd {
	if m.loading {
		return nil
	}
	m.loading = true
	load := m.deps.load
	return tea.Batch(m.spin.Tick, func() tea.Msg { return dashLoadedMsg{load()} })
}

func (m *dashModel) vmRunning() bool { return m.data.VM.Status == "RUNNING" }

func (m *dashModel) cards() []dashRef {
	var refs []dashRef
	for i, r := range m.data.Repos {
		for j := range r.Sessions {
			refs = append(refs, dashRef{i, j})
		}
	}
	return refs
}

// items counts what the up and down keys move through.
func (m *dashModel) items() int {
	switch m.mode {
	case dashList:
		return len(m.cards())
	case dashPickRepo:
		return len(m.data.Repos)
	case dashPickHarness:
		return len(harnesses)
	}
	return 0
}

func (m *dashModel) cursor() *int {
	if m.mode == dashList {
		return &m.sel
	}
	return &m.opt
}

func (m *dashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case dashLoadedMsg:
		m.loading, m.loaded = false, true
		m.data = msg.data
		m.sel = max(min(m.sel, len(m.cards())-1), 0)
		if m.repo >= len(m.data.Repos) && m.mode != dashList {
			m.mode = dashList
		}
	case dashDoneMsg:
		m.err = msg.err
		cmd = m.reload()
	case spinner.TickMsg:
		if m.loading {
			m.spin, cmd = m.spin.Update(msg)
		}
		return m, cmd
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			for _, h := range m.hits {
				if msg.Y >= h.y && msg.Y < h.y+h.h && msg.X >= h.x0 && msg.X < h.x1 {
					cmd = m.do(h.act, h.index)
					break
				}
			}
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.offset--
		case tea.MouseWheelDown:
			m.offset++
		}
		m.clampOffset()
		return m, nil
	case tea.KeyPressMsg:
		cmd = m.key(msg)
	default:
		if m.mode == dashName {
			m.name, cmd = m.name.Update(msg) // the cursor's blink
		}
		return m, cmd
	}
	m.scroll()
	return m, cmd
}

func (m *dashModel) key(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return tea.Quit
	}
	if m.mode == dashName {
		switch s {
		case "enter":
			return m.do(actStart, 0)
		case "esc":
			return m.do(actBack, 0)
		}
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(k)
		m.nameErr = ""
		return cmd
	}
	cur, n := m.cursor(), m.items()
	switch s {
	case "up", "k":
		*cur = max(*cur-1, 0)
	case "down", "j":
		*cur = max(min(*cur+1, n-1), 0)
	case "enter":
		if n > 0 {
			return m.do(actItem, *cur)
		}
	case "esc":
		if m.mode == dashList {
			m.err = ""
			return nil
		}
		return m.do(actBack, 0)
	}
	if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
		return m.do(actItem, int(s[0]-'1'))
	}
	if m.mode != dashList {
		return nil
	}
	switch s {
	case "n":
		return m.do(actNew, 0)
	case "r":
		return m.do(actRefresh, 0)
	case "w":
		if !m.vmRunning() {
			return m.do(actPower, 0)
		}
	case "s":
		if m.vmRunning() {
			return m.do(actPower, 0)
		}
	case "q":
		return m.do(actQuit, 0)
	}
	return nil
}

func (m *dashModel) setMode(mode dashMode, opt int) {
	m.mode, m.opt, m.offset = mode, opt, 0
}

func (m *dashModel) do(act dashAct, i int) tea.Cmd {
	switch act {
	case actItem:
		switch m.mode {
		case dashList:
			cards := m.cards()
			if i < 0 || i >= len(cards) {
				return nil
			}
			m.sel = i
			r := m.data.Repos[cards[i].repo]
			return m.deps.run(r.Root, []string{"attach", r.Sessions[cards[i].session].Name})
		case dashPickRepo:
			if i < 0 || i >= len(m.data.Repos) {
				return nil
			}
			m.repo = i
			m.setMode(dashPickHarness, 0)
		case dashPickHarness:
			if i < 0 || i >= len(harnesses) {
				return nil
			}
			m.harness = harnesses[i]
			m.head = m.deps.head(m.data.Repos[m.repo].Root)
			m.setMode(dashName, 0)
			m.name.Reset()
			m.nameErr = ""
			return m.name.Focus()
		}
	case actNew:
		switch len(m.data.Repos) {
		case 0:
			m.err = "no repositories known yet: start a session in a checkout, or list it in repos in the config"
		case 1:
			m.repo = 0
			m.setMode(dashPickHarness, 0)
		default:
			opt := 0
			if cards := m.cards(); m.sel < len(cards) {
				opt = cards[m.sel].repo
			}
			m.setMode(dashPickRepo, opt)
		}
	case actRefresh:
		m.err = ""
		return m.reload()
	case actPower:
		if m.vmRunning() {
			return m.deps.run("", []string{"down"})
		}
		return m.deps.run("", []string{"up"})
	case actQuit:
		return tea.Quit
	case actBack:
		switch m.mode {
		case dashName:
			m.name.Blur()
			m.setMode(dashPickHarness, slices.Index(harnesses, m.harness))
		case dashPickHarness:
			if len(m.data.Repos) > 1 {
				m.setMode(dashPickRepo, m.repo)
			} else {
				m.setMode(dashList, 0)
			}
		case dashPickRepo:
			m.setMode(dashList, 0)
		}
	case actStart:
		name := strings.TrimSpace(m.name.Value())
		args := []string{m.harness}
		if name != "" {
			if err := checkName(name); err != nil {
				m.nameErr = err.Error()
				return nil
			}
			args = append(args, name)
		}
		m.name.Blur()
		m.setMode(dashList, 0)
		return m.deps.run(m.data.Repos[m.repo].Root, args)
	}
	return nil
}

func (m *dashModel) size() (w, h int) {
	w = m.width
	if w <= 0 {
		w = dashDefaultWidth
	}
	return w, m.height
}

// listHeight is how many list lines fit between the header and the
// buttons, which stay at the bottom.
func (m *dashModel) listHeight(header, list int) int {
	_, h := m.size()
	if h <= 0 {
		return list
	}
	return max(h-header-5, 0) // a blank line, the buttons and the hint
}

// scroll keeps the selected card, with its section header, on screen.
func (m *dashModel) scroll() {
	w, _ := m.size()
	list := m.list(w)
	avail := m.listHeight(len(m.header(w)), len(list))
	if m.mode != dashName {
		cur := *m.cursor()
		first := slices.IndexFunc(list, func(l dashLine) bool { return l.item == cur })
		if first >= 0 {
			last := first
			for last+1 < len(list) && list[last+1].item == cur {
				last++
			}
			top := first
			for top > 0 && list[top-1].item < 0 && first-top < 2 {
				top--
			}
			if top < m.offset {
				m.offset = top
			}
			if last >= m.offset+avail {
				m.offset = last - avail + 1
			}
		}
	}
	m.clampOffset()
}

func (m *dashModel) clampOffset() {
	w, _ := m.size()
	list := m.list(w)
	avail := m.listHeight(len(m.header(w)), len(list))
	m.offset = max(min(m.offset, len(list)-avail), 0)
}

func (m *dashModel) View() tea.View {
	content, hits := m.render()
	m.hits = hits
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "spot"
	return v
}

// render draws the screen and returns the areas a tap acts on, from the
// same layout.
func (m *dashModel) render() (string, []dashHit) {
	w, _ := m.size()
	header := m.header(w)
	list := m.list(w)
	avail := m.listHeight(len(header), len(list))
	lines := slices.Clone(header)
	var hits []dashHit
	for i := range avail {
		if n := m.offset + i; n < len(list) {
			lines = append(lines, list[n].text)
			if list[n].item >= 0 {
				hits = append(hits, dashHit{y: len(header) + i, h: 1, x0: 1, x1: w - 1, act: actItem, index: list[n].item})
			}
		} else {
			lines = append(lines, "")
		}
	}
	lines = append(lines, "")
	buttons, bhits := m.buttons()
	for _, h := range bhits {
		h.y = len(lines)
		hits = append(hits, h)
	}
	lines = append(lines, buttons...)
	lines = append(lines, lipgloss.NewStyle().Foreground(dashDim).Render(ansi.Truncate(" "+m.hint(), w, "…")))
	return strings.Join(lines, "\n"), hits
}

func (m *dashModel) header(w int) []string {
	left := " " + lipgloss.NewStyle().Foreground(dashAccent).Bold(true).Render("◆") + " " + lipgloss.NewStyle().Bold(true).Render("spot")
	right := ""
	switch {
	case m.loading:
		right = m.spin.View() + lipgloss.NewStyle().Foreground(dashDim).Render(" loading")
	case m.loaded:
		label, c := dashVMStatus(m.data.VM.Status)
		right = lipgloss.NewStyle().Foreground(c).Render(label)
	}
	lines := []string{left + strings.Repeat(" ", max(w-lipgloss.Width(left)-lipgloss.Width(right)-1, 1)) + right}
	dim := lipgloss.NewStyle().Foreground(dashDim)
	vm := m.data.VM
	if m.loaded {
		info := fmt.Sprintf(" %s · %s · idle stop %dm", vm.Machine, vm.Zone, vm.IdleMinutes)
		if lipgloss.Width(info) > w {
			info = fmt.Sprintf(" %s · %s · idle %dm", vm.Machine, vm.Zone, vm.IdleMinutes)
		}
		lines = append(lines, dim.Render(ansi.Truncate(info, w, "…")))
	}
	warn := lipgloss.NewStyle().Foreground(dashExited)
	for _, e := range []string{m.err, m.data.Err} {
		if e != "" {
			lines = append(lines, wrapLines(e, w, 3, warn)...)
		}
	}
	if !m.data.AsOf.IsZero() {
		lines = append(lines, dim.Render(" sessions as of "+dashTime(m.data.AsOf, m.deps.now())))
	}
	return lines
}

// wrapLines wraps s to width w with a margin, in at most n lines.
func wrapLines(s string, w, n int, st lipgloss.Style) []string {
	wrapped := strings.Split(ansi.Wrap(s, max(w-2, 1), " "), "\n")
	if len(wrapped) > n {
		wrapped = wrapped[:n]
		wrapped[n-1] = ansi.Truncate(wrapped[n-1], max(w-3, 1), "") + "…"
	}
	for i, l := range wrapped {
		wrapped[i] = st.Render(" " + l)
	}
	return wrapped
}

func dashVMStatus(s string) (string, color.Color) {
	switch s {
	case "RUNNING":
		return "● running", dashRunning
	case "TERMINATED", "STOPPED":
		return "○ stopped", dashStopped
	case "SUSPENDED":
		return "○ suspended", dashStopped
	case "":
		return "○ not created", dashStopped
	}
	return "◐ " + strings.ToLower(s), dashExited
}

func dashSessionStatus(s string) (string, color.Color) {
	switch s {
	case "running":
		return "● running", dashRunning
	case "exited":
		return "◐ exited", dashExited
	}
	return "○ " + s, dashStopped
}

// dashTime is the time of day for today, else the date.
func dashTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(now.Location())
	if y, mo, d := t.Date(); y == now.Year() && mo == now.Month() && d == now.Day() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2")
}

func dashSection(title string, w int) []dashLine {
	t := lipgloss.NewStyle().Foreground(dashDim).Bold(true).Render(strings.ToUpper(title))
	rule := lipgloss.NewStyle().Foreground(dashStopped).Render(strings.Repeat("─", max(w-lipgloss.Width(t)-3, 0)))
	return []dashLine{{"", -1}, {" " + t + " " + rule, -1}}
}

// dashRow is one line of a card. A styled span resets the background
// after itself, so every span, the gap included, carries the selected one.
func dashRow(w int, sel bool, left string, leftSt lipgloss.Style, right string, rightSt lipgloss.Style) string {
	bg := func(s lipgloss.Style) lipgloss.Style {
		if sel {
			return s.Background(dashSelected)
		}
		return s
	}
	bar := "  "
	if sel {
		bar = "┃ "
	}
	inner := w - 2 // a column of margin on each side
	left = ansi.Truncate(left, max(inner-2-lipgloss.Width(right)-2, 0), "…")
	gap := max(inner-2-lipgloss.Width(left)-lipgloss.Width(right)-1, 0)
	plain := lipgloss.NewStyle()
	return " " + bg(lipgloss.NewStyle().Foreground(dashAccent)).Render(bar) + bg(leftSt).Render(left) +
		bg(plain).Render(strings.Repeat(" ", gap)) + bg(rightSt).Render(right) + bg(plain).Render(" ")
}

func dashCard(w int, sel bool, title, status string, statusColor color.Color, sub, right string, item int) []dashLine {
	dim := lipgloss.NewStyle().Foreground(dashDim)
	return []dashLine{
		{dashRow(w, sel, title, lipgloss.NewStyle(), status, lipgloss.NewStyle().Foreground(statusColor)), item},
		{dashRow(w, sel, sub, dim, right, dim), item},
	}
}

// list is the scrolling part of the screen.
func (m *dashModel) list(w int) []dashLine {
	dim := lipgloss.NewStyle().Foreground(dashDim)
	note := func(s string) []dashLine {
		var out []dashLine
		for _, l := range wrapLines(s, w, 4, dim) {
			out = append(out, dashLine{l, -1})
		}
		return out
	}
	var lines []dashLine
	switch m.mode {
	case dashList:
		if m.loaded && len(m.data.Repos) == 0 {
			lines = append(lines, dashLine{"", -1})
			return append(lines, note("No repositories known yet. Start or attach a session in a checkout, or list checkouts in repos in ~/.config/spot/config.json.")...)
		}
		n := 0
		for _, r := range m.data.Repos {
			lines = append(lines, dashSection(repo{name: r.Name}.short(), w)...)
			if r.Err != "" {
				for _, l := range wrapLines(r.Err, w, 2, lipgloss.NewStyle().Foreground(dashExited)) {
					lines = append(lines, dashLine{l, -1})
				}
			}
			if len(r.Sessions) == 0 && r.Err == "" {
				lines = append(lines, dashLine{dim.Render("   no sessions"), -1})
			}
			for _, s := range r.Sessions {
				label, c := dashSessionStatus(s.Status)
				hs := []string{s.Harness}
				for _, h := range s.Helpers {
					hs = append(hs, helperHarness(h))
				}
				lines = append(lines, dashCard(w, n == m.sel, s.Name, label, c, strings.Join(hs, " + "), dashTime(s.LastUsed, m.deps.now()), n)...)
				n++
			}
		}
	case dashPickRepo:
		lines = append(lines, dashSection("new session: repository", w)...)
		for i, r := range m.data.Repos {
			lines = append(lines, dashCard(w, i == m.opt, repo{name: r.Name}.short(), "", dashDim, r.Root, "", i)...)
		}
	case dashPickHarness:
		lines = append(lines, dashSection("new session in "+repo{name: m.data.Repos[m.repo].Name}.short(), w)...)
		for i, h := range harnesses {
			lines = append(lines, dashCard(w, i == m.opt, h, "", dashDim, dashHarnessInfo[h], "", i)...)
		}
	case dashName:
		lines = append(lines, dashSection("new "+m.harness+" session in "+repo{name: m.data.Repos[m.repo].Name}.short(), w)...)
		lines = append(lines, note("starts from "+cmp.Or(m.head, "an unknown commit"))...)
		lines = append(lines, dashLine{"", -1}, dashLine{dim.Render(" name"), -1})
		m.name.SetWidth(max(w-6, 1))
		lines = append(lines, dashLine{" " + m.name.View(), -1})
		if m.nameErr != "" {
			for _, l := range wrapLines(m.nameErr, w, 3, lipgloss.NewStyle().Foreground(dashExited)) {
				lines = append(lines, dashLine{l, -1})
			}
		} else {
			lines = append(lines, note("empty: the date and time, like "+m.deps.now().Format("0102-150405"))...)
		}
	}
	return lines
}

func (m *dashModel) buttonSet() []dashButton {
	switch m.mode {
	case dashList:
		power := "stop"
		if !m.vmRunning() {
			power = "wake"
		}
		return []dashButton{{"+ new", actNew, true}, {"refresh", actRefresh, false}, {power, actPower, false}, {"quit", actQuit, false}}
	case dashName:
		return []dashButton{{"start", actStart, true}, {"back", actBack, false}}
	}
	return []dashButton{{"back", actBack, false}}
}

// buttons draws the button row, three lines tall, and its hit areas with y
// relative to the row.
func (m *dashModel) buttons() ([]string, []dashHit) {
	var blocks []string
	var hits []dashHit
	x := 1
	for i, b := range m.buttonSet() {
		st := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(dashStopped).Padding(0, 1)
		if b.primary {
			st = st.BorderForeground(dashAccent).Foreground(dashAccent).Bold(true)
		}
		if i > 0 {
			blocks = append(blocks, " ")
			x++
		}
		block := st.Render(b.label)
		bw := lipgloss.Width(block)
		blocks = append(blocks, block)
		hits = append(hits, dashHit{h: 3, x0: x, x1: x + bw, act: b.act})
		x += bw
	}
	lines := strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, blocks...), "\n")
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	return lines, hits
}

func (m *dashModel) hint() string {
	switch m.mode {
	case dashPickRepo:
		return "tap a repository · ↑↓ enter · esc back"
	case dashPickHarness:
		return "tap a harness · ↑↓ enter · esc back"
	case dashName:
		return "enter start · esc back"
	}
	return "tap a session · ↑↓ enter · n new · q quit"
}
