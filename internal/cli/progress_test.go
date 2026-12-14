package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"omniharness/internal/event"
	"omniharness/internal/gateway"
	"omniharness/internal/testutil"
)

// A `run` with no flags printed nothing until the task ended, because events
// were only streamed with --headless. A task that takes a minute looked like a
// hang. This is the headline case: no flags, progress on stderr.
func TestRunPrintsProgressWithoutHeadless(t *testing.T) {
	// A file task that never calls a tool is a failed run now, so the script
	// reads the file first: the point here is the progress line, not the rule.
	fake := testutil.NewFakeOmniRoute(t,
		testutil.FakeStep{ToolCalls: []gateway.ToolCall{
			testutil.ToolCall("c1", "read_file", `{"path":"README.md"}`),
		}},
		testutil.FakeStep{Content: "all done"},
	)
	dir := t.TempDir()
	testutil.InitFakeWorkspace(t, dir)
	t.Setenv("OMNIHARNESS_DATA_DIR", dir)
	t.Setenv("OMNIHARNESS_WORKSPACE", dir)
	t.Setenv("OMNIHARNESS_ENDPOINT", fake.URL())

	root := NewRootCmd()
	root.SetArgs([]string{"run", "Fix the typo in README.md."})
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() { _ = root.Execute() })
	})
	if !strings.Contains(stderr, "strategy: direct") {
		t.Fatalf("a plain run printed no progress at all; stderr=%q", stderr)
	}
	// formatEvent renders the reason in brackets; printTaskResult does not, so
	// this distinguishes the live line from the result table.
	if strings.Contains(stdout, "strategy: direct (") || strings.Contains(stdout, "analyzed:") {
		t.Fatalf("progress leaked into stdout, which belongs to the result: %q", stdout)
	}
	if !strings.Contains(stdout, "task result") {
		t.Fatalf("stdout should still carry the result table: %q", stdout)
	}
}

// A pipe gets plain lines: no carriage returns, no escape codes. Anything else
// corrupts a captured log.
func TestProgressPipeWritesPlainLines(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, false, false)
	p.Pending("asking auto/best-coding")
	p.Line("model reply auto/best-coding (in=10 out=5 $0.0100 2.0s)")
	p.Close()

	out := buf.String()
	if strings.ContainsAny(out, "\r\x1b") {
		t.Fatalf("pipe output contains terminal control codes: %q", out)
	}
	if !strings.Contains(out, "asking auto/best-coding …") {
		t.Errorf("the pending step was not reported: %q", out)
	}
	if !strings.Contains(out, "model reply auto/best-coding") {
		t.Errorf("the completion was not reported: %q", out)
	}
}

// On a terminal the completion replaces the line that was waiting for it, so a
// long run does not scroll a column of half-finished lines.
func TestProgressTerminalReplacesThePendingLine(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, true, false)
	p.Pending("asking auto/best-coding")
	p.Line("model reply auto/best-coding")
	p.Close()

	out := buf.String()
	if !strings.Contains(out, "\r\x1b[K") {
		t.Fatalf("terminal output did not rewrite in place: %q", out)
	}
	if got := strings.Count(out, "\n"); got != 1 {
		t.Fatalf("terminal output ended %d lines, want 1 (the pending line must be replaced, not added to): %q", got, out)
	}
}

// Close matters on its own: a run that ends while a step is pending must not
// leave the shell prompt on the same line.
func TestProgressCloseEndsPendingLine(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, true, false)
	p.Pending("asking auto/best-coding")
	p.Close()
	if !strings.HasSuffix(buf.String(), "\n") {
		t.Fatalf("Close left the live line open: %q", buf.String())
	}
}

// An unpriced reply is not a free one. The old surfaces showed "$0.0000" for
// runs whose cost was never measured, which reads as "this run was free".
func TestProgressShowsCostOnlyWhenMeasured(t *testing.T) {
	done := completedTask(t)

	var unpriced bytes.Buffer
	p := newProgress(&unpriced, false, false)
	p.Observe(modelReplied(t, 0))
	p.Observe(done)
	if strings.Contains(unpriced.String(), "$") {
		t.Fatalf("cost printed for an unpriced run: %q", unpriced.String())
	}

	var priced bytes.Buffer
	p2 := newProgress(&priced, false, false)
	p2.Observe(modelReplied(t, 0.25))
	p2.Observe(done)
	if !strings.Contains(priced.String(), "$0.2500") {
		t.Fatalf("measured cost missing: %q", priced.String())
	}
}

