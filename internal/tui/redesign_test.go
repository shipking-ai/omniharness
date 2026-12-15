package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/event"
	"omniharness/internal/task"
	"omniharness/internal/version"
)

var ansiCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(frame string) string { return ansiCode.ReplaceAllString(frame, "") }

func plainLines(frame string) []string { return strings.Split(plain(frame), "\n") }

func findLine(lines []string, contains string) int {
	for i, l := range lines {
		if strings.Contains(l, contains) {
			return i
		}
	}
	return -1
}

func bullet() string { return assistantBullet() }

// The welcome banner is a full-width rounded box with the title embedded in
// the top border, split into a left identity pane and a right tips pane.
func TestBannerAt80And140Columns(t *testing.T) {
	for _, w := range []int{80, 140} {
		m := homeModel(t, w, 32)
		frame := m.View()
		checkFrameFits(t, frame, w, 32)
		lines := plainLines(frame)

		top := findLine(lines, "╭─── omniharness")
		if top < 0 {
			t.Fatalf("width %d: no rounded banner with an embedded title:\n%s", w, strings.Join(lines, "\n"))
		}
		if got := lipgloss.Width(strings.TrimRight(lines[top], " ")); got != w {
			t.Fatalf("width %d: banner top border is %d columns, want full width %d: %q", w, got, w, lines[top])
		}
		if !strings.Contains(lines[top], version.Short()) {
			t.Errorf("width %d: banner title does not carry the version %q: %q", w, version.Short(), lines[top])
		}
		// The box closes with a matching full-width bottom border.
		bottom := -1
		for i := top + 1; i < len(lines); i++ {
			if strings.HasPrefix(lines[i], "╰") && strings.Contains(lines[i], "╯") {
				bottom = i
				break
			}
		}
		if bottom < 0 {
			t.Fatalf("width %d: banner has no bottom border:\n%s", w, strings.Join(lines, "\n"))
		}
		if got := lipgloss.Width(strings.TrimRight(lines[bottom], " ")); got != w {
			t.Errorf("width %d: banner bottom border is %d columns, want %d", w, got, w)
		}

		box := strings.Join(lines[top:bottom+1], "\n")
		for _, want := range []string{
			"Tips for getting started", "Ctrl+O picks a model", "/ for commands", "What's new",
			"/work/project", "auto/best-coding", "█",
		} {
			if !strings.Contains(box, want) {
				t.Errorf("width %d: banner does not show %q:\n%s", w, want, box)
			}
		}
		// An internal dim divider splits the identity pane from the tips pane.
		split := false
		for _, l := range lines[top+1 : bottom] {
			if strings.HasPrefix(l, "│") && strings.Count(l, "│") >= 3 {
				split = true
				break
			}
		}
		if !split {
			t.Errorf("width %d: banner has no internal pane divider:\n%s", w, box)
		}
		// The old floating text block is gone: no bare title line outside the box.
		for i, l := range lines {
			if i < top || i > bottom {
				trimmed := strings.TrimSpace(l)
				if trimmed == "omniharness "+version.Short() || strings.HasPrefix(trimmed, "█▀█") {
					t.Errorf("width %d: the old floating welcome block is still on screen: %q", w, trimmed)
				}
			}
		}
	}
}

