package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"omniharness/internal/event"
)

func payload(t *testing.T, typ event.Type, v any) event.Event {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return event.Event{Type: typ, Data: b}
}

// The summary is the last thing a run says, so it has to be true: the files it
// changed, every check it ran and how each ended, and the command that gets
// back in.
func TestSummaryReportsWhatTheRunDid(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ModelResponded, event.ModelRespondedData{CostUSD: 0.0042}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "write_file", Input: `{"path":"internal/cli/run.go","content":"x"}`}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "run_command", Input: `{"command":"go test ./internal/cli"}`}))
	s.observe(payload(t, event.ToolCompleted, event.ToolFinishedData{
		Tool: "run_command", Status: "completed", Duration: 1200 * time.Millisecond}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "run_command", Input: `{"command":"go vet ./..."}`}))
	s.observe(payload(t, event.ToolFailed, event.ToolFinishedData{
		Tool: "run_command", Status: "failed", Duration: 300 * time.Millisecond}))
	s.observe(payload(t, event.EvaluationComplete, event.EvaluationCompletedData{
		Evaluator: "diff-check", Outcome: "PASS"}))

	var out bytes.Buffer
	s.print(&out, "ses_9f2c1d7a")
	got := out.String()

	for _, want := range []string{
		"elapsed",
		"$0.0042",
		"1 changed · internal/cli/run.go",
		"3 run, 2 passed",
		"ok   go test ./internal/cli 1.2s",
		"FAIL go vet ./... 300ms",
		"ok   diff-check",
		"omniharness resume ses_9f2c1d7a",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary is missing %q:\n%s", want, got)
		}
	}
}

// A cost nobody priced must be absent. "$0.0000" reads as a free run.
func TestSummaryOmitsACostNobodyMeasured(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ModelResponded, event.ModelRespondedData{}))
	var out bytes.Buffer
	s.print(&out, "ses_1")
	if strings.Contains(out.String(), "cost") {
		t.Errorf("an unpriced run printed a cost:\n%s", out.String())
	}
}

// The same file edited twice is one file changed, and a long list is capped so
// the summary stays a summary.
func TestSummaryCountsEachFileOnce(t *testing.T) {
	s := newRunSummary()
	for i := 0; i < 5; i++ {
		s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
			Tool: "write_file", Input: `{"path":"a.go","content":"x"}`}))
	}
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "write_file", Input: `{"path":"b.go","content":"x"}`}))

	var out bytes.Buffer
	s.print(&out, "ses_1")
	if !strings.Contains(out.String(), "2 changed · a.go, b.go") {
		t.Errorf("files were not counted once each:\n%s", out.String())
	}
}

// A check whose arguments were clipped out of the event is still reported, in
// words that say the command was not recorded, rather than dropped.
func TestSummaryKeepsACheckWithNoRecordedCommand(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{Tool: "run_command"}))
	s.observe(payload(t, event.ToolCompleted, event.ToolFinishedData{Tool: "run_command", Status: "denied"}))

	var out bytes.Buffer
	s.print(&out, "ses_1")
	if !strings.Contains(out.String(), "(command not recorded)") {
		t.Errorf("the check was dropped or mislabelled:\n%s", out.String())
	}
	// A denied command is not a pass.
	if !strings.Contains(out.String(), "1 run, 0 passed") {
		t.Errorf("a denial was counted as a pass:\n%s", out.String())
	}
}

func TestArgFieldReadsOnlyItsOwnKey(t *testing.T) {
	in := `{"command":"go test ./x","timeout":30}`
	if got := argField(in, "command"); got != "go test ./x" {
		t.Errorf("command = %q", got)
	}
	if got := argField(in, "path"); got != "" {
		t.Errorf("a missing key returned %q", got)
	}
	if got := argField(`{"path":"a.go"`, "path"); got != "a.go" {
		t.Errorf("a clipped argument was lost: %q", got)
	}
}
