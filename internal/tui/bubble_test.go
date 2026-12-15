package tui

import (
	"strings"
	"testing"

	"omniharness/internal/event"
)

// The spinner must never use a glyph that Windows Terminal draws as a colour
// emoji. U+2733 (✳) is the one that flashed green in the current build.
func TestSpinnerFramesHaveNoEmojiPresentation(t *testing.T) {
	safe := map[rune]bool{'✻': true, '✶': true, '✢': true, '·': true}
	for _, frame := range spinnerFrames {
		for _, r := range frame {
			if !safe[r] {
				t.Errorf("spinner frame %q contains %U, which is not in the emoji-safe set", frame, r)
			}
		}
	}

	// The rendered working row must not contain a known emoji-presentation
	// glyph either.
	forbidden := []rune{0x2733, 0x2728, 0x2705, 0x23FA}
	m := turnModel(t, 100, 24)
	m = applyEvents(t, m, &event.TaskCreatedData{Prompt: "hi"})
	m = applyEvents(t, m, &event.ModelRequestedData{Model: "auto/best-coding"})
	frame := plain(m.View())
	for _, r := range forbidden {
		if strings.ContainsRune(frame, r) {
			t.Errorf("the working frame contains emoji-presentation glyph %U", r)
		}
	}

	// The banner and the finished transcript must not carry one either.
	idle := homeModel(t, 100, 30)
	done := turnModel(t, 100, 24)
	done = applyEvents(t, done,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
		&event.TaskCompletedData{Summary: "Hi!", Output: "Hi!"},
	)
	for name, f := range map[string]string{"idle": plain(idle.View()), "finished": plain(done.View())} {
		for _, r := range forbidden {
			if strings.ContainsRune(f, r) {
				t.Errorf("the %s frame contains emoji-presentation glyph %U", name, r)
			}
		}
	}
}

// The transcript is a chat: the user's message is a right-aligned rounded
// bubble, the answer is a left-aligned bubble, and tool rows keep their ● and
// ⎿ shape.
func TestChatBubblesAtEveryWidth(t *testing.T) {
	const answer = "Hello! I'm ready to help with whatever you need. What would you like me to do today? Tell me about the project you are working on."
	for _, w := range []int{60, 80, 100, 140} {
		m := turnModel(t, w, 30)
		m = applyEvents(t, m,
			&event.TaskCreatedData{Prompt: "hi"},
			&event.ToolRequestedData{Tool: "shell", Command: "npm test", Risk: "high"},
			&event.ToolFinishedData{Tool: "shell", Status: "completed", Output: "line one\nline two"},
			&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79},
			&event.TaskCompletedData{Summary: answer, Output: answer},
		)
		frame := m.View()
		checkFrameFits(t, frame, w, 30)
		lines := plainLines(frame)

		// The user's message sits inside a rounded bubble on the right.
		userIdx := findLine(lines, "│ hi")
		if userIdx < 0 {
			t.Fatalf("width %d: no user bubble containing hi:\n%s", w, strings.Join(lines, "\n"))
		}
		userLead := len(lines[userIdx]) - len(strings.TrimLeft(lines[userIdx], " "))
		if userLead == 0 {
			t.Errorf("width %d: the user bubble is not right-aligned: %q", w, lines[userIdx])
		}
		userTop := -1
		for i := userIdx; i >= 0; i-- {
			if strings.Contains(lines[i], "╭") {
				userTop = i
				break
			}
		}
		if userTop < 0 {
			t.Fatalf("width %d: the user bubble has no rounded top border:\n%s", w, strings.Join(lines, "\n"))
		}
		if lead := len(lines[userTop]) - len(strings.TrimLeft(lines[userTop], " ")); lead == 0 {
			t.Errorf("width %d: the user bubble top border is not right-aligned: %q", w, lines[userTop])
		}
		if right := lipglossWidth(strings.TrimRight(lines[userIdx], " ")); right < w-2 {
			t.Errorf("width %d: the user bubble does not reach the right edge: %q", w, lines[userIdx])
		}

		// The answer sits inside a rounded bubble on the left.
		answerIdx := findLine(lines, "│ Hello!")
		if answerIdx < 0 {
			t.Fatalf("width %d: no assistant bubble containing the answer:\n%s", w, strings.Join(lines, "\n"))
		}
		if lead := len(lines[answerIdx]) - len(strings.TrimLeft(lines[answerIdx], " ")); lead > 1 {
			t.Errorf("width %d: the assistant bubble is not left-aligned: %q", w, lines[answerIdx])
		}
		answerTop := -1
		for i := answerIdx; i >= 0; i-- {
			if strings.Contains(lines[i], "╭") {
				answerTop = i
				break
			}
		}
		if answerTop < 0 {
			t.Fatalf("width %d: the assistant bubble has no rounded top border:\n%s", w, strings.Join(lines, "\n"))
		}
		if lead := len(lines[answerTop]) - len(strings.TrimLeft(lines[answerTop], " ")); lead > 1 {
			t.Errorf("width %d: the assistant bubble top border is not left-aligned: %q", w, lines[answerTop])
		}
		if !strings.Contains(flattenBubbles(frame), answer) {
			t.Errorf("width %d: the answer is not fully inside the bubble:\n%s", w, strings.Join(lines, "\n"))
		}

		// Tool rows keep their existing shape.
		if findLine(lines, assistantBullet()+" Bash(npm test)") < 0 {
			t.Errorf("width %d: the tool call row is missing:\n%s", w, strings.Join(lines, "\n"))
		}
		if findLine(lines, "  ⎿  line one") < 0 {
			t.Errorf("width %d: the tool result row is missing:\n%s", w, strings.Join(lines, "\n"))
		}
	}
}

func lipglossWidth(s string) int {
	// Kept local so the test reads as a width assertion, not a style import.
	return len([]rune(s))
}

var bubbleGlyphs = strings.NewReplacer("│", " ", "╭", " ", "╮", " ", "╰", " ", "╯", " ", "─", " ", "┃", " ")

func flattenBubbles(frame string) string {
	return strings.Join(strings.Fields(bubbleGlyphs.Replace(plain(frame))), " ")
}
