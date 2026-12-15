package tui

import (
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/version"
)

// homeModel is the home screen with real values: a folder, a model, an
// endpoint, a key, a route and a quota line, so the layout is tested with the
// data it actually has to hold.
func homeModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m, _ := newTestModel(t)
	m.width, m.height = w, h
	m.cfg.Policy.WorkspaceRoot = "/work/project"
	m.cfg.Models.Default = "auto/best-coding"
	m.cfg.OmniRoute.Endpoint = "http://127.0.0.1:20128"
	m.cfg.OmniRoute.APIKey = "sk-test-0000c2b2"
	m.lastProvider = "cursor"
	m.quotaLine = "quota chat 0/200 · ai_credits unlimited"
	return m
}

func frameLines(frame string) []string { return strings.Split(frame, "\n") }

func lastFrameLine(frame string) string {
	lines := frameLines(frame)
	return lines[len(lines)-1]
}

// statusRow returns the trimmed status row above the composer: the line with
// the ● badge.
func statusRow(frame string) string {
	for _, line := range plainLines(frame) {
		if strings.Contains(line, "● ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func checkFrameFits(t *testing.T, frame string, w, h int) {
	t.Helper()
	lines := frameLines(frame)
	if len(lines) != h {
		t.Fatalf("width %d: frame has %d lines, want exactly %d (a line wrapped):\n%s", w, len(lines), h, frame)
	}
	for i, line := range lines {
		if got := lipgloss.Width(line); got > w {
			t.Fatalf("width %d: line %d is %d columns wide: %q", w, i, got, line)
		}
	}
}

// Ordinary lines do not carry a wall-clock stamp. A timestamp is a log
// artifact; on the welcome banner and the prompt it reads like a log file.
func TestHomeFrameHasNoTimestamps(t *testing.T) {
	m := homeModel(t, 80, 24)
	m.chat(chatHarness, "strategy: direct — one clear task")
	frame := m.View()

	stamp := regexp.MustCompile(`\b\d{2}:\d{2}:\d{2}\b`)
	if stamp.MatchString(plain(frame)) {
		t.Fatalf("the frame stamped ordinary lines with a time:\n%s", frame)
	}
}

// Welcome banner: a full-width rounded box with the title in the top border
// and a tips pane beside the identity pane.
func TestHomeFrameHasBanner(t *testing.T) {
	m := homeModel(t, 100, 30)
	frame := m.View()
	lines := plainLines(frame)

	for _, want := range []string{
		"omniharness", version.Short(), "/work/project", "auto/best-coding",
		"Tips for getting started", "What's new",
	} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Fatalf("the banner does not show %q:\n%s", want, frame)
		}
	}
	top := findLine(lines, "╭─── omniharness")
	if top < 0 {
		t.Fatalf("no rounded banner with the embedded title:\n%s", frame)
	}
	if got := lipgloss.Width(strings.TrimRight(lines[top], " ")); got != 100 {
		t.Errorf("banner top border is %d columns, want full width 100: %q", got, lines[top])
	}
	// The two-line mark lives inside the left pane of the box.
	markLines := 0
	for _, line := range lines[top:] {
		if strings.Contains(line, "█") {
			markLines++
			if !strings.HasPrefix(line, "│") {
				t.Errorf("banner mark is outside the left pane: %q", line)
			}
		}
	}
	if markLines != 2 {
		t.Errorf("banner mark is %d lines, want a two-line mark:\n%s", markLines, frame)
	}
}

