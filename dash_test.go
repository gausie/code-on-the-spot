package main

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/*.golden")

var dashNow = time.Date(2026, 12, 17, 15, 0, 0, 0, time.Local)

// ranMsg stands in for a child spot: what it would have run, and where.
type ranMsg struct {
	root string
	args []string
}

func testDashModel(data dashData, w, h int) *dashModel {
	m := newDashModel(dashDeps{
		load: func() dashData { return data },
		head: func(string) string { return "1a2b3c4 Fix the token refresh" },
		run: func(root string, args []string) tea.Cmd {
			return func() tea.Msg { return ranMsg{root, args} }
		},
		now: func() time.Time { return dashNow },
	})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.Update(dashLoadedMsg{data})
	return m
}

func testDashData() dashData {
	return dashData{
		VM: dashVM{Status: "RUNNING", Machine: "n4-standard-16", Zone: "europe-west4-a", IdleMinutes: 20},
		Repos: []dashRepo{
			{Name: "cosmo-a1b2c3", Root: "/src/cosmo", Sessions: []dashSession{
				{Name: "fix-auth", Status: "running", Harness: "claude", Helpers: []string{"codex-1"}, LastUsed: time.Date(2026, 12, 17, 14, 3, 0, 0, time.Local)},
				{Name: "1217-0930", Status: "stopped", Harness: "codex", LastUsed: time.Date(2026, 12, 17, 9, 30, 0, 0, time.Local)},
			}},
			{Name: "ground-control-d4e5f6", Root: "/src/ground-control", Sessions: []dashSession{
				{Name: "rc-cleanup", Status: "exited", Harness: "claude", LastUsed: time.Date(2026, 12, 16, 11, 0, 0, 0, time.Local)},
			}},
		},
	}
}

func screen(m *dashModel) []string {
	return strings.Split(ansi.Strip(m.View().Content), "\n")
}

// tap clicks the first place the screen shows text, as a finger would.
func tap(t *testing.T, m *dashModel, text string) tea.Cmd {
	t.Helper()
	for y, line := range screen(m) {
		if i := strings.Index(line, text); i >= 0 {
			_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(line[:i]), Y: y, Button: tea.MouseLeft})
			return cmd
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", text, strings.Join(screen(m), "\n"))
	return nil
}

func press(m *dashModel, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "ctrl+c":
			msg = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
		default:
			for _, r := range k {
				_, cmd = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			continue
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func result(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	require.NotNil(t, cmd)
	return cmd()
}

func TestDashTapCard(t *testing.T) {
	m := testDashModel(testDashData(), 46, 30)
	// The card's second row counts too.
	assert.Equal(t, ranMsg{"/src/cosmo", []string{"attach", "1217-0930"}}, result(t, tap(t, m, "09:30")))
	assert.Equal(t, 1, m.sel)
	assert.Equal(t, ranMsg{"/src/ground-control", []string{"attach", "rc-cleanup"}}, result(t, tap(t, m, "rc-cleanup")))
	// The section header is not a card.
	assert.Nil(t, tap(t, m, "GROUND-CONTROL"))
}

func TestDashButtons(t *testing.T) {
	m := testDashModel(testDashData(), 46, 30)
	assert.Equal(t, ranMsg{"", []string{"down"}}, result(t, tap(t, m, "stop │")))
	assert.Equal(t, tea.QuitMsg{}, result(t, tap(t, m, "quit")))

	assert.NotNil(t, tap(t, m, "refresh"))
	assert.True(t, m.loading)
	// A second refresh waits for the first.
	assert.Nil(t, tap(t, m, "refresh"))
	m.Update(dashLoadedMsg{testDashData()})
	assert.False(t, m.loading)

	assert.Nil(t, tap(t, m, "+ new"))
	assert.Equal(t, dashPickRepo, m.mode)

	stopped := testDashData()
	stopped.VM.Status = "TERMINATED"
	m = testDashModel(stopped, 46, 30)
	assert.Equal(t, ranMsg{"", []string{"up"}}, result(t, tap(t, m, "wake")))
	assert.Equal(t, ranMsg{"", []string{"up"}}, result(t, press(m, "w")))
	assert.Nil(t, press(m, "s"))
}

func TestDashKeys(t *testing.T) {
	m := testDashModel(testDashData(), 46, 30)
	press(m, "up")
	assert.Equal(t, 0, m.sel)
	press(m, "down", "down", "down")
	assert.Equal(t, 2, m.sel)
	press(m, "k")
	assert.Equal(t, 1, m.sel)
	assert.Equal(t, ranMsg{"/src/cosmo", []string{"attach", "1217-0930"}}, result(t, press(m, "enter")))
	press(m, "j")
	assert.Equal(t, ranMsg{"/src/ground-control", []string{"attach", "rc-cleanup"}}, result(t, press(m, "enter")))

	assert.Equal(t, ranMsg{"/src/cosmo", []string{"attach", "fix-auth"}}, result(t, press(m, "1")))
	assert.Equal(t, 0, m.sel)
	assert.Nil(t, press(m, "9"))
	assert.Equal(t, ranMsg{"", []string{"down"}}, result(t, press(m, "s")))
	assert.Nil(t, press(m, "w"))
	assert.Equal(t, tea.QuitMsg{}, result(t, press(m, "q")))
	assert.Equal(t, tea.QuitMsg{}, result(t, press(m, "ctrl+c")))
}

func TestDashChildError(t *testing.T) {
	m := testDashModel(testDashData(), 46, 30)
	_, cmd := m.Update(dashDoneMsg{err: "terminals are attached to cosmo-a1b2c3-fix-auth; detach them or pass --force"})
	assert.NotNil(t, cmd)
	assert.True(t, m.loading)
	assert.Equal(t, []string{
		" terminals are attached to cosmo-a1b2c3-fix-",
		" auth; detach them or pass --force",
		"",
	}, screen(m)[2:5])
	// Esc dismisses it.
	press(m, "esc")
	assert.Equal(t, "", m.err)
}

func TestDashNewSession(t *testing.T) {
	m := testDashModel(testDashData(), 46, 30)
	press(m, "down", "down")
	press(m, "n")
	// The repository of the selected session comes first.
	assert.Equal(t, dashPickRepo, m.mode)
	assert.Equal(t, 1, m.opt)
	press(m, "esc")
	assert.Equal(t, dashList, m.mode)

	press(m, "n")
	assert.Nil(t, tap(t, m, "/src/ground-control"))
	assert.Equal(t, dashPickHarness, m.mode)
	press(m, "esc")
	assert.Equal(t, dashPickRepo, m.mode)
	press(m, "enter")
	assert.Equal(t, dashPickHarness, m.mode)

	assert.NotNil(t, tap(t, m, "Codex"))
	assert.Equal(t, dashName, m.mode)
	assert.Contains(t, screen(m), " starts from 1a2b3c4 Fix the token refresh")

	press(m, "run-1", "enter")
	assert.Equal(t, `invalid session name "run-1": use letters, digits, - and _ (not starting with run-)`, m.nameErr)
	assert.Equal(t, dashName, m.mode)
	m.name.SetValue("")
	press(m, "bench")
	assert.Equal(t, ranMsg{"/src/ground-control", []string{"codex", "bench"}}, result(t, tap(t, m, "start │")))
	assert.Equal(t, dashList, m.mode)

	// One repository: straight to the harness; an empty name takes the date.
	one := testDashData()
	one.Repos = one.Repos[:1]
	m = testDashModel(one, 46, 30)
	press(m, "n")
	assert.Equal(t, dashPickHarness, m.mode)
	press(m, "1")
	press(m, "esc")
	assert.Equal(t, dashPickHarness, m.mode)
	assert.Equal(t, 0, m.opt)
	press(m, "enter")
	assert.Equal(t, ranMsg{"/src/cosmo", []string{"claude"}}, result(t, press(m, "enter")))

	none := testDashData()
	none.Repos = nil
	m = testDashModel(none, 46, 30)
	press(m, "n")
	assert.Equal(t, dashList, m.mode)
	assert.Equal(t, "no repositories known yet: start a session in a checkout, or list it in repos in the config", m.err)
}

func TestDashScroll(t *testing.T) {
	data := testDashData()
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		data.Repos[1].Sessions = append(data.Repos[1].Sessions, dashSession{Name: "s-" + n, Status: "stopped", Harness: "shell"})
	}
	m := testDashModel(data, 46, 16)
	lines := screen(m)
	assert.Len(t, lines, 16)
	press(m, "9")
	assert.Equal(t, 8, m.sel)
	lines = screen(m)
	assert.Len(t, lines, 16)
	assert.True(t, slicesContainsPrefix(lines, " ┃ s-f"), strings.Join(lines, "\n"))
	// The buttons stay at the bottom.
	assert.Equal(t, " ╭───────╮ ╭─────────╮ ╭──────╮ ╭──────╮", lines[12])
	assert.Equal(t, " tap a session · ↑↓ enter · n new · q quit", lines[15])
	// A tap lands on the card drawn there.
	assert.Equal(t, ranMsg{"/src/ground-control", []string{"attach", "s-e"}}, result(t, tap(t, m, "s-e")))

	// Back at the top, the section header shows again.
	press(m, "1")
	assert.Equal(t, 0, m.offset)
	assert.Equal(t, " COSMO ──────────────────────────────────────", screen(m)[3])

	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	assert.Equal(t, 1, m.offset)
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 60})
	assert.Equal(t, 0, m.offset)
}

func slicesContainsPrefix(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

func TestDashGolden(t *testing.T) {
	data := testDashData()
	data.Repos = append(data.Repos, dashRepo{Name: "empty-0a0b0c", Root: "/src/empty"})
	m := testDashModel(data, 46, 24)
	content := m.View().Content
	got := ansi.Strip(content) + "\n"
	path := filepath.Join("testdata", "dash.golden")
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)

	// Every cell of the selected card, from its bar to its right edge, is on
	// the selected background.
	sgr := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	lines := strings.Split(content, "\n")
	for _, line := range lines[4:6] {
		require.True(t, strings.HasPrefix(line, " "), line)
		onBg, at := false, 1
		for _, loc := range append(sgr.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
			if text := line[at:max(loc[0], at)]; text != "" {
				assert.True(t, onBg, "%q is off the selected background in %q", text, line)
			}
			onBg = strings.Contains(line[loc[0]:loc[1]], "48;2;38;35;58")
			at = loc[1]
		}
		// A column of margin on each side.
		assert.Equal(t, 45, ansi.StringWidth(line))
	}
}

func TestApplyCache(t *testing.T) {
	c := dashCache{Repos: []dashRepo{
		{Name: "cosmo-a1b2c3", Sessions: []dashSession{{Name: "fix-auth", Status: "running"}, {Name: "old", Status: "exited"}}},
		{Name: "gone-000000", Sessions: []dashSession{{Name: "x", Status: "running"}}},
	}}
	d := dashData{Repos: []dashRepo{{Name: "cosmo-a1b2c3"}, {Name: "new-111111"}}}
	applyCache(&d, c, false)
	assert.Equal(t, []dashRepo{
		{Name: "cosmo-a1b2c3", Sessions: []dashSession{{Name: "fix-auth", Status: "stopped"}, {Name: "old", Status: "exited"}}},
		{Name: "new-111111"},
	}, d.Repos)
}

func TestDashTime(t *testing.T) {
	assert.Equal(t, "14:03", dashTime(time.Date(2026, 12, 17, 14, 3, 0, 0, time.Local), dashNow))
	assert.Equal(t, "Dec 16", dashTime(time.Date(2026, 12, 16, 23, 59, 0, 0, time.Local), dashNow))
	assert.Equal(t, "", dashTime(time.Time{}, dashNow))
}

func TestTailBuffer(t *testing.T) {
	var b tailBuffer
	_, _ = b.Write([]byte("spot: starting spot\r\nspot: terminals are attached to x; detach them or pass --force\n"))
	assert.Equal(t, "terminals are attached to x; detach them or pass --force", b.lastLine())
}
