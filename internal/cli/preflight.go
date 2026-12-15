package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"omniharness/internal/config"
	"omniharness/internal/gateway"
	"omniharness/internal/runtime"
)

// preflight checks the few things that make every later step fail: is the
// gateway there, does it want a key, is the chosen model in its catalog, can
// this directory be written to. It prints one line per check, in plain words,
// and stops with the single next thing to do.
//
// It never prompts. The key prompt belongs to ensureAuth, which runs after the
// gateway has been shown to answer: asking someone to paste a credential into
// a harness that cannot reach its server is the sequence this removes.
//
// Nothing here spends money. The catalog read costs nothing and runs once.
type preflightReport struct {
	// Lines are the checks, already formatted for a terminal.
	Lines []string
	// OK is true when nothing failed. A warning does not clear it.
	OK bool
	// Summary is the one sentence to act on when OK is false.
	Summary string
}

func (r *preflightReport) ok(name, detail string) {
	r.Lines = append(r.Lines, fmt.Sprintf("%-4s %-9s %s", "ok", name, detail))
}

func (r *preflightReport) warn(name, detail string) {
	r.Lines = append(r.Lines, fmt.Sprintf("%-4s %-9s %s", "warn", name, detail))
}

func (r *preflightReport) fail(name, detail, summary string) {
	r.Lines = append(r.Lines, fmt.Sprintf("%-4s %-9s %s", "FAIL", name, detail))
	if r.OK && summary != "" {
		r.Summary = summary
	}
	r.OK = false
}

// Print writes the checks to w. Nothing is written when there is nothing to
// say, so a healthy start is quiet on purpose.
func (r preflightReport) Print(w io.Writer) {
	for _, line := range r.Lines {
		fmt.Fprintln(w, line)
	}
}

// preflight runs the checks. It stops early when the gateway is not there:
// every other check either needs it or would blame the wrong thing.
func preflight(ctx context.Context, cfg config.Config, rt *runtime.Runtime) preflightReport {
	r := preflightReport{OK: true}

	// A cold OmniRoute can take tens of seconds to answer /v1/models, which
	// doctor already allows for. Use the same patience here rather than
	// declaring a live server dead.
	probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	diag := rt.Gateway.Diagnose(probeCtx)
	cancel()

	reachable := true
	switch diag.State {
	case gateway.AuthUnreachable:
		reachable = false
		r.fail("gateway", fmt.Sprintf("no answer from %s (%s)", cfg.OmniRoute.Endpoint, diag.Detail),
			fmt.Sprintf("start OmniRoute, then run `omniharness doctor` (endpoint: %s)", cfg.OmniRoute.Endpoint))
	case gateway.AuthMisconfigured:
		reachable = false
		r.fail("gateway", fmt.Sprintf("%s answered, but not like an OmniRoute gateway (%s)", cfg.OmniRoute.Endpoint, diag.Detail),
			"check OMNIROUTE_URL, then run `omniharness doctor`")
	default:
		r.ok("gateway", fmt.Sprintf("%s reachable (HTTP %d)", cfg.OmniRoute.Endpoint, diag.Status))
	}

	switch diag.State {
	case gateway.AuthOK:
		r.ok("auth", "key accepted")
	case gateway.AuthNotRequired:
		r.ok("auth", "not required by this server")
	case gateway.AuthNotConfigured:
		// Not a failure: ensureAuth asks for a key next, and only when there
		// is a terminal to ask on.
		r.ok("auth", "this server needs a key — it is asked for next")
	case gateway.AuthRejected:
		r.fail("auth", "the configured key was rejected",
			"check OMNIROUTE_API_KEY, then run `omniharness doctor`")
	}

	if reachable && diag.State != gateway.AuthRejected {
		r.checkCombo(ctx, cfg, rt)
	}

	r.checkWorkspace(cfg)

	if _, err := exec.LookPath("git"); err != nil {
		r.warn("git", "not on PATH — the git tool and the diff check need it")
	} else {
		r.ok("git", "found")
	}
	return r
}

// checkCombo answers the question a first run actually hits: is the model this
// config names available on this gateway? `auto/*` combos exist on any healthy
// instance, but a pinned provider/model does not.
func (r *preflightReport) checkCombo(ctx context.Context, cfg config.Config, rt *runtime.Runtime) {
	want := cfg.Models.Default
	if want == "" {
		r.fail("combo", "no model is configured",
			"run `omniharness stack` and pick one")
		return
	}
	// Short on purpose. A catalog that is still rebuilding is a warning, not a
	// failure: the run may well work while the list is unavailable.
	catCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	ids, err := rt.Gateway.ListCatalog(catCtx)
	cancel()
	if err != nil {
		r.warn("combo", fmt.Sprintf("%s could not be checked now (%s)", want, firstLine(err.Error())))
		return
	}
	for _, id := range ids {
		if id == want {
			r.ok("combo", fmt.Sprintf("%s is in the catalog (%s)", want, count(len(ids), "model")))
			return
		}
	}
	r.fail("combo", fmt.Sprintf("%s is not in this gateway's catalog", want),
		fmt.Sprintf("%s is not available on this gateway; run `omniharness stack` and pick one", want))
}

// checkWorkspace proves the directory can be written to, because every useful
// run writes something. The probe file is removed in the same call.
func (r *preflightReport) checkWorkspace(cfg config.Config) {
	root := cfg.Policy.WorkspaceRoot
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			r.fail("workspace", "the current directory cannot be read", "run from a directory you own")
			return
		}
		root = cwd
	}
	probe := filepath.Join(root, ".omniharness-write-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		r.fail("workspace", fmt.Sprintf("%s is not writable (%s)", root, firstLine(err.Error())),
			"start in a directory you can write to, or pass --workspace <dir>")
		return
	}
	_ = os.Remove(probe)
	r.ok("workspace", root+" is writable")
}

// firstLine keeps a multi-line error from breaking the one-check-per-line
// layout.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