// The composer is two full-width rules with ❯ and the placeholder between
// them, the hint row underneath and the status row above.
func TestHomeFrameHasComposerRulesAndHint(t *testing.T) {
	for _, tc := range []struct {
		width  int
		height int
	}{
		{60, 24},
		{80, 24},
		{100, 30},
		{140, 40},
	} {
		m := homeModel(t, tc.width, tc.height)
		frame := m.View()
		checkFrameFits(t, frame, tc.width, tc.height)
		lines := plainLines(frame)

		topIdx, bottomIdx, inputIdx, hintIdx, statusIdx := -1, -1, -1, -1, -1
		for i, line := range lines {
			trimmed := strings.TrimRight(line, " ")
			if strings.Trim(trimmed, "─") == "" && lipgloss.Width(trimmed) == tc.width {
				if topIdx < 0 {
					topIdx = i
				} else {
					bottomIdx = i
				}
			}
			if strings.Contains(line, "describe a task") {
				inputIdx = i
			}
			if strings.Contains(line, "? for shortcuts") {
				hintIdx = i
			}
			if strings.Contains(line, "● auto/best-coding") && statusIdx < 0 {
				statusIdx = i
			}
		}
		if topIdx < 0 || bottomIdx < 0 || inputIdx < 0 || hintIdx < 0 || statusIdx < 0 {
			t.Fatalf("width %d: missing composer rows (top=%d input=%d bottom=%d hint=%d status=%d):\n%s",
				tc.width, topIdx, inputIdx, bottomIdx, hintIdx, statusIdx, frame)
		}
		if inputIdx != topIdx+1 || bottomIdx != topIdx+2 {
			t.Errorf("width %d: composer rows are not rule=%d input=%d rule=%d", tc.width, topIdx, inputIdx, bottomIdx)
		}
		if !strings.Contains(lines[inputIdx], "❯ ") {
			t.Errorf("width %d: prompt row has no ❯: %q", tc.width, lines[inputIdx])
		}
		if hintIdx != bottomIdx+1 {
			t.Errorf("width %d: hint is at row %d, want one under the bottom rule at row %d", tc.width, hintIdx, bottomIdx+1)
		}
		if !strings.Contains(lines[hintIdx], "/ commands") {
			t.Errorf("width %d: hint row does not hold both hints: %q", tc.width, lines[hintIdx])
		}
		if statusIdx >= topIdx {
			t.Errorf("width %d: status row at %d is not above the composer rule at %d", tc.width, statusIdx, topIdx)
		}
	}
}

// One right-aligned status row above the composer: ● model, route, quota
// headroom and key joined with a middle dot. The bottom row is hints only.
func TestStatusRowAboveComposer(t *testing.T) {
	for _, tc := range []struct {
		width         int
		height        int
		wantFullRoute bool
	}{
		{60, 24, false},
		{80, 24, true},
		{100, 24, true},
		{140, 40, true},
	} {
		m := homeModel(t, tc.width, tc.height)
		frame := m.View()
		checkFrameFits(t, frame, tc.width, tc.height)

		status := statusRow(frame)
		if status == "" {
			t.Fatalf("width %d: no status row with the ● badge:\n%s", tc.width, frame)
		}
		if !strings.Contains(status, "auto/best-coding") {
			t.Errorf("width %d: status row does not show the model: %q", tc.width, status)
		}
		if tc.wantFullRoute {
			for _, want := range []string{"via cursor", "key_c2b2", "chat 0/200", "credits unlimited"} {
				if !strings.Contains(status, want) {
					t.Errorf("width %d: status row does not show %q: %q", tc.width, want, status)
				}
			}
		} else if !strings.Contains(status, "credits unlimited") {
			t.Errorf("width %d: the quota headroom dropped before optional items: %q", tc.width, status)
		}
		if !strings.Contains(status, " · ") {
			t.Errorf("width %d: status items are not joined with a middle dot: %q", tc.width, status)
		}
		if strings.Contains(status, "ai_credits") || strings.Contains(status, "quota ") || strings.Contains(status, "0/0") {
			t.Errorf("width %d: status row uses the raw quota words: %q", tc.width, status)
		}

		last := strings.TrimSpace(lastFrameLine(plain(frame)))
		if strings.Contains(last, "key_c2b2") || strings.Contains(last, "credits unlimited") {
			t.Errorf("width %d: the bottom row still carries status items: %q", tc.width, last)
		}
	}
}