// The composer is two full-width rules with ❯ and the placeholder between
// them. The status row sits above them on the right, the hints below.
func TestComposerRulesStatusRowAndHints(t *testing.T) {
	for _, w := range []int{60, 80, 100, 140} {
		m := homeModel(t, w, 30)
		frame := m.View()
		checkFrameFits(t, frame, w, 30)
		lines := plainLines(frame)

		rule := strings.Repeat("─", w)
		var rules []int
		for i, l := range lines {
			if strings.TrimRight(l, " ")+strings.Repeat(" ", w-len([]rune(strings.TrimRight(l, " ")))) == l && strings.TrimSpace(l) == strings.TrimRight(rule, " ") {
				rules = append(rules, i)
			}
			if strings.Repeat("─", w) == strings.TrimRight(l, " ") {
				if len(rules) == 0 || rules[len(rules)-1] != i {
					rules = append(rules, i)
				}
			}
		}
		// A rule is a line made only of box-drawing horizontal characters.
		rules = nil
		for i, l := range lines {
			trimmed := strings.TrimRight(l, " ")
			if trimmed != "" && strings.Trim(trimmed, "─") == "" && lipgloss.Width(trimmed) == w {
				rules = append(rules, i)
			}
		}
		if len(rules) != 2 {
			t.Fatalf("width %d: found %d full-width composer rules, want 2:\n%s", w, len(rules), strings.Join(lines, "\n"))
		}
		topRule, bottomRule := rules[0], rules[1]
		if bottomRule != topRule+2 {
			t.Errorf("width %d: composer input is not one row between the rules (rules at %d and %d)", w, topRule, bottomRule)
		}
		inputLine := lines[topRule+1]
		if !strings.Contains(inputLine, "❯ ") {
			t.Errorf("width %d: composer prompt line has no ❯: %q", w, inputLine)
		}
		if !strings.Contains(inputLine, "describe a task") {
			t.Errorf("width %d: composer has no placeholder: %q", w, inputLine)
		}

		// Status row: right-aligned above the top rule, with the ● badge.
		statusIdx := findLine(lines, "● auto/best-coding")
		if statusIdx < 0 {
			t.Fatalf("width %d: no status row with the ● badge above the composer:\n%s", w, strings.Join(lines, "\n"))
		}
		if statusIdx >= topRule {
			t.Errorf("width %d: status row at %d is not above the composer rule at %d", w, statusIdx, topRule)
		}
		status := strings.TrimRight(lines[statusIdx], " ")
		if !strings.Contains(status, "credits unlimited") {
			t.Errorf("width %d: status row does not show the quota headroom: %q", w, status)
		}
		lead := len(status) - len(strings.TrimLeft(status, " "))
		if lead == 0 {
			t.Errorf("width %d: status row is not right-aligned: %q", w, status)
		}

		// Hint row under the bottom rule, and it is the last row: no status
		// items on the bottom row.
		hintIdx := findLine(lines, "? for shortcuts")
		if hintIdx < 0 {
			t.Fatalf("width %d: no hint row under the composer:\n%s", w, strings.Join(lines, "\n"))
		}
		if hintIdx <= bottomRule {
			t.Errorf("width %d: hint row at %d is not under the bottom rule at %d", w, hintIdx, bottomRule)
		}
		if !strings.Contains(lines[hintIdx], "/ commands") {
			t.Errorf("width %d: hint row does not name / commands: %q", w, lines[hintIdx])
		}
		if strings.Contains(lines[hintIdx], "auto/best-coding") && w < 200 {
			// model belongs to the status row, not the bottom hint row
			t.Errorf("width %d: the bottom row still carries status items: %q", w, lines[hintIdx])
		}
	}
}

// Transcript rows: a dim > gutter for the user, a coloured bullet with a
// hanging indent for the assistant, no result tag.
func TestTranscriptGuttersAndHangingIndent(t *testing.T) {
	m := turnModel(t, 80, 30)
	const answer = "Hello! I'm ready to help you with whatever you need. What would you like me to do today? Tell me about the project you are working on."
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79, Latency: 1600 * time.Millisecond},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	frame := m.View()
	checkFrameFits(t, frame, 80, 30)
	lines := plainLines(frame)

	userIdx := findLine(lines, "> hi")
	if userIdx < 0 {
		t.Fatalf("no > gutter for the user row:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(lines[userIdx], "> hi") {
		t.Errorf("the user gutter is not at the left edge: %q", lines[userIdx])
	}

	// The assistant text starts with the bullet in the accent colour and wraps
	// with a two-column hanging indent under the text.
	answerIdx := findLine(lines, bullet()+" Hello!")
	if answerIdx < 0 {
		t.Fatalf("the answer does not start with the %s bullet:\n%s", bullet(), strings.Join(lines, "\n"))
	}
	wrapped := wrapPlain(answer, 78)
	if len(wrapped) < 2 {
		t.Fatalf("the test answer did not wrap at 80 columns: %q", wrapped)
	}
	for i := 1; i < len(wrapped); i++ {
		if !strings.HasPrefix(lines[answerIdx+i], "  "+wrapped[i]) {
			t.Errorf("continuation line %d is not hanging-indented under the text: %q", i, lines[answerIdx+i])
		}
	}
	if strings.Contains(strings.Join(lines, "\n"), "result") {
		t.Errorf("the transcript still prints a result tag:\n%s", strings.Join(lines, "\n"))
	}
}

