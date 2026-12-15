package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omniharness/internal/config"
)

// fixFixture returns a config whose data directory does not exist yet, and an
// endpoint that refuses at once so the combo lookup does not reach the network.
func fixFixture(t *testing.T) (config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(filepath.Join(dir, "missing.toml"))
	if err != nil {
		t.Fatalf("load default config: %v", err)
	}
	cfg.OmniRoute.Endpoint = "http://127.0.0.1:1"
	cfg.Persistence.Dir = filepath.Join(dir, "data", "sessions")
	return cfg, filepath.Join(dir, "omniharness.toml")
}

// A check that writes to disk is not a check. `doctor` used to create the data
// directory on its way through the report, so the one command people run to
// find out what is wrong changed the machine first.
func TestDoctorFixAsksBeforeItWrites(t *testing.T) {
	cfg, path := fixFixture(t)
	var out bytes.Buffer
	err := runDoctorFix(context.Background(), cfg, path, strings.NewReader("n\n"), &out, false)
	if err != nil {
		t.Fatalf("runDoctorFix: %v", err)
	}
	if _, err := os.Stat(cfg.Persistence.Dir); err == nil {
		t.Error("the data directory was created before anyone said yes")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the config file was written before anyone said yes")
	}
	if !strings.Contains(out.String(), "Apply these changes?") {
		t.Errorf("the plan was not put in front of the person:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "nothing was changed") {
		t.Errorf("a no was not reported:\n%s", out.String())
	}
}

// The report itself must leave the filesystem alone. This is the check the
// old code broke by creating the directory as a side effect.
func TestPersistenceDirCheckCreatesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not", "there")
	got := persistenceDirCheck(dir)
	if got.Level != "FAIL" {
		t.Errorf("level = %q, want FAIL for a directory that is not there", got.Level)
	}
	if !strings.Contains(got.Detail, "doctor --fix") {
		t.Errorf("detail = %q, want the command that fixes it", got.Detail)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the check created the directory it was asked to look at")
	}
}

// Saying yes applies exactly the plan that was printed, and then names the one
// command to run next.
func TestDoctorFixAppliesWhatItPrinted(t *testing.T) {
	cfg, path := fixFixture(t)
	var out bytes.Buffer
	if err := runDoctorFix(context.Background(), cfg, path, strings.NewReader("y\n"), &out, false); err != nil {
		t.Fatalf("runDoctorFix: %v", err)
	}
	if _, err := os.Stat(cfg.Persistence.Dir); err != nil {
		t.Errorf("the data directory was not created: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the config file was not written: %v", err)
	}
	if !strings.Contains(out.String(), "done   ") {
		t.Errorf("an applied change was not reported:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "next:  omniharness start") {
		t.Errorf("the next command is missing:\n%s", out.String())
	}
	// Nothing may start a run or call a model.
	for _, banned := range []string{"task", "model call made"} {
		if strings.Contains(strings.ToLower(out.String()), "starting "+banned) {
			t.Errorf("the fix claims to have started something: %q", banned)
		}
	}
}

// With nothing to change, --fix says so and still names the next command. It
// must not ask a question with only one meaningless answer.
func TestDoctorFixWithNothingToDoDoesNotAsk(t *testing.T) {
	cfg, path := fixFixture(t)
	if err := os.MkdirAll(cfg.Persistence.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteDefault(path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runDoctorFix(context.Background(), cfg, path, strings.NewReader(""), &out, false); err != nil {
		t.Fatalf("runDoctorFix: %v", err)
	}
	if strings.Contains(out.String(), "Apply these changes?") {
		t.Errorf("it asked for permission to do nothing:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "nothing to fix") {
		t.Errorf("the empty plan was not explained:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "next:  omniharness start") {
		t.Errorf("the next command is missing:\n%s", out.String())
	}
}

// A blank line at the prompt is a no. This is the last step before a file on
// someone's disk changes.
func TestDoctorFixTreatsSilenceAsNo(t *testing.T) {
	for _, answer := range []string{"\n", "", "n\n", "no\n", "yess\n"} {
		if confirm(strings.NewReader(answer)) {
			t.Errorf("%q was read as a yes", answer)
		}
	}
	for _, answer := range []string{"y\n", "Y\n", "yes\n", " yes \n"} {
		if !confirm(strings.NewReader(answer)) {
			t.Errorf("%q was read as a no", answer)
		}
	}
}
