package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"omniharness/internal/event"
)

// progress reports what a run is doing while it does it.
//
// Everything here goes to stderr. stdout belongs to the result: `run --json`
// has to stay machine-readable, and a script that captures stdout must not
// have to strip a status line out of a JSON document. The old code only
// streamed events when --headless was passed, so a plain `omniharness run`
// printed nothing at all until the task ended and looked hung.
//
// A terminal gets the step that is running now rewritten in place, so a model
// call taking a minute does not leave a column of half-finished lines: the
// reply replaces the line that was waiting for it. A pipe gets one plain line
// per step and no escape codes, because that is what a log wants.
type progress struct {
	out   io.Writer
	tty   bool
	quiet bool

	start time.Time

	// cost is summed from model.replied events. costKnown stays false until a
	// call reports a non-zero cost: an unpriced reply is not a free one, and
	// printing $0.00 for it would be a fabricated number.
	cost      float64
	costKnown bool

	// pending is true while a live line is on screen and not yet finished.
	pending bool
}

func newProgress(out io.Writer, tty, quiet bool) *progress {
	return &progress{out: out, tty: tty, quiet: quiet, start: time.Now()}
}

// Note prints a line that no event caused — a check about to be made, a server
// about to be started.
func (p *progress) Note(text string) { p.Line(text) }

// Pending shows the step that is running now. On a terminal it is the line the
// next completion will replace; on a pipe it is a line like any other.
func (p *progress) Pending(text string) {
	if p.quiet || text == "" {
		return
	}
	shown := text + " …"
	if !p.tty {
		fmt.Fprintln(p.out, p.stamped(shown))
		return
	}
	fmt.Fprintf(p.out, "\r\x1b[K%s", shown)
	p.pending = true
}

// Line finishes a step. On a terminal it replaces the pending line rather than
// adding one below it.
func (p *progress) Line(text string) {
	if p.quiet || text == "" {
		return
	}
	if p.tty && p.pending {
		fmt.Fprintf(p.out, "\r\x1b[K%s\n", p.stamped(text))
		p.pending = false
		return
	}
	fmt.Fprintln(p.out, p.stamped(text))
}

// Close ends a live line, so the shell prompt does not land on top of it.
func (p *progress) Close() {
	if p.quiet || !p.tty || !p.pending {
		return
	}
	fmt.Fprintln(p.out)
	p.pending = false
}

// Observe renders one runtime event. Events that start a long step become the
// pending line; events that finish one print a line.
func (p *progress) Observe(e event.Event) {
	if p.quiet {
		return
	}
	switch e.Type {
	case event.ModelRequested:
		var d event.ModelRequestedData
		if json.Unmarshal(e.Data, &d) == nil {
			p.Pending("asking " + d.Model)
		}
		return
	case event.ModelDelta:
		// The reply is arriving. On a terminal the line that asked for the
		// call becomes a running count, so a slow reply looks alive rather
		// than stuck; a pipe gets nothing, because one line per token is not
		// a log.
		if !p.tty {
			return
		}
		var d event.ModelDeltaData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		p.Pending(fmt.Sprintf("replying %s · %d chars", d.Model, d.Chars))
		return
	case event.ToolRequested:
		var d event.ToolRequestedData
		if json.Unmarshal(e.Data, &d) == nil {
			p.Pending("running " + d.Tool + toolTarget(d.Input))
		}
		return
	case event.EvaluationStarted:
		var d event.EvaluationData
		if json.Unmarshal(e.Data, &d) == nil {
			p.Pending("verifying with " + d.Evaluator)
		}
		return
	case event.ModelResponded:
		if cost, ok := measuredCost(e.Data); ok {
			p.cost += cost
			p.costKnown = true
		}
	}
	text := formatEvent(e)
	if text == "" {
		return
	}
	p.Line(text + p.tail(e.Type))
}

// tail adds how long the run took and what it cost to the events that end it.
// The cost appears only when the gateway measured one.
func (p *progress) tail(t event.Type) string {
	switch t {
	case event.TaskCompleted, event.TaskFailed, event.TaskCancelled, event.BudgetExceeded:
		s := " after " + p.elapsed()
		if p.costKnown {
			s += fmt.Sprintf(", spent $%.4f", p.cost)
		}
		return s
	}
	return ""
}

// stamped prefixes a line with how long the run has been going. Every line
// carries it, so a reader can tell a slow step from a stuck one without
// hunting for timestamps.
func (p *progress) stamped(text string) string {
	return fmt.Sprintf("%7s  %s", p.elapsed(), text)
}

func (p *progress) elapsed() string { return formatDuration(time.Since(p.start)) }

// measuredCost reports what one model reply cost, and whether it was priced at
// all. A zero is not a measurement.
func measuredCost(data json.RawMessage) (float64, bool) {
	var d event.ModelRespondedData
	if json.Unmarshal(data, &d) != nil || d.CostUSD <= 0 {
		return 0, false
	}
	return d.CostUSD, true
}

// toolTarget turns a tool's raw JSON arguments into the one word worth showing
// beside its name: the path, the command, the pattern. Anything unfamiliar is
// left out rather than dumped as JSON, which is unreadable at one line.
func toolTarget(input string) string {
	if input == "" {
		return ""
	}
	var args map[string]any
	if json.Unmarshal([]byte(input), &args) != nil {
		return ""
	}
	for _, key := range []string{"path", "command", "pattern", "glob"} {
		if v, ok := args[key].(string); ok && v != "" {
			return " " + truncate(strings.Join(strings.Fields(v), " "), 60)
		}
	}
	if v, ok := args["args"].([]any); ok && len(v) > 0 {
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return " " + truncate(strings.Join(parts, " "), 60)
		}
	}
	return ""
}
