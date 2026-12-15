package tui

import (
	"strings"
	"testing"

	"omniharness/internal/event"
	"omniharness/internal/task"
)

// The message style is one clean rounded bubble per message, with a small
// name label aligned to the bubble edge. There is no second rail outside the
// box: a rail plus a box read as two frames stacked.
func TestMessageLabelsAndBubbles(t *testing.T) {
	const answer = "Hello! I'm ready to help with whatever you need."
	for _, w := range []int{60, 80, 100, 140} {
		m := turnModel(t, w, 30)
		m = applyEvents(t, m,
			&event.TaskCreatedData{Prompt: "hi"},
			&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
			&event.TaskCompletedData{Summary: answer, Output: answer},
		)
		frame := m.View()
		checkFrameFits(t, frame, w, 30)
		lines := plainLines(frame)

		userIdx := findLine(lines, "│ hi")
		if userIdx < 0 {
			t.Fatalf("width %d: no user bubble:\n%s", w, strings.Join(lines, "\n"))
		}
		if strings.Contains(lines[userIdx], "┃") {
			t.Errorf("width %d: the user bubble still has a second rail: %q", w, lines[userIdx])
		}

		answerIdx := findLine(lines, "│ Hello!")
		if answerIdx < 0 {
			t.Fatalf("width %d: no assistant bubble:\n%s", w, strings.Join(lines, "\n"))
		}
		if strings.Contains(lines[answerIdx], "┃") {
			t.Errorf("width %d: the assistant bubble still has a second rail: %q", w, lines[answerIdx])
		}

		if !hasExactLine(lines, "you") {
			t.Errorf("width %d: no user label:\n%s", w, strings.Join(lines, "\n"))
		}
		if !hasExactLine(lines, "omniharness") {
			t.Errorf("width %d: no assistant label:\n%s", w, strings.Join(lines, "\n"))
		}

		// The label sits on the same edge as the box it names.
		top := -1
		for i := answerIdx; i >= 0; i-- {
			if strings.Contains(lines[i], "╭") {
				top = i
				break
			}
		}
		if top < 0 {
			t.Fatalf("width %d: no assistant bubble top border:\n%s", w, strings.Join(lines, "\n"))
		}
		labelIdx := -1
		for i := top - 1; i >= 0; i-- {
			if strings.TrimSpace(lines[i]) == "omniharness" {
				labelIdx = i
				break
			}
		}
		if labelIdx < 0 {
			t.Fatalf("width %d: no assistant label above the bubble:\n%s", w, strings.Join(lines, "\n"))
		}
		if lead(lines[labelIdx]) != lead(lines[top]) {
			t.Errorf("width %d: the label starts at column %d but the box starts at %d", w, lead(lines[labelIdx]), lead(lines[top]))
		}
	}
}

func lead(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

// The inline parser keeps the words and records the style, so the renderer can
// draw bold, italic and inline code without showing the markers.
func TestParseInlineMarkdown(t *testing.T) {
	spans := parseInline("**bold** *italic* `code` plain")
	want := []inlineSpan{
		{text: "bold", style: styleBold},
		{text: " ", style: stylePlain},
		{text: "italic", style: styleItalic},
		{text: " ", style: stylePlain},
		{text: "code", style: styleCode},
		{text: " plain", style: stylePlain},
	}
	if len(spans) != len(want) {
		t.Fatalf("parseInline returned %d spans, want %d: %+v", len(spans), len(want), spans)
	}
	for i := range want {
		if spans[i] != want[i] {
			t.Errorf("span %d = %+v, want %+v", i, spans[i], want[i])
		}
	}
}

// Assistant markdown is rendered, not printed raw: bold, italic, inline code,
// headings and bullets lose their markers and keep their words.
func TestAssistantMarkdownRendersWithoutMarkers(t *testing.T) {
	const answer = "# Summary\n\n**Bold** and *italic* and `inline code`.\n\n- first bullet with **bold**\n- second bullet with `code`\n\n```go\npackage main\n```\n"
	for _, w := range []int{60, 80, 100} {
		m := turnModel(t, w, 40)
		m = applyEvents(t, m,
			&event.TaskCreatedData{Prompt: "hi"},
			&event.TaskCompletedData{Summary: answer, Output: answer},
		)
		frame := m.View()
		checkFrameFits(t, frame, w, 40)
		flat := plain(frame)
		for _, marker := range []string{"**", "`", "# Summary", "- first", "- second"} {
			if strings.Contains(flat, marker) {
				t.Errorf("width %d: raw markdown marker %q is still visible:\n%s", w, marker, flat)
			}
		}
		for _, want := range []string{"Summary", "Bold", "italic", "inline code", "• first bullet", "• second bullet", "package main"} {
			if !strings.Contains(flat, want) {
				t.Errorf("width %d: markdown lost %q:\n%s", w, want, flat)
			}
		}
	}
}

// The same markdown must render with the ANSI 16-colour fallback.
func TestMarkdownRendersIn16ColourFallback(t *testing.T) {
	const answer = "# Summary\n\n**Bold** and `inline code`.\n\n- first bullet\n"
	m := turnModel(t, 80, 40)
	m.styles = makeStylesFor(false, false, true)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	frame := m.View()
	checkFrameFits(t, frame, 80, 40)
	flat := plain(frame)
	for _, marker := range []string{"**", "`", "# Summary", "- first"} {
		if strings.Contains(flat, marker) {
			t.Errorf("16-colour fallback still shows raw markdown %q:\n%s", marker, flat)
		}
	}
	for _, want := range []string{"Summary", "Bold", "inline code", "• first bullet"} {
		if !strings.Contains(flat, want) {
			t.Errorf("16-colour fallback lost %q:\n%s", want, flat)
		}
	}
}

// A completion event can carry a shortened summary while Output has the full
// answer. The TUI must show the full answer, not the shortened summary.
func TestAssistantAnswerIsNeverTruncated(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 8; i++ {
		b.WriteString("Paragraph ")
		b.WriteString(string(rune('A' + i)))
		b.WriteString(" explains one part of the answer in enough words to wrap on an eighty column terminal.\n\n")
	}
	b.WriteString("FINAL LINE: the whole answer is here.")
	full := b.String()
	short := full[:300] + "…"

	m := turnModel(t, 80, 80)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.TaskCompletedData{Summary: short, Output: full},
	)
	m, _ = update(t, m, taskDoneMsg{Task: &task.Task{
		Status: task.StatusCompleted,
		Result: &task.Result{Summary: full, Output: full},
	}})
	flat := plain(m.View())
	if !strings.Contains(flat, "FINAL LINE: the whole answer is here.") {
		t.Fatalf("the end of the answer is missing:\n%s", flat)
	}
}