// Long values are cut with an ellipsis and lower-priority items drop off; the
// frame still has the exact height and no line is wider than the terminal.
func TestHomeFrameHoldsLongValuesAtNarrowWidths(t *testing.T) {
	for _, w := range []int{40, 60} {
		m := homeModel(t, w, 24)
		m.cfg.Policy.WorkspaceRoot = "/very/long/workspace/path/that/keeps/going/and/going/for/a/while/project"
		m.cfg.Models.Default = "provider/very-long-model-name-that-does-not-fit-in-the-status-bar-at-all"
		m.lastProvider = "some-really-long-provider-name"
		m.quotaLine = "quota chat 0/200 · ai_credits unlimited and more words here"
		frame := m.View()
		checkFrameFits(t, frame, w, 24)

		status := statusRow(frame)
		if status == "" {
			t.Fatalf("width %d: no status row:\n%s", w, frame)
		}
		if !strings.Contains(status, "…") {
			t.Errorf("width %d: long values are not marked with an ellipsis: %q", w, status)
		}
	}
}

// Every width gets the same frame height, including after a reply is on
// screen: nothing pushes the composer off the last rows.
func TestFrameKeepsLayoutAfterChatLines(t *testing.T) {
	for _, w := range []int{60, 80, 140} {
		m := homeModel(t, w, 24)
		m.chat(chatUser, "fix the failing test in ./internal/task and show me what changed")
		m.chat(chatHarness, "strategy: direct — one clear task")
		m.chat(chatResult, strings.Repeat("a long result line that has to wrap or clip ", 5))
		frame := m.View()
		checkFrameFits(t, frame, w, 24)
		if statusRow(frame) == "" {
			t.Errorf("width %d: status row is not on screen after chat lines:\n%s", w, frame)
		}
		last := strings.TrimSpace(lastFrameLine(plain(frame)))
		if !strings.Contains(last, "? for shortcuts") {
			t.Errorf("width %d: the hint row is not on the last row after chat lines: %q", w, last)
		}
	}
}

// The global keys work while the home prompt has focus: that is the state
// everyone starts in.
func TestHomeKeysWorkWithInputFocused(t *testing.T) {
	t.Run("ctrl+o opens the picker", func(t *testing.T) {
		m, _ := newTestModel(t)
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyCtrlO})
		if m2.overlay != OverlayModelPicker {
			t.Fatalf("overlay = %v, want the model picker", m2.overlay)
		}
	})
	t.Run("ctrl+a opens sessions", func(t *testing.T) {
		m, _ := newTestModel(t)
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyCtrlA})
		if m2.overlay != OverlaySessions {
			t.Fatalf("overlay = %v, want sessions", m2.overlay)
		}
	})
	t.Run("ctrl+k starts key entry", func(t *testing.T) {
		m, _ := newTestModel(t)
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyCtrlK})
		if !m2.keyInput || !m2.inputFocused {
			t.Fatalf("ctrl+k: keyInput=%v inputFocused=%v, want key entry", m2.keyInput, m2.inputFocused)
		}
	})
	t.Run("? opens help on an empty prompt", func(t *testing.T) {
		m, _ := newTestModel(t)
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		if m2.overlay != OverlayHelp {
			t.Fatalf("overlay = %v, want help", m2.overlay)
		}
	})
	t.Run("? types into a non-empty prompt", func(t *testing.T) {
		m, _ := newTestModel(t)
		m.input.Focus()
		m.input.SetValue("why")
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		if m2.overlay != OverlayNone {
			t.Fatalf("overlay = %v, want the prompt still active", m2.overlay)
		}
		if !strings.Contains(m2.input.Value(), "?") {
			t.Fatalf("input = %q, want the typed question mark", m2.input.Value())
		}
	})
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
