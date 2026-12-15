package tui

import (
	"strings"
	"testing"

	"omniharness/internal/event"
)

// The message style borrows OpenCode's side rail: the user's bubble has an
// accent rail on the right, the assistant's has a subtle rail on the left,
// and each side carries a small name label.
func TestMessageRailsAndLabels(t *testing.T) {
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
		if !strings.HasSuffix(strings.TrimRight(lines[userIdx], " "), "┃") {
			t.Errorf("width %d: the user bubble has no right rail: %q", w, lines[userIdx])
		}

		answerIdx := findLine(lines, "│ Hello!")
		if answerIdx < 0 {
			t.Fatalf("width %d: no assistant bubble:\n%s", w, strings.Join(lines, "\n"))
		}
		if !strings.HasPrefix(lines[answerIdx], " ┃ ") {
			t.Errorf("width %d: the assistant bubble has no left rail: %q", w, lines[answerIdx])
		}

		if !hasExactLine(lines, "you") {
			t.Errorf("width %d: no user label:\n%s", w, strings.Join(lines, "\n"))
		}
		if !hasExactLine(lines, "omniharness") {
			t.Errorf("width %d: no assistant label:\n%s", w, strings.Join(lines, "\n"))
		}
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
