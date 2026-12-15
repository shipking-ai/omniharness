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
// artifact; on the welcome and the prompt it reads like a log file.
func TestHomeFrameHasNoTimestamps(t *testing.T) {
	m := homeModel(t, 80, 24)
	m.chat(chatHarness, "strategy: direct — one clear task")
	frame := m.View()

	stamp := regexp.MustCompile(`\b\d{2}:\d{2}:\d{2}\b`)
	if stamp.MatchString(frame) {
		t.Fatalf("the frame stamped ordinary lines with a time:\n%s", frame)
	}
}

// Welcome block: a two-line mark, the name and version, then one dim line
// with the folder, the model and the gateway. Left aligned with a margin.
func TestHomeFrameHasWelcomeBlock(t *testing.T) {
	m := homeModel(t, 100, 30)
	frame := m.View()

	for _, want := range []string{
		"omniharness",
		version.Short(),
		"/work/project",
		"auto/best-coding",
		"http://127.0.0.1:20128",
	} {
		if !strings.Contains(frame, want) {
			t.Fatalf("welcome block does not show %q:\n%s", want, frame)
		}
	}

	markLines := 0
	for _, line := range frameLines(frame) {
		if strings.Contains(line, "█") {
			markLines++
			if !strings.HasPrefix(line, "  ") {
				t.Errorf("welcome mark has no left margin: %q", line)
			}
		}
	}
	if markLines != 2 {
		t.Fatalf("welcome mark is %d lines, want a two-line mark:\n%s", markLines, frame)
	}

	// The folder, the model and the gateway share one line under the mark.
	for _, line := range frameLines(frame) {
		if strings.Contains(line, "/work/project") {
			for _, want := range []string{"auto/best-coding", "http://127.0.0.1:20128"} {
				if !strings.Contains(line, want) {
					t.Errorf("the meta line %q does not also hold %q", line, want)
				}
			}
		}
	}
}

// The input is a real box: rounded border, the prompt inside it, placeholder
// dim, one hint line under it. It has a set maximum width and centres.
func TestHomeFrameHasInputBoxAndHint(t *testing.T) {
	for _, tc := range []struct {
		width   int
		maxBoxW int
		height  int
	}{
		{60, 60, 24},
		{80, 76, 24},
		{100, 76, 30},
		{140, 76, 40},
	} {
		m := homeModel(t, tc.width, tc.height)
		frame := m.View()
		checkFrameFits(t, frame, tc.width, tc.height)
		lines := frameLines(frame)

		topIdx, bottomIdx, inputIdx, hintIdx := -1, -1, -1, -1
		for i, line := range lines {
			trimmed := strings.TrimRight(line, " ")
			if strings.Contains(trimmed, "╭") && strings.Contains(trimmed, "╮") {
				topIdx = i
				left := len(trimmed) - len(strings.TrimLeft(trimmed, " "))
				bw := lipgloss.Width(strings.TrimLeft(trimmed, " "))
				if bw > tc.maxBoxW {
					t.Errorf("width %d: input box is %d columns, want at most %d", tc.width, bw, tc.maxBoxW)
				}
				right := tc.width - left - bw
				if left == 0 || right < 0 || absInt(left-right) > 1 {
					t.Errorf("width %d: input box is not centred: left=%d right=%d", tc.width, left, right)
				}
			}
			if strings.Contains(trimmed, "╰") && strings.Contains(trimmed, "╯") {
				bottomIdx = i
			}
			if strings.Contains(trimmed, "describe a task") {
				inputIdx = i
				if !strings.HasPrefix(strings.TrimLeft(trimmed, " "), "│") {
					t.Errorf("width %d: the prompt is not inside the box: %q", tc.width, trimmed)
				}
				if !strings.HasSuffix(trimmed, "│") {
					t.Errorf("width %d: the prompt line has no right border: %q", tc.width, trimmed)
				}
				if !strings.Contains(trimmed, "> ") {
					t.Errorf("width %d: the prompt line has no prompt marker: %q", tc.width, trimmed)
				}
			}
			if strings.Contains(line, "? for shortcuts") {
				hintIdx = i
				if !strings.Contains(line, "/ commands") {
					t.Errorf("width %d: the hint line %q does not hold both hints", tc.width, line)
				}
			}
		}
		if topIdx < 0 || bottomIdx < 0 || inputIdx < 0 {
			t.Fatalf("width %d: no input box with a prompt:\n%s", tc.width, frame)
		}
		if hintIdx < 0 {
			t.Fatalf("width %d: no hint line under the input:\n%s", tc.width, frame)
		}
		if inputIdx != topIdx+1 || bottomIdx != topIdx+2 {
			t.Errorf("width %d: box rows are not top=%d input=%d bottom=%d", tc.width, topIdx, inputIdx, bottomIdx)
		}
		if hintIdx != bottomIdx+1 {
			t.Errorf("width %d: hint is at row %d, want one under the box at row %d", tc.width, hintIdx, bottomIdx+1)
		}
	}
}

