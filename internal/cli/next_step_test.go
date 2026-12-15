package cli

import (
	"strings"
	"testing"

	"omniharness/internal/testutil"
)

// A failing doctor check has to say what to do, not only what is wrong. The
// person reading it is usually at the start of their first run.
func TestDoctorNamesTheFixWhenTheGatewayIsDown(t *testing.T) {
	t.Setenv("OMNIHARNESS_DATA_DIR", t.TempDir())
	t.Setenv("OMNIROUTE_URL", "http://127.0.0.1:1")

	root := NewRootCmd()
	root.SetArgs([]string{"doctor"})
	out := captureStdout(t, func() { _ = root.Execute() })

	if !strings.Contains(out, "start OmniRoute") {
		t.Errorf("the failing endpoint check does not name the fix:\n%s", out)
	}
}

// `resume typo` is a common mistake. The error must point at the command that
// shows the ids that do exist.
func TestResumeNamesTheCommandThatListsSessions(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t) // anonymous: no key prompt
	t.Setenv("OMNIHARNESS_DATA_DIR", t.TempDir())
	t.Setenv("OMNIROUTE_URL", fake.URL())
	t.Setenv("OMNIROUTE_API_KEY", "")

	root := NewRootCmd()
	root.SetArgs([]string{"resume", "no-such-session"})
	var err error
	_ = captureStdout(t, func() { err = root.Execute() })

	if err == nil {
		t.Fatal("resuming a session that does not exist succeeded")
	}
	if !strings.Contains(err.Error(), "omniharness sessions") {
		t.Errorf("error does not name the listing command: %v", err)
	}
}
