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

	// route is the last route the gateway named: who answered, the strategy
	// it applied and whether it had to fall back. Empty when it named none,
	// so the summary can leave the line out rather than invent one.
	routeProvider string
	routeStrategy string
	routeAttempts int

	// quota is the one short headroom line, when the gateway reported one.
	quota string

	files []string
	seen  map[string]bool

	checks []checkRun

	// pending holds the path or command of a call that has been requested and
	// not yet finished, keyed by tool name, so a check prints the command it
	// ran rather than only the tool it ran.
	pending map[string][]string
}

// checkRun is one command a run used to prove its work, and how it ended.
type checkRun struct {
	tool    string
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
		if d.Provider != "" || d.Strategy != "" {
			s.routeProvider = d.Provider
			s.routeStrategy = d.Strategy
			s.routeAttempts = d.Attempts
		}
	case event.ToolRequested:
		var d event.ToolRequestedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		// Path and Command are the fields the tool was given, not a rendering of
		// them, so a call that names a file always names it here.
		if d.Tool == "write_file" && d.Path != "" && !s.seen[d.Path] {
			s.seen[d.Path] = true
			s.files = append(s.files, d.Path)
		}
		s.pending[d.Tool] = append(s.pending[d.Tool], d.Command)
	case event.ToolCompleted, event.ToolFailed:
		var d event.ToolFinishedData
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		if d.Tool != "run_command" {
			return
		}
		var command string
		if q := s.pending[d.Tool]; len(q) > 0 {
			command, s.pending[d.Tool] = q[0], q[1:]
		}
		s.checks = append(s.checks, checkRun{
			tool:    d.Tool,
			command: command,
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

// print writes the summary. Every line is a fact from the stream; a figure that
// was never measured does not appear at all.
func (s *runSummary) print(w io.Writer, sessionID string) {
	// A heading line, not a rule across the terminal: the interface elsewhere
	// names a block in one plain word and lets spacing separate it from the
	// block above. A drawn rule is the only decorated line the terminal would
	// have, and it reads as a box that was never finished.
	fmt.Fprintln(w)
	fmt.Fprintln(w, "summary")
	fmt.Fprintf(w, "%-8s %s\n", "elapsed", formatDuration(time.Since(s.started)))

	// Which route answered. The model the user asked for and the model that
	// replied are often not the same one, and a fallback is worth knowing
	// about after the run as much as during it.
	if s.routeProvider != "" || s.routeStrategy != "" {
		line := s.routeProvider
		if s.routeStrategy != "" {
			if line != "" {
				line += " · "
			}
			line += s.routeStrategy
		}
		if s.routeAttempts > 1 {
			line += fmt.Sprintf(" · fallback ×%d", s.routeAttempts)
		}
		fmt.Fprintf(w, "%-8s %s\n", "route", line)
	}

	if s.quota != "" {
		fmt.Fprintf(w, "%-8s %s\n", "quota", s.quota)
	}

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
			// The command is a field now, so this fallback is only reached by an
			// evaluator (which has no command) — and it names the tool rather
			// than admitting to a gap.
			name := c.command
			if name == "" {
				name = c.tool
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