// One status bar on the last row: model, route, quota headroom, key, joined
// with a middle dot. It never wraps, and it shortens inside the width.
func TestStatusBarIsOneLineOnTheLastRow(t *testing.T) {
	for _, tc := range []struct {
		width         int
		height        int
		wantFullQuota bool
	}{
		{60, 24, false},
		{80, 24, true},
		{100, 24, true},
		{140, 40, true},
	} {
		m := homeModel(t, tc.width, tc.height)
		frame := m.View()
		checkFrameFits(t, frame, tc.width, tc.height)

		status := strings.TrimRight(lastFrameLine(frame), " ")
		for _, want := range []string{"auto/best-coding", "via cursor", "key_c2b2"} {
			if !strings.Contains(status, want) {
				t.Errorf("width %d: status bar does not show %q: %q", tc.width, want, status)
			}
		}
		if !strings.Contains(status, " · ") {
			t.Errorf("width %d: status items are not joined with a middle dot: %q", tc.width, status)
		}
		if strings.Contains(status, "ai_credits") || strings.Contains(status, "quota ") || strings.Contains(status, "0/0") {
			t.Errorf("width %d: status bar uses the raw quota words: %q", tc.width, status)
		}
		if tc.wantFullQuota {
			for _, want := range []string{"chat 0/200", "credits unlimited"} {
				if !strings.Contains(status, want) {
					t.Errorf("width %d: status bar truncated a quota that fits (%q): %q", tc.width, want, status)
				}
			}
		} else if !strings.Contains(status, "chat 0/") || !strings.Contains(status, "…") {
			t.Errorf("width %d: quota was shortened without an ellipsis: %q", tc.width, status)
		}
	}
}

// Long values are cut with an ellipsis and short labels drop off; the frame
// still has the exact height and no line is wider than the terminal.
func TestHomeFrameHoldsLongValuesAtNarrowWidths(t *testing.T) {
	for _, w := range []int{40, 60} {
		m := homeModel(t, w, 24)
		m.cfg.Policy.WorkspaceRoot = "/very/long/workspace/path/that/keeps/going/and/going/for/a/while/project"
		m.cfg.Models.Default = "provider/very-long-model-name-that-does-not-fit-in-the-status-bar-at-all"
		m.lastProvider = "some-really-long-provider-name"
		m.quotaLine = "quota chat 0/200 · ai_credits unlimited and more words here"
		frame := m.View()
		checkFrameFits(t, frame, w, 24)

		status := strings.TrimRight(lastFrameLine(frame), " ")
		if !strings.Contains(status, "key_c2b2") {
			t.Errorf("width %d: the key dropped off before the long model: %q", w, status)
		}
		if !strings.Contains(status, "…") {
			t.Errorf("width %d: long values are not marked with an ellipsis: %q", w, status)
		}
	}
}

// Every width gets the same frame height, including after a reply is on
// screen: nothing pushes the status bar off the last row.
func TestFrameKeepsLayoutAfterChatLines(t *testing.T) {
	for _, w := range []int{60, 80, 140} {
		m := homeModel(t, w, 24)
		m.chat(chatUser, "fix the failing test in ./internal/task and show me what changed")
		m.chat(chatHarness, "strategy: direct — one clear task")
		m.chat(chatResult, strings.Repeat("a long result line that has to wrap or clip ", 5))
		frame := m.View()
		checkFrameFits(t, frame, w, 24)
		status := strings.TrimRight(lastFrameLine(frame), " ")
		if !strings.Contains(status, "auto/best-coding") && !strings.Contains(status, "provider/") {
			t.Errorf("width %d: status bar is not on the last row after chat lines: %q", w, status)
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
