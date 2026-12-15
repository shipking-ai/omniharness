package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/task"
)

// modeOption is one entry on the home mode dial and in the /mode help.
type modeOption struct {
	Mode task.Mode
	Hint string
}

// modeOrder is the cycle Ctrl+E follows. It matches the npm TUI and the docs.
var modeOrder = []task.Mode{task.ModePlan, task.ModeBuild, task.ModeResearch, task.ModeCrazy}

// modeOptions carries the one-line description shown under the home dial.
// The Go TUI does not auto-approve calls in crazy mode, so its description
// says what it actually does rather than repeating the npm TUI's fan-out claim.
var modeOptions = []modeOption{
	{Mode: task.ModePlan, Hint: "map the work, change nothing"},
	{Mode: task.ModeBuild, Hint: "implement, verify, repair"},
	{Mode: task.ModeResearch, Hint: "read and explain, touch nothing"},
	{Mode: task.ModeCrazy, Hint: "work autonomously until done"},
}

// currentMode returns the active mode, defaulting to build for a zero state.
func (m *Model) currentMode() task.Mode {
	if m.mode == "" {
		return task.ModeBuild
	}
	return m.mode
}

// cycleMode advances Ctrl+E through plan → build → research → crazy → plan.
func (m *Model) cycleMode() {
	cur := m.currentMode()
	idx := 0
	for i, mode := range modeOrder {
		if mode == cur {
			idx = i
			break
		}
	}
	m.mode = modeOrder[(idx+1)%len(modeOrder)]
}

// setMode applies a named mode, reporting whether the name was valid.
func (m *Model) setMode(name string) bool {
	mode, ok := task.ParseMode(name)
	if !ok {
		return false
	}
	m.mode = mode
	return true
}

// modeHint is the short mode readout in the bottom hint row.
func (m *Model) modeHint() string {
	return "mode " + string(m.currentMode()) + "  ·  Ctrl+E"
}

// modeDescription is the one-line explanation for a mode.
func modeDescription(mode task.Mode) string {
	for _, opt := range modeOptions {
		if opt.Mode == mode {
			return opt.Hint
		}
	}
	return ""
}

// modeStyle gives each working mode its own accent, matching the npm TUI's
// role mapping with the Go palette: plan accent, build success, research
// warning, crazy error.
func (m *Model) modeStyle(mode task.Mode) lipgloss.Style {
	switch mode {
	case task.ModePlan:
		return m.styles.accent
	case task.ModeBuild:
		return m.styles.ok
	case task.ModeResearch:
		return m.styles.warn
	case task.ModeCrazy:
		return m.styles.err
	default:
		return m.styles.accent
	}
}

// modeDialLines draws the home-screen mode dial: the four modes with the
// active one marked in its mode colour, the Ctrl+E key hint when it fits, and
// the active mode's one-line description below it.
func (m *Model) modeDialLines() []string {
	w := m.frameWidth()
	cur := m.currentMode()

	var b strings.Builder
	b.WriteString(m.styles.muted.Render("mode  "))
	for i, opt := range modeOptions {
		if i > 0 {
			b.WriteString("  ")
		}
		label := string(opt.Mode)
		if opt.Mode == cur {
			b.WriteString(m.modeStyle(opt.Mode).Render("▸ " + label))
		} else {
			b.WriteString(m.styles.muted.Render(label))
		}
	}
	const key = "   Ctrl+E"
	if lipgloss.Width(b.String())+lipgloss.Width(key) <= w-1 {
		b.WriteString(m.styles.muted.Render(key))
	}
	first := " " + clipStyled(b.String(), maxInt(1, w-1))

	desc := "      " + modeDescription(cur)
	second := " " + m.styles.muted.Render(clipLine(desc, maxInt(1, w-1)))
	return []string{first, second}
}
