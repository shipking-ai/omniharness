package cli

import (
	"strings"
	"testing"

	"omniharness/internal/config"
	"omniharness/internal/runtime"
	"omniharness/internal/testutil"
)

func preflightConfig(t *testing.T, endpoint, dir string) config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = endpoint
	cfg.Persistence.Dir = dir
	cfg.Policy.WorkspaceRoot = dir
	return cfg
}

func preflightRuntime(t *testing.T, cfg config.Config) *runtime.Runtime {
	t.Helper()
	rt, err := runtime.New(cfg, runtime.Options{})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt
}

// The happy path has to be quiet and complete: four checks and no advice.
func TestPreflightPassesOnAHealthyGateway(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t)
	fake.CatalogIDs = []string{"auto/best-coding", "fake/m1"}
	dir := t.TempDir()
	cfg := preflightConfig(t, fake.URL(), dir)
	cfg.Models.Default = "auto/best-coding"

	report := preflight(t.Context(), cfg, preflightRuntime(t, cfg))
	if !report.OK {
		t.Fatalf("healthy install failed preflight: %v\n%s", report.Summary, strings.Join(report.Lines, "\n"))
	}
	out := strings.Join(report.Lines, "\n")
	for _, want := range []string{"gateway", "auth", "combo", "workspace"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s check was reported:\n%s", want, out)
		}
	}
	if report.Summary != "" {
		t.Errorf("a passing preflight produced advice: %q", report.Summary)
	}
}

// A gateway that is not there is the first failure a new person meets. It must
// name the endpoint, the action, and the check command — and must not go on to
// blame the model combo for a server that never answered.
func TestPreflightStopsAtAnUnreachableGateway(t *testing.T) {
	dir := t.TempDir()
	cfg := preflightConfig(t, "http://127.0.0.1:1", dir)

	report := preflight(t.Context(), cfg, preflightRuntime(t, cfg))
	if report.OK {
		t.Fatal("an unreachable gateway passed preflight")
	}
	out := strings.Join(report.Lines, "\n")
	if !strings.Contains(out, "http://127.0.0.1:1") {
		t.Errorf("the endpoint was not named:\n%s", out)
	}
	if strings.Contains(out, "combo") {
		t.Errorf("the combo was checked against a gateway that never answered:\n%s", out)
	}
	if !strings.Contains(report.Summary, "start OmniRoute") || !strings.Contains(report.Summary, "omniharness doctor") {
		t.Errorf("summary does not say what to do next: %q", report.Summary)
	}
}

// A pinned provider/model that this gateway does not serve fails every run,
// and the fix is one command. Saying so at startup is the whole point.
func TestPreflightNamesAComboTheGatewayDoesNotHave(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t)
	fake.CatalogIDs = []string{"fake/m1", "fake/m2"}
	dir := t.TempDir()
	cfg := preflightConfig(t, fake.URL(), dir)
	cfg.Models.Default = "openai/not-here"

	report := preflight(t.Context(), cfg, preflightRuntime(t, cfg))
	if report.OK {
		t.Fatal("a missing model passed preflight")
	}
	if !strings.Contains(report.Summary, "omniharness stack") {
		t.Errorf("summary does not name the command that fixes it: %q", report.Summary)
	}
}

// A server that wants a key is not a fault at this stage: the key prompt runs
// next, and only on a terminal. Failing here would be telling someone their
// install is broken when it is waiting for one paste.
func TestPreflightTreatsAMissingKeyAsTheNextStep(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t)
	fake.RequireAPIKey = "sk-required"
	fake.CatalogIDs = []string{"auto/best-coding"}
	dir := t.TempDir()
	cfg := preflightConfig(t, fake.URL(), dir)
	cfg.Models.Default = "auto/best-coding"

	report := preflight(t.Context(), cfg, preflightRuntime(t, cfg))
	if !report.OK {
		t.Fatalf("a missing key stopped preflight: %v\n%s", report.Summary, strings.Join(report.Lines, "\n"))
	}
	if !strings.Contains(strings.Join(report.Lines, "\n"), "asked for next") {
		t.Errorf("the report does not say the key comes next:\n%s", strings.Join(report.Lines, "\n"))
	}
}

// The wiring, not just the checks: `start` on a machine with no gateway must
// stop with one actionable sentence and never open the cockpit.
func TestStartCommandStopsBeforeTheTUIRuns(t *testing.T) {
	dir := t.TempDir()
	testutil.InitFakeWorkspace(t, dir)
	t.Setenv("OMNIHARNESS_DATA_DIR", dir)
	t.Setenv("OMNIHARNESS_WORKSPACE", dir)
	t.Setenv("OMNIROUTE_URL", "http://127.0.0.1:1")

	root := NewRootCmd()
	root.SetArgs([]string{"start"})
	var stderr string
	var err error
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() { err = root.Execute() })
	})
	if err == nil {
		t.Fatal("start succeeded with no reachable gateway")
	}
	if !strings.Contains(err.Error(), "start OmniRoute") {
		t.Errorf("error does not name the next step: %v", err)
	}
	if !strings.Contains(stderr, "FAIL") || !strings.Contains(stderr, "gateway") {
		t.Errorf("the failing check was not printed: %q", stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("start wrote to stdout: %q", stdout)
	}
}
