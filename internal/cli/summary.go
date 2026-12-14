package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"omniharness/internal/event"
)

// runSummary is what a run tells you when it stops: how long it took, what it
// cost, which files it changed, which checks it ran and how each ended, and the
// command that picks the session back up. It is collected from the same event
// stream the progress line reads, so it can only report what happened.
type runSummary struct {
	started time.Time
	costUSD float64
	priced  bool

	files []string
	seen  map[string]bool

	checks []checkRun

	// pending holds the arguments of a tool call that has been requested and
	// not yet finished, keyed by tool name, so a check can be printed with the
	// command it ran rather than only its name.
	pending map[string][]string
}

// checkRun is one command a run used to prove its work, and how it ended.
type checkRun struct {
	command string
	status  string
	took    time.Duration
}

func newRunSummary() *runSummary {
	return &runSummary{started: time.Now(), seen: map[string]bool{}, pending: map[string][]string{}}
}

// observe folds one event into the summary.
func (s *runSummary) observe(e event.Event) {
	switch e.Type {
	case event.ModelResponded:
		var d event.ModelRespondedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		if d.CostUSD > 0 {
			s.costUSD += d.CostUSD
			s.priced = true
		}
	case event.ToolRequested:
		var d event.ToolRequestedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		if d.Tool == "write_file" {
			if p := argField(d.Input, "path"); p != "" && !s.seen[p] {
				s.seen[p] = true
				s.files = append(s.files, p)
			}
		}
		s.pending[d.Tool] = append(s.pending[d.Tool], d.Input)
	case event.ToolCompleted, event.ToolFailed:
		var d event.ToolFinishedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		if d.Tool != "run_command" {
			return
		}
		var input string
		if q := s.pending[d.Tool]; len(q) > 0 {
			input, s.pending[d.Tool] = q[0], q[1:]
		}
		s.checks = append(s.checks, checkRun{
			command: argField(input, "command"),
			status:  d.Status,
			took:    d.Duration,
		})
	case event.EvaluationComplete:
		var d event.EvaluationCompletedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		s.checks = append(s.checks, checkRun{command: d.Evaluator, status: d.Outcome})
	}
}

// argField pulls one string field out of a tool call's JSON arguments. The
// event carries those arguments clipped, so a field that did not survive the
// clip comes back empty and the summary says less rather than guessing.
func argField(input, field string) string {
	key := `"` + field + `"`
	i := strings.Index(input, key)
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(input[i+len(key):], " \t")
	if !strings.HasPrefix(rest, ":") {
		return ""
	}
	rest = strings.TrimLeft(rest[1:], " \t")
	if !strings.HasPrefix(rest, `"`) {
		return ""
	}
	rest = rest[1:]
	// The closing quote may have been clipped away; the value up to the end is
	// still the value.
	if k := strings.Index(rest, `"`); k >= 0 {
		return rest[:k]
	}
	return strings.TrimSuffix(rest, "}")
}

// print writes the summary. Every line is a fact from the stream; a figure that
// was never measured does not appear at all.
func (s *runSummary) print(w io.Writer, sessionID string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "── summary ───────────────────────────────────")
	fmt.Fprintf(w, "%-8s %s\n", "elapsed", formatDuration(time.Since(s.started)))

	if s.priced {
		fmt.Fprintf(w, "%-8s $%.4f\n", "cost", s.costUSD)
	}

	if len(s.files) > 0 {
		shown := s.files
		more := 0
		if len(shown) > 3 {
			more = len(shown) - 3
			shown = shown[:3]
		}
		line := fmt.Sprintf("%d changed · %s", len(s.files), strings.Join(shown, ", "))
		if more > 0 {
			line += fmt.Sprintf(", +%d more", more)
		}
		fmt.Fprintf(w, "%-8s %s\n", "files", line)
	}

	if len(s.checks) > 0 {
		passed := 0
		for _, c := range s.checks {
			if checkPassed(c.status) {
				passed++
			}
		}
		fmt.Fprintf(w, "%-8s %d run, %d passed\n", "checks", len(s.checks), passed)
		for _, c := range s.checks {
			name := c.command
			if name == "" {
				name = "(command not recorded)"
			}
			took := ""
			if c.took > 0 {
				took = " " + formatDuration(c.took)
			}
			fmt.Fprintf(w, "         %-4s %s%s\n", checkMark(c.status), name, took)
		}
	}

	fmt.Fprintf(w, "%-8s omniharness resume %s\n", "resume", sessionID)
}

// checkPassed reads the several verdict words a check can end with, so the
// count does not call a policy denial a pass.
func checkPassed(status string) bool {
	switch strings.ToLower(status) {
	case "completed", "ok", "pass", "pass_with_warnings":
		return true
	}
	return false
}

func checkMark(status string) string {
	if checkPassed(status) {
		return "ok"
	}
	return "FAIL"
}
