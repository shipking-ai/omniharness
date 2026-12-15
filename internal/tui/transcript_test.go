package tui

import (
	"strings"
	"testing"
	"time"

	"omniharness/internal/event"
	"omniharness/internal/fault"
	"omniharness/internal/task"
)

// turnModel is a TUI in the middle of one chat turn, with the same details the
// live gateway reported in the screenshot.
func turnModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m, _ := newTestModel(t)
	m.width, m.height = w, h
	m.cfg.Policy.WorkspaceRoot = "/work/project"
	m.cfg.Models.Default = "auto/best-coding"
	m.cfg.OmniRoute.Endpoint = "http://127.0.0.1:20128"
	m.cfg.OmniRoute.APIKey = "sk-test-0000c2b2"
	m.running = true
	return m
}

func applyEvents(t *testing.T, m *Model, payloads ...event.Payload) *Model {
	t.Helper()
	for _, p := range payloads {
		m, _ = update(t, m, eventMsg{E: event.New(p)})
	}
	return m
}

// flatten collapses the frame's whitespace so a wrapped answer can be counted
// the way a person reads it: one run of words, not one terminal row.
func flatten(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// One chat turn prints the answer once, even when both the completion event
// and the finished task carry it, and no tick replays it afterwards.
func TestOneChatTurnPrintsTheAnswerOnce(t *testing.T) {
	const answer = "Hi! I'm ready to help you with your project. I can read and edit files, run shell commands and process media. What would you like me to do?"

	for _, w := range []int{80, 120} {
		m := turnModel(t, w, 24)
		m = applyEvents(t, m,
			&event.TaskCreatedData{Prompt: "hi"},
			&event.StrategySelectedData{Strategy: "direct", Reason: "low complexity; a single agent is the optimal strategy"},
			&event.AgentCreatedData{Role: "implementer", Model: "auto/best-coding"},
			&event.ModelRequestedData{Model: "auto/best-coding", Reason: `selected by cfg capability "coding"`},
			&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1542, TokensOut: 79, Latency: 1600 * time.Millisecond},
			&event.TaskCompletedData{Summary: answer, Output: answer},
		)
		// The finished task carries the same answer.
		m, _ = update(t, m, taskDoneMsg{Task: &task.Task{
			Status: task.StatusCompleted,
			Result: &task.Result{Summary: answer, Output: answer},
		}})
		// Ticks after completion must not replay it.
		for i := 0; i < 60; i++ {
			m, _ = update(t, m, tickMsg(time.Now()))
		}
		flat := flattenBubbles(m.View())
		if n := strings.Count(flat, flatten(answer)); n != 1 {
			t.Fatalf("width %d: the answer appears %d times, want 1:\n%s", w, n, m.View())
		}
	}

	// A truncated completion summary followed by the full answer is still one
	// answer: the fuller text replaces the summary instead of being added.
	m := turnModel(t, 100, 24)
	full := "Hi! I'm ready to help you with your project. What would you like me to do?"
	short := "Hi! I'm ready to help you with your project."
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.TaskCompletedData{Summary: short, Output: short},
	)
	m, _ = update(t, m, taskDoneMsg{Task: &task.Task{
		Status: task.StatusCompleted,
		Result: &task.Result{Summary: full, Output: full},
	}})
	flat := flattenBubbles(m.View())
	if n := strings.Count(flat, flatten(full)); n != 1 {
		t.Fatalf("the full answer appears %d times, want 1:\n%s", n, m.View())
	}
	if n := strings.Count(flat, flatten(short)); n != 1 {
		t.Fatalf("the truncated summary is still present %d times, want it replaced once:\n%s", n, m.View())
	}
}

// The default transcript is the prompt, one route line and the answer. The
// strategy sentence, agent name, capability reason and result label are not
// in it.
func TestDefaultTranscriptHidesInternalLines(t *testing.T) {
	m := turnModel(t, 120, 24)
	const answer = "Hi! I'm ready to help you with your project."
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.StrategySelectedData{Strategy: "direct", Reason: "low complexity; a single agent is the optimal strategy"},
		&event.AgentCreatedData{Role: "implementer", Model: "auto/best-coding"},
		&event.ModelRequestedData{Model: "auto/best-coding", Reason: `selected by cfg capability "coding"`},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79, Latency: 1600 * time.Millisecond},
		&event.TaskCompletedData{Summary: answer, Output: answer},
	)
	flat := flatten(m.View())
	for _, banned := range []string{"strategy:", "agent ready", "model request", "result"} {
		if strings.Contains(flat, banned) {
			t.Errorf("the default transcript contains %q:\n%s", banned, m.View())
		}
	}
}

// Between the prompt and the answer there is at most one route row: the
// past-tense summary with the elapsed time and readable token counts.
func TestProviderLineFormat(t *testing.T) {
	m := turnModel(t, 120, 24)
	m = applyEvents(t, m, &event.TaskCreatedData{Prompt: "hi"})
	m.work = workWord{Gerund: "Pondering", Past: "Worked"}
	m.turnStart = time.Now().Add(-38*time.Second - 200*time.Millisecond)
	m = applyEvents(t, m,
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1542, TokensOut: 79, Latency: 1600 * time.Millisecond},
	)
	plainFrame := plain(m.View())
	const want = "✻ Worked for 38s · auto/best-coding · 1.5k in · 79 out"
	if !strings.Contains(plainFrame, want) {
		t.Fatalf("the summary line %q is missing:\n%s", want, plainFrame)
	}
	if n := strings.Count(plainFrame, "✻"); n != 1 {
		t.Fatalf("the route row appears %d times, want 1:\n%s", n, plainFrame)
	}
	if strings.Contains(plainFrame, "1542") || strings.Contains(plainFrame, " tok") {
		t.Fatalf("token counts are not in readable form:\n%s", plainFrame)
	}
}