// Tool calls read as ⏺ Bash(cmd); the result hangs below with the ⎿ connector
// and extra output lines collapse behind ctrl+o to expand.
func TestToolRowsCollapseAndExpand(t *testing.T) {
	m := turnModel(t, 100, 30)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "run the tests"},
		&event.ToolRequestedData{Tool: "shell", Command: "npm test", Risk: "high"},
		&event.ToolFinishedData{Tool: "shell", Status: "completed", Output: "line one\nline two\nline three"},
	)
	lines := plainLines(m.View())

	toolIdx := findLine(lines, bullet()+" Bash(npm test)")
	if toolIdx < 0 {
		t.Fatalf("no tool call row for Bash(npm test):\n%s", strings.Join(lines, "\n"))
	}
	resultIdx := toolIdx + 1
	if resultIdx >= len(lines) {
		t.Fatalf("no tool result row below the call")
	}
	if !strings.HasPrefix(lines[resultIdx], "  ⎿  line one") {
		t.Errorf("tool result row is not the ⎿ connector with the first line: %q", lines[resultIdx])
	}
	if !strings.Contains(lines[resultIdx], "(ctrl+o to expand)") {
		t.Errorf("collapsed result does not say ctrl+o to expand: %q", lines[resultIdx])
	}
	if strings.Contains(strings.Join(lines, "\n"), "line two") {
		t.Errorf("extra output lines are not collapsed:\n%s", strings.Join(lines, "\n"))
	}

	// Ctrl+O expands the collapsed tool output.
	m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyCtrlO})
	expanded := strings.Join(plainLines(m2.View()), "\n")
	if !strings.Contains(expanded, "line two") || !strings.Contains(expanded, "line three") {
		t.Fatalf("ctrl+o did not expand the tool result:\n%s", expanded)
	}
	if strings.Contains(expanded, "(ctrl+o to expand)") {
		t.Errorf("expanded output still shows the expand hint:\n%s", expanded)
	}
}

