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
		flat := flatten(m.View())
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
	flat := flatten(m.View())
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

// Between the prompt and the answer there is at most one dim route line:
// model, provider, strategy and time. Token counts are not in it.
func TestProviderLineFormat(t *testing.T) {
	m := turnModel(t, 120, 24)
	m = applyEvents(t, m,
		&event.TaskCreatedData{Prompt: "hi"},
		&event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", TokensIn: 1542, TokensOut: 79, Latency: 1600 * time.Millisecond},
	)
	frame := m.View()
	const want = "✻ auto/best-coding via aion · auto · 1.6s"
	if !strings.Contains(frame, want) {
		t.Fatalf("the route line %q is missing:\n%s", want, frame)
	}
	if n := strings.Count(frame, "✻"); n != 1 {
		t.Fatalf("the route line appears %d times, want 1:\n%s", n, frame)
	}
	if strings.Contains(flatten(frame), "1542") || strings.Contains(frame, " tok") {
		t.Fatalf("token counts belong behind verbose, not on the route line:\n%s", frame)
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

// The status bar shows the quota only when it has real numbers, in words a
// person can read: chat 0/200 · credits unlimited. An item with no value
// (0/0, or "available 0/0") is left out.
func TestStatusBarQuotaHasNoZeroOverZero(t *testing.T) {
	m, _ := newTestModel(t)
	m.width, m.height = 120, 24

	m2, _ := update(t, m, usageMsg{Line: "quota available 0/0 · ai_credits unlimited"})
	status := strings.TrimRight(lastFrameLine(m2.View()), " ")
	if strings.Contains(status, "0/0") || strings.Contains(status, "quota available") {
		t.Fatalf("the status bar shows a broken number: %q", status)
	}
	if strings.Contains(status, "ai_credits") {
		t.Fatalf("the status bar still uses the gateway's internal name: %q", status)
	}
	if !strings.Contains(status, "credits unlimited") {
		t.Fatalf("the status bar dropped the real quota item: %q", status)
	}

	m3, _ := update(t, m, usageMsg{Line: "quota chat 0/200 · ai_credits unlimited"})
	status = strings.TrimRight(lastFrameLine(m3.View()), " ")
	for _, want := range []string{"chat 0/200", "credits unlimited"} {
		if !strings.Contains(status, want) {
			t.Errorf("status bar does not show %q: %q", want, status)
		}
	}
	if strings.Contains(status, "ai_credits") || strings.Contains(status, "quota chat") {
		t.Errorf("status bar does not use the clean quota words: %q", status)
	}

	m4, _ := update(t, m, usageMsg{Line: "quota available 0/0"})
	status = strings.TrimRight(lastFrameLine(m4.View()), " ")
	if strings.Contains(status, "0/0") || strings.Contains(status, "available") || strings.Contains(status, "quota") {
		t.Errorf("an empty quota was not omitted: %q", status)
	}
}

// While the reply is streaming, the transcript shows a working marker and the
// provider as it arrives; then the final route line replaces it.
func TestStreamingShowsWorkingMarkerThenFinalLine(t *testing.T) {
	m := turnModel(t, 100, 24)
	m = applyEvents(t, m, &event.TaskCreatedData{Prompt: "hi"})
	m = applyEvents(t, m, &event.ModelRequestedData{Model: "auto/best-coding"})
	m = applyEvents(t, m, &event.ModelDeltaData{Model: "auto/best-coding", Provider: "aion", Text: "half a reply", Chars: 12})
	frame := m.View()
	if !strings.Contains(frame, "working") {
		t.Fatalf("no working marker while streaming:\n%s", frame)
	}
	if !strings.Contains(frame, "auto/best-coding") || !strings.Contains(frame, "via aion") {
		t.Fatalf("the working marker does not name the model and provider:\n%s", frame)
	}
	if strings.Contains(frame, "result") {
		t.Fatalf("a partial result line is on screen while streaming:\n%s", frame)
	}
	if !strings.Contains(frame, "half a reply") {
		t.Fatalf("the streamed text is not on screen:\n%s", frame)
	}

	m = applyEvents(t, m, &event.ModelRespondedData{Model: "auto/best-coding", Provider: "aion", Strategy: "auto", Latency: 900 * time.Millisecond})
	frame = m.View()
	if strings.Contains(frame, "working") {
		t.Fatalf("the working marker outlived the reply:\n%s", frame)
	}
	const want = "✻ auto/best-coding via aion · auto · 0.9s"
	if !strings.Contains(frame, want) {
		t.Fatalf("the final route line %q is missing:\n%s", want, frame)
	}
}