// A long code line wraps inside the code rail. It is never cut with an
// ellipsis, because the whole answer must render.
func TestCodeBlockLongLineIsNotTruncated(t *testing.T) {
	long := "const veryLongVariableName = \"" + strings.Repeat("x", 100) + "\""
	answer := "```go\n" + long + "\n```"
	m := turnModel(t, 60, 40)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	frame := m.View()
	checkFrameFits(t, frame, 60, 40)
	flat := plain(frame)
	if got := strings.Count(flat, "x"); got < 100 {
		t.Errorf("the long code line kept %d of 100 x characters:\n%s", got, flat)
	}
	if !strings.Contains(flat, "veryLongVariableName") {
		t.Errorf("the code line lost its name:\n%s", flat)
	}
}

// A wide terminal gives the reply a wide bubble. The old fixed seventy-column
// cap wrapped a long answer early while the rest of the screen was empty.
func TestAssistantBubbleUsesWideTerminal(t *testing.T) {
	const answer = "This answer should use the width of the terminal instead of wrapping early at seventy columns. " +
		"It has enough words to fill a wide bubble and still wrap on word boundaries."
	m := turnModel(t, 120, 30)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	lines := plainLines(m.View())
	idx := findLine(lines, "│ This answer")
	if idx < 0 {
		t.Fatalf("no assistant bubble:\n%s", strings.Join(lines, "\n"))
	}
	if got := lipglossWidth(strings.TrimRight(lines[idx], " ")); got < 90 {
		t.Errorf("the reply bubble is only %d columns wide on a 120-column terminal: %q", got, lines[idx])
	}
}

// The finished turn footer sits below the answer, like Claude Code's
// "✻ Churned for 8s" line, and names the model like OpenCode's footer.
func hasExactLine(lines []string, want string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func TestTurnFooterSitsBelowTheAnswer(t *testing.T) {
	const answer = "Hello! I'm ready to help with whatever you need."
	m := turnModel(t, 80, 30)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	lines := plainLines(m.View())
	answerIdx := findLine(lines, "│ Hello!")
	footerIdx := findLine(lines, "✻ ")
	if answerIdx < 0 || footerIdx < 0 {
		t.Fatalf("missing answer or footer:\n%s", strings.Join(lines, "\n"))
	}
	if footerIdx < answerIdx {
		t.Errorf("the turn footer is above the answer (answer=%d footer=%d):\n%s", answerIdx, footerIdx, strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[footerIdx], "auto/best-coding") {
		t.Errorf("the turn footer does not name the model: %q", lines[footerIdx])
	}
	if n := strings.Count(strings.Join(lines, "\n"), "✻"); n != 1 {
		t.Errorf("the turn footer appears %d times, want 1", n)
	}
}

// Fenced code blocks render inside the assistant bubble with a code rail,
// not as literal ``` fences, and they fit at narrow widths.
func TestAssistantBubbleRendersCodeBlock(t *testing.T) {
	const answer = "Here is the file:\n```go\npackage main\n\nfunc main() {}\n```\nDone."
	for _, w := range []int{60, 80} {
		m := turnModel(t, w, 30)
		m = applyEvents(t, m,
			&event.TaskCreatedData{Prompt: "show me the file"},
			&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
			&event.TaskCompletedData{Summary: answer, Output: answer},
		)
		frame := m.View()
		checkFrameFits(t, frame, w, 30)
		lines := plainLines(frame)
		flat := strings.Join(lines, "\n")
		if strings.Contains(flat, "```") {
			t.Errorf("width %d: the code fences are still literal:\n%s", w, flat)
		}
		codeIdx := findLine(lines, "package main")
		if codeIdx < 0 {
			t.Fatalf("width %d: the code block is missing:\n%s", w, flat)
		}
		if !strings.Contains(lines[codeIdx], "│ package main") {
			t.Errorf("width %d: the code block has no code rail: %q", w, lines[codeIdx])
		}
		if !strings.Contains(flat, "func main() {}") {
			t.Errorf("width %d: the code block lost a line:\n%s", w, flat)
		}
	}
}