// A denied tool is a denial, not work that happened.
func TestProgressReportsDeniedToolAsDenied(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, false, false)
	p.Observe(toolFinished(t, event.ToolFinishedData{Tool: "write_file", Status: "denied"}))

	out := buf.String()
	if strings.Contains(out, "tool ok") {
		t.Fatalf("denied call rendered as a success: %q", out)
	}
	if !strings.Contains(out, "denied") || !strings.Contains(out, "write_file") {
		t.Fatalf("denial not named: %q", out)
	}
}

// The tool line names the thing being touched, not the whole JSON argument.
func TestProgressToolPendingNamesItsTarget(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, false, false)
	p.Observe(eventOf(t, event.ToolRequested, event.ToolRequestedData{
		Tool: "read_file", Risk: "low", Input: `{"path":"internal/cli/run.go"}`,
	}))
	if !strings.Contains(buf.String(), "running read_file internal/cli/run.go") {
		t.Fatalf("tool line does not name its target: %q", buf.String())
	}
}

func TestProgressQuietPrintsNothing(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, false, true)
	p.Note("checking the gateway")
	p.Pending("asking auto/best-coding")
	p.Observe(completedTask(t))
	p.Close()
	if buf.Len() != 0 {
		t.Fatalf("--quiet printed %q", buf.String())
	}
}

func eventOf(t *testing.T, typ event.Type, data any) event.Event {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return event.Event{Type: typ, Data: raw}
}

func completedTask(t *testing.T) event.Event {
	t.Helper()
	return eventOf(t, event.TaskCompleted, event.TaskCompletedData{})
}

func modelReplied(t *testing.T, cost float64) event.Event {
	t.Helper()
	return eventOf(t, event.ModelResponded, event.ModelRespondedData{
		Model: "auto/best-coding", TokensIn: 10, TokensOut: 5, CostUSD: cost,
	})
}

// While the reply streams, the live line says so and counts what has arrived.
// Before this the line stayed on "asking …" until the whole reply landed.
func TestProgressCountsStreamedText(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, true, false)
	p.Observe(eventOf(t, event.ModelRequested, event.ModelRequestedData{Model: "auto/cheap"}))
	p.Observe(eventOf(t, event.ModelDelta, event.ModelDeltaData{Model: "auto/cheap", Text: "hel", Chars: 42}))

	out := buf.String()
	if !strings.Contains(out, "replying auto/cheap") || !strings.Contains(out, "42 chars") {
		t.Fatalf("live line during a stream = %q", out)
	}

	// A pipe gets no per-token line: one line per token is not a log.
	var piped bytes.Buffer
	p2 := newProgress(&piped, false, false)
	p2.Observe(eventOf(t, event.ModelDelta, event.ModelDeltaData{Model: "auto/cheap", Chars: 42}))
	if strings.Contains(piped.String(), "replying") {
		t.Fatalf("a non-terminal got a stream line per chunk: %q", piped.String())
	}
}

// The reply line names the route the gateway took and says when a fallback
// happened. "via nw" alone leaves the reader guessing why a different model
// answered than the one they asked for.
func TestProgressNamesTheRouteAndFallback(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, false, false)
	p.Observe(eventOf(t, event.ModelResponded, event.ModelRespondedData{
		Model: "auto/cheap", Provider: "nw", Strategy: "auto", Attempts: 2,
		TokensIn: 10, TokensOut: 5, CostUSD: 0.002,
	}))
	out := buf.String()
	for _, want := range []string{"via nw", "auto", "fallback ×2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("reply line %q does not mention %q", out, want)
		}
	}

	// No fallback note when the gateway needed one attempt.
	var one bytes.Buffer
	p2 := newProgress(&one, false, false)
	p2.Observe(eventOf(t, event.ModelResponded, event.ModelRespondedData{
		Model: "auto/cheap", Provider: "nw", Strategy: "single", Attempts: 1,
	}))
	if strings.Contains(one.String(), "fallback") {
		t.Fatalf("a single-attempt reply claims a fallback: %q", one.String())
	}
}