// One accent spinner row with a whimsical gerund ticks while working and is
// replaced in the same place by a past-tense summary line when the turn ends.
func TestSpinnerRowBecomesPastTenseSummary(t *testing.T) {
	m := turnModel(t, 100, 24)
	m = applyEvents(t, m, &event.TaskCreatedData{Prompt: "hi"})
	m.turnStart = time.Now().Add(-42 * time.Second)
	m = applyEvents(t, m, &event.ModelRequestedData{Model: "auto/best-coding"})
	frame := plainLines(m.View())
	spinIdx := findLine(frame, "Pondering")
	if spinIdx < 0 {
		t.Fatalf("no whimsical working row:\n%s", strings.Join(frame, "\n"))
	}
	spinLine := frame[spinIdx]
	if !strings.Contains(spinLine, "Pondering…") || !strings.Contains(spinLine, "(esc to interrupt · 42s") {
		t.Errorf("working row does not have the Claude shape: %q", spinLine)
	}
	if !strings.HasPrefix(strings.TrimSpace(spinLine), "✻") {
		t.Errorf("working row does not start with a spinner glyph: %q", spinLine)
	}
	if n := strings.Count(strings.Join(frame, "\n"), "esc to interrupt"); n != 1 {
		t.Errorf("working row appears %d times, want 1", n)
	}
	// A tick advances the ping-pong spinner frame.
	m, _ = update(t, m, tickMsg(time.Now()))
	afterTick := plainLines(m.View())
	spinLine2 := afterTick[findLine(afterTick, "Pondering")]
	if spinLine2 == spinLine {
		t.Errorf("the spinner did not animate on tick: %q", spinLine2)
	}
	if strings.HasPrefix(strings.TrimSpace(spinLine2), "✻") {
		t.Errorf("the spinner glyph did not move on tick: %q", spinLine2)
	}

	// Completion replaces the spinner row in the same place.
	m = applyEvents(t, m,
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79, Latency: 1600 * time.Millisecond},
		&event.TaskCompletedData{Summary: "Hi!", Output: "Hi!"},
	)
	m, _ = update(t, m, taskDoneMsg{Task: &task.Task{Status: task.StatusCompleted, Result: &task.Result{Summary: "Hi!", Output: "Hi!"}}})
	done := strings.Join(plainLines(m.View()), "\n")
	if strings.Contains(done, "esc to interrupt") || strings.Contains(done, "Pondering") {
		t.Errorf("the working row outlived the turn:\n%s", done)
	}
	summaryIdx := findLine(plainLines(m.View()), "✻ Worked for ")
	if summaryIdx < 0 {
		t.Fatalf("no past-tense summary row:\n%s", done)
	}
	if n := strings.Count(done, "Worked for"); n != 1 {
		t.Errorf("the summary row appears %d times, want 1", n)
	}
	summary := plainLines(m.View())[summaryIdx]
	if !strings.Contains(summary, "1.6k in · 79 out") {
		t.Errorf("summary row does not show readable tokens: %q", summary)
	}
	if strings.Contains(done, "model reply") && !strings.Contains(done, "strategy:") {
		t.Errorf("the route line is printed outside verbose mode:\n%s", done)
	}
}

// A second model call in the same turn shows the measured tokens on the
// working row.
func TestWorkingRowShowsMeasuredTokens(t *testing.T) {
	m := turnModel(t, 100, 24)
	m.turnStart = time.Now().Add(-5 * time.Second)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.ModelRequestedData{Model: "auto/best-coding"},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1000, TokensOut: 200},
		&event.ModelRequestedData{Model: "auto/best-coding"},
	)
	frame := strings.Join(plainLines(m.View()), "\n")
	if !strings.Contains(frame, "1.2k tokens") {
		t.Fatalf("working row does not show the measured token total:\n%s", frame)
	}
	if !strings.Contains(frame, "esc to interrupt") {
		t.Fatalf("working row is not shown during the second call:\n%s", frame)
	}
}

