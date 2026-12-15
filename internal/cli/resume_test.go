package cli

import (
	"regexp"
	"strings"
	"testing"

	"omniharness/internal/gateway"
	"omniharness/internal/testutil"
)

// A resumed run must end the way a fresh one does. It used to print the task
// result and stop, so the second run of a session was the only one with no
// elapsed line, no files and no way back in.
func TestResumePrintsTheRunSummary(t *testing.T) {
	// Four steps: a resumed run replays the task, so it needs its own script
	// rather than the one the first run used up.
	write := testutil.FakeStep{ToolCalls: []gateway.ToolCall{
		testutil.ToolCall("c1", "write_file", `{"path":"hello.txt","content":"hi"}`),
	}}
	done := testutil.FakeStep{Content: "hello.txt is created"}
	fake := testutil.NewFakeOmniRoute(t, write, done, write, done)
	dir := t.TempDir()
	testutil.InitFakeWorkspace(t, dir)
	t.Setenv("OMNIHARNESS_DATA_DIR", dir)
	t.Setenv("OMNIHARNESS_WORKSPACE", dir)
	t.Setenv("OMNIHARNESS_ENDPOINT", fake.URL())

	root := NewRootCmd()
	root.SetArgs([]string{"run", "create hello.txt", "--headless"})
	first := captureStdout(t, func() {
		if err := root.Execute(); err != nil {
			t.Fatalf("run failed: %v", err)
		}
	})
	m := regexp.MustCompile(`omniharness resume ([0-9a-zA-Z_]+)`).FindStringSubmatch(first)
	if m == nil {
		t.Fatalf("the first run printed no resume line:\n%s", first)
	}
	sessionID := m[1]

	root2 := NewRootCmd()
	root2.SetArgs([]string{"resume", sessionID, "--headless"})
	second := captureStdout(t, func() {
		if err := root2.Execute(); err != nil {
			t.Fatalf("resume failed: %v", err)
		}
	})

	if !strings.Contains(second, "summary") {
		t.Fatalf("resume printed no summary:\n%s", second)
	}
	if !strings.Contains(second, "elapsed") {
		t.Fatalf("resume summary has no elapsed line:\n%s", second)
	}
	if !strings.Contains(second, "omniharness resume "+sessionID) {
		t.Fatalf("resume summary does not point back at the same session:\n%s", second)
	}
}