// Verbose puts the internal lines back. The token counts it shows are
// readable: "1.6k in · 79 out", not "1600+79".
func TestVerboseShowsInternalLinesWithReadableTokens(t *testing.T) {
	fault.SetVerbose(true)
	t.Cleanup(func() { fault.SetVerbose(false) })

	m := turnModel(t, 120, 24)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.StrategySelectedData{Strategy: "direct", Reason: "low complexity; a single agent is the optimal strategy"},
		&event.AgentCreatedData{Role: "implementer", Model: "auto/best-coding"},
		&event.ModelRequestedData{Model: "auto/best-coding", Reason: `selected by cfg capability "coding"`},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1600, TokensOut: 79, Latency: 1600 * time.Millisecond},
	)
	frame := m.View()
	for _, want := range []string{"strategy: direct", "agent ready", "model request", "1.6k in · 79 out"} {
		if !strings.Contains(frame, want) {
			t.Errorf("verbose transcript does not show %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "1600+79") {
		t.Errorf("verbose transcript still uses the old token form:\n%s", frame)
	}
}

// The status row shows the quota only when it has real numbers, in words a
// person can read: chat 0/200 · credits unlimited. An item with no value
// (0/0, or "available 0/0") is left out.
func TestStatusBarQuotaHasNoZeroOverZero(t *testing.T) {
	m, _ := newTestModel(t)
	m.width, m.height = 120, 24

	m2, _ := update(t, m, usageMsg{Line: "quota available 0/0 · ai_credits unlimited"})
	status := statusRow(m2.View())
	if strings.Contains(status, "0/0") || strings.Contains(status, "quota available") {
		t.Fatalf("the status row shows a broken number: %q", status)
	}
	if strings.Contains(status, "ai_credits") {
		t.Fatalf("the status row still uses the gateway's internal name: %q", status)
	}
	if !strings.Contains(status, "credits unlimited") {
		t.Fatalf("the status row dropped the real quota item: %q", status)
	}

	m3, _ := update(t, m, usageMsg{Line: "quota chat 0/200 · ai_credits unlimited"})
	status = statusRow(m3.View())
	for _, want := range []string{"chat 0/200", "credits unlimited"} {
		if !strings.Contains(status, want) {
			t.Errorf("status row does not show %q: %q", want, status)
		}
	}
	if strings.Contains(status, "ai_credits") || strings.Contains(status, "quota chat") {
		t.Errorf("status row does not use the clean quota words: %q", status)
	}

	m4, _ := update(t, m, usageMsg{Line: "quota available 0/0"})
	status = statusRow(m4.View())
	if strings.Contains(status, "0/0") || strings.Contains(status, "available") || strings.Contains(status, "quota") {
		t.Errorf("an empty quota was not omitted: %q", status)
	}
}

// While the reply is streaming, the transcript shows the spinner row and the
// streamed text; then the past-tense summary replaces the spinner in place.
func TestStreamingShowsWorkingMarkerThenFinalLine(t *testing.T) {
	m := turnModel(t, 100, 24)
	m = applyEvents(t, m, &event.TaskCreatedData{Prompt: "hi"})
	m.work = workWord{Gerund: "Pondering", Past: "Worked"}
	m = applyEvents(t, m, &event.ModelRequestedData{Model: "auto/best-coding"})
	m = applyEvents(t, m, &event.ModelDeltaData{Model: "auto/best-coding", Provider: "aion", Text: "half a reply", Chars: 12})
	plainFrame := plain(m.View())
	if !strings.Contains(plainFrame, "Pondering…") {
		t.Fatalf("no whimsical spinner row while streaming:\n%s", plainFrame)
	}
	if !strings.Contains(plainFrame, "(esc to interrupt · ") {
		t.Fatalf("the spinner row has no interrupt hint and clock:\n%s", plainFrame)
	}
	if !strings.Contains(plainFrame, "auto/best-coding") || !strings.Contains(plainFrame, "via aion") {
		t.Fatalf("the status row does not name the model and provider:\n%s", plainFrame)
	}
	if strings.Contains(plainFrame, "result") {
		t.Fatalf("a partial result tag is on screen while streaming:\n%s", plainFrame)
	}
	if !strings.Contains(plainFrame, "half a reply") {
		t.Fatalf("the streamed text is not on screen:\n%s", plainFrame)
	}

	m = applyEvents(t, m, &event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", Latency: 900 * time.Millisecond})
	plainFrame = plain(m.View())
	if strings.Contains(plainFrame, "esc to interrupt") {
		t.Fatalf("the spinner row outlived the reply:\n%s", plainFrame)
	}
	if !strings.Contains(plainFrame, "✻ Worked for ") {
		t.Fatalf("the past-tense summary line is missing:\n%s", plainFrame)
	}
	if n := strings.Count(plainFrame, "Worked for"); n != 1 {
		t.Fatalf("the summary appears %d times, want 1:\n%s", n, plainFrame)
	}
}