// Typing / at an empty prompt opens a filtered menu above the composer.
// Arrows choose, Enter runs the choice, Esc closes.
func TestSlashMenuFilterAndSelection(t *testing.T) {
	fresh := func() *Model {
		m, _ := newTestModel(t)
		m.width, m.height = 100, 30
		m.input.Focus()
		return m
	}
	press := func(m *Model, key string) *Model {
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		return m2
	}

	m := press(fresh(), "/")
	lines := plainLines(m.View())
	composerRule := findLine(lines, strings.Repeat("─", 100))
	for _, want := range []string{"/help", "/model", "/sessions", "/usage", "/clear", "/quit"} {
		idx := findLine(lines, want)
		if idx < 0 {
			t.Fatalf("the / menu does not list %s:\n%s", want, strings.Join(lines, "\n"))
		}
		if composerRule >= 0 && idx > composerRule {
			t.Errorf("menu entry %s is below the composer rule at %d", want, composerRule)
		}
	}

	m2 := press(press(m, "m"), "o")
	filtered := strings.Join(plainLines(m2.View()), "\n")
	if !strings.Contains(filtered, "/model") {
		t.Errorf("typing /mo lost /model:\n%s", filtered)
	}
	for _, gone := range []string{"/help", "/sessions", "/usage", "/clear", "/quit"} {
		if strings.Contains(filtered, gone) {
			t.Errorf("typing /mo did not filter out %s:\n%s", gone, filtered)
		}
	}

	// Enter runs the selected entry: /model opens the picker.
	m3, _ := update(t, m2, tea.KeyMsg{Type: tea.KeyEnter})
	if m3.overlay != OverlayModelPicker {
		t.Fatalf("enter on /model opened overlay %v, want the model picker", m3.overlay)
	}
	if m3.input.Value() != "" {
		t.Errorf("the picked command is still in the prompt: %q", m3.input.Value())
	}

	// Down moves the selection: on a fresh menu, one Down lands on /model.
	m4 := press(fresh(), "/")
	m4, _ = update(t, m4, tea.KeyMsg{Type: tea.KeyDown})
	menu := strings.Join(plainLines(m4.View()), "\n")
	if !strings.Contains(menu, "❯ /model") {
		t.Errorf("down did not select /model:\n%s", menu)
	}

	// Esc closes the menu and clears the prompt.
	m5 := press(fresh(), "/")
	m5, _ = update(t, m5, tea.KeyMsg{Type: tea.KeyEsc})
	closed := strings.Join(plainLines(m5.View()), "\n")
	if strings.Contains(closed, "/quit") || strings.Contains(closed, "/usage") {
		t.Errorf("esc did not close the / menu:\n%s", closed)
	}
	if m5.input.Value() != "" {
		t.Errorf("esc left the / in the prompt: %q", m5.input.Value())
	}
}

// /clear empties the transcript, /usage names the quota headroom or says it
// was not reported, and /quit quits.
func TestNewSlashCommandsWork(t *testing.T) {
	m, _ := newTestModel(t)
	m.width, m.height = 100, 30
	m.chat(chatUser, "hi")
	m.chat(chatResult, "hello")
	m.handleCommand("/clear")
	if len(m.conversation) != 0 {
		t.Fatalf("/clear left %d transcript lines", len(m.conversation))
	}

	m.chat(chatUser, "hi")
	m.handleCommand("/usage")
	if len(m.conversation) < 2 || !strings.Contains(strings.Join(plainLines(m.View()), "\n"), "usage") {
		t.Errorf("/usage printed nothing about the quota:\n%s", strings.Join(plainLines(m.View()), "\n"))
	}

	cmd := m.handleCommand("/quit")
	if cmd == nil {
		t.Fatal("/quit returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("/quit did not return tea.Quit")
	}
}

// At 60 columns nothing wraps and nothing overflows, even with long values
// and long tool output.
func TestNarrow60ColumnsClipEverything(t *testing.T) {
	// Idle at 60 columns with long values: the banner and composer still fit.
	home := homeModel(t, 60, 30)
	home.cfg.Policy.WorkspaceRoot = "/very/long/workspace/path/that/keeps/going/and/going/for/a/while/project"
	home.cfg.Models.Default = "provider/very-long-model-name-that-does-not-fit-in-the-status-row-at-all"
	home.cfg.OmniRoute.APIKey = "sk-test-0000c2b2"
	home.lastProvider = "some-really-long-provider-name"
	home.quotaLine = "quota available 0/0 · ai_credits unlimited and a lot more words after that"
	homeFrame := home.View()
	checkFrameFits(t, homeFrame, 60, 30)
	homeLines := plainLines(homeFrame)
	if findLine(homeLines, "╭─── omniharness") < 0 {
		t.Errorf("60 columns: banner title is missing:\n%s", strings.Join(homeLines, "\n"))
	}
	if statusRow(homeFrame) == "" {
		t.Errorf("60 columns: status row is missing:\n%s", strings.Join(homeLines, "\n"))
	}

	// A busy transcript at 60 columns with long values, tool output and answer.
	m := turnModel(t, 60, 30)
	m.cfg.Policy.WorkspaceRoot = "/very/long/workspace/path/that/keeps/going/and/going/for/a/while/project"
	m.cfg.Models.Default = "provider/very-long-model-name-that-does-not-fit-in-the-status-row-at-all"
	m.cfg.OmniRoute.APIKey = "sk-test-0000c2b2"
	m.lastProvider = "some-really-long-provider-name"
	m.quotaLine = "quota available 0/0 · ai_credits unlimited and a lot more words after that"
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "please do a long task with a long prompt that keeps going past the sixty column edge"},
		&event.ModelRespondedData{Model: "provider/very-long-model-name-that-does-not-fit", Provider: "some-really-long-provider-name", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
		&event.ToolRequestedData{Tool: "shell", Command: "npm test -- --filter a-really-long-filter-name-that-goes-on-and-on", Risk: "high"},
		&event.ToolFinishedData{Tool: "shell", Status: "completed", Output: strings.Repeat("long output line that keeps going ", 4) + "\nsecond line"},
		&event.TaskCompletedData{Summary: "A long answer that wraps at sixty columns and must never overflow the width of the terminal.", Output: "A long answer that wraps at sixty columns and must never overflow the width of the terminal."},
	)
	frame := m.View()
	checkFrameFits(t, frame, 60, 30)
	lines := plainLines(frame)
	rules := 0
	for _, l := range lines {
		if lipgloss.Width(strings.TrimRight(l, " ")) == 60 && strings.Trim(strings.TrimRight(l, " "), "─") == "" {
			rules++
		}
	}
	if rules != 2 {
		t.Errorf("60 columns: found %d composer rules of width 60, want 2", rules)
	}
	if findLine(lines, "⎿") < 0 {
		t.Errorf("60 columns: tool result row is missing:\n%s", strings.Join(lines, "\n"))
	}
}

