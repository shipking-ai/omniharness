package fault

import (
	"errors"
	"strings"
	"testing"
)

// A Fault is one line: the sentence, then the action.
func TestFaultIsOneSentenceAndOneAction(t *testing.T) {
	f := Wrap(errors.New("dial tcp 127.0.0.1:20128: connectex: refused"),
		"OmniRoute is not running at http://127.0.0.1:20128",
		"start OmniRoute, then retry")
	got := f.Error()
	if strings.Contains(got, "\n") {
		t.Fatalf("a fault is more than one line: %q", got)
	}
	if !strings.Contains(got, "not running") || !strings.Contains(got, "start OmniRoute") {
		t.Fatalf("fault = %q, want the sentence and the action", got)
	}
	if strings.Contains(got, "connectex") {
		t.Fatalf("the raw error leaked into the default line: %q", got)
	}
}

// The full error is kept, not deleted: errors.Is still finds it.
func TestFaultKeepsTheCause(t *testing.T) {
	cause := errors.New("boom")
	f := Wrap(cause, "the store did not open", "check the folder")
	if !errors.Is(f, cause) {
		t.Fatal("the cause is not reachable through the fault")
	}
	if f.Detail == nil || f.Detail.Error() != "boom" {
		t.Fatalf("detail = %v", f.Detail)
	}
}

// --verbose and OMNIHARNESS_DEBUG=1 both turn the detail on.
func TestVerboseComesFromTheFlagOrTheEnvironment(t *testing.T) {
	SetVerbose(false)
	t.Setenv("OMNIHARNESS_DEBUG", "")
	if Verbose() {
		t.Fatal("verbose is on with no flag and no environment")
	}
	t.Setenv("OMNIHARNESS_DEBUG", "1")
	if !Verbose() {
		t.Fatal("OMNIHARNESS_DEBUG=1 did not turn the detail on")
	}
	t.Setenv("OMNIHARNESS_DEBUG", "")
	SetVerbose(true)
	if !Verbose() {
		t.Fatal("--verbose did not turn the detail on")
	}
	SetVerbose(false)
}
