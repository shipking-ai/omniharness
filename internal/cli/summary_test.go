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
		Tool: "write_file", Path: "internal/cli/run.go"}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "run_command", Command: "go test ./internal/cli"}))
	s.observe(payload(t, event.ToolCompleted, event.ToolFinishedData{
		Tool: "run_command", Status: "completed", Duration: 1200 * time.Millisecond}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "run_command", Command: "go vet ./..."}))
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
			Tool: "write_file", Path: "a.go"}))
	}
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "write_file", Path: "b.go"}))

	var out bytes.Buffer
	s.print(&out, "ses_1")
	if !strings.Contains(out.String(), "2 changed · a.go, b.go") {
		t.Errorf("files were not counted once each:\n%s", out.String())
	}
}

// A check whose command was never announced is still named, by its tool, and
// never described as a missing record.
func TestSummaryNamesACheckWithNoCommand(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ToolCompleted, event.ToolFinishedData{Tool: "run_command", Status: "denied"}))

	var out bytes.Buffer
	s.print(&out, "ses_1")
	if strings.Contains(out.String(), "not recorded") {
		t.Errorf("the summary admits to a gap it could name:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "run_command") {
		t.Errorf("the check lost its name:\n%s", out.String())
	}
	// A denied command is not a pass.
	if !strings.Contains(out.String(), "1 run, 0 passed") {
		t.Errorf("a denial was counted as a pass:\n%s", out.String())
	}
}

// The path and the command come from the fields the tool was given, so a long
// argument list cannot hide either one.
func TestSummaryReadsTypedArguments(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "write_file", Path: "internal/cli/summary.go",
		Input: `{"content":"` + strings.Repeat("x", 400) + `"}`,
	}))
	s.observe(payload(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "run_command", Command: "go test ./...",
		Input: `{"timeout":30}`,
	}))
	s.observe(payload(t, event.ToolCompleted, event.ToolFinishedData{Tool: "run_command", Status: "completed"}))

	var out bytes.Buffer
	s.print(&out, "ses_1")
	if !strings.Contains(out.String(), "internal/cli/summary.go") {
		t.Errorf("the edited file came from the rendered text, not the field:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "go test ./...") {
		t.Errorf("the command came from the rendered text, not the field:\n%s", out.String())
	}
}

// The summary says which route answered, because the model the user asked for
// and the model that replied are often not the same one.
func TestSummaryNamesTheRouteThatAnswered(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ModelResponded, event.ModelRespondedData{
		Model: "auto/cheap", Provider: "nw", Strategy: "auto", Attempts: 2, CostUSD: 0.002,
	}))
	var buf bytes.Buffer
	s.print(&buf, "sess1")
	out := buf.String()
	if !strings.Contains(out, "route") {
		t.Fatalf("summary has no route line:\n%s", out)
	}
	for _, want := range []string{"nw", "auto", "fallback ×2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("route line does not mention %q:\n%s", want, out)
		}
	}
}

// A gateway that names no route leaves no route line: an empty one would read
// as a route that was chosen and not recorded.
func TestSummaryOmitsTheRouteWhenTheGatewayDidNotNameOne(t *testing.T) {
	s := newRunSummary()
	s.observe(payload(t, event.ModelResponded, event.ModelRespondedData{Model: "auto/cheap"}))
	var buf bytes.Buffer
	s.print(&buf, "sess1")
	if strings.Contains(buf.String(), "route") {
		t.Fatalf("summary invented a route:\n%s", buf.String())
	}
}