// Overlays are centred rounded boxes with a dim hint row at the bottom.
func TestOverlaysAreCentredRoundedBoxes(t *testing.T) {
	for _, overlay := range []struct {
		name string
		kind Overlay
	}{
		{"help", OverlayHelp},
		{"picker", OverlayModelPicker},
		{"sessions", OverlaySessions},
	} {
		m := pickerModel(t)
		m.width, m.height = 100, 32
		m.overlay = overlay.kind
		lines := plainLines(m.View())
		top := -1
		for i, l := range lines {
			if strings.Contains(l, "╭") && strings.Contains(l, "╮") {
				top = i
				break
			}
		}
		if top < 0 {
			t.Fatalf("%s: overlay has no rounded border:\n%s", overlay.name, strings.Join(lines, "\n"))
		}
		trimmed := strings.TrimRight(lines[top], " ")
		left := len(trimmed) - len(strings.TrimLeft(trimmed, " "))
		width := lipgloss.Width(strings.TrimLeft(trimmed, " "))
		if left == 0 || width >= 100 {
			t.Errorf("%s: overlay is not centred and inset: left=%d width=%d", overlay.name, left, width)
		}
		bottom := -1
		for i := top + 1; i < len(lines); i++ {
			if strings.HasPrefix(strings.TrimLeft(lines[i], " "), "╰") && strings.Contains(lines[i], "╯") {
				bottom = i
				break
			}
		}
		if bottom < 0 {
			t.Fatalf("%s: overlay has no rounded bottom border", overlay.name)
		}
		// The last line inside the dialog is a dim hint row.
		last := strings.TrimSpace(lines[bottom-1])
		if !strings.HasPrefix(last, "│") || !strings.Contains(last, "esc") {
			t.Errorf("%s: last dialog row is not a hint naming esc: %q", overlay.name, lines[bottom-1])
		}
	}
}
