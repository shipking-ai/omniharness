package cli

import (
	"bytes"
	"strings"
	"testing"

	"omniharness/internal/testutil"
)

const usageFixture = `{"plan":"Copilot Free","tokenBasedBilling":true,"resetDate":"2027-01-01","quotas":{"chat":{"used":0,"total":200,"remaining":200,"remainingPercentage":100,"resetAt":"2027-01-01T00:00:00.000Z","unlimited":false},"completions":{"used":1900,"total":2000,"remaining":100,"remainingPercentage":5,"resetAt":"2027-01-01T00:00:00.000Z","unlimited":false},"ai_credits":{"used":0,"total":0,"unlimited":true}},"speed":{"avgTps":11.66,"samples":4}}`

// The command lists one line per connection: plan, quota, credits, reset.
func TestUsageCommandListsConnections(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	fake.UsageJSON = usageFixture
	fake.KeysJSON = `{"keys":[{"key":"sk-test","keyPrefix":"sk-test","usageLimitEnabled":false}]}`

	path := tempConfigPath(t)
	root := NewRootCmd()
	rootOpts.ConfigPath = path
	rootOpts.Endpoint = fake.URL()
	root.SetArgs([]string{"usage"})
	out := captureStdout(t, func() {
		if err := root.Execute(); err != nil {
			t.Fatalf("usage: %v", err)
		}
	})
	for _, want := range []string{"usage", "Copilot Free", "chat 0/200", "completions 1900/2000", "ai_credits unlimited", "resets 2027-01-01"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage output is missing %q:\n%s", want, out)
		}
	}
}

// A gateway that offers no usage route is one line per connection, not a stack
// trace, and the command says so once at the end.
func TestUsageCommandSaysWhenNothingIsReadable(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})

	path := tempConfigPath(t)
	root := NewRootCmd()
	rootOpts.ConfigPath = path
	rootOpts.Endpoint = fake.URL()
	root.SetArgs([]string{"usage"})
	out := captureStdout(t, func() {
		if err := root.Execute(); err != nil {
			t.Fatalf("usage: %v", err)
		}
	})
	if !strings.Contains(out, "not readable") {
		t.Fatalf("no per-connection line:\n%s", out)
	}
	if !strings.Contains(out, "no connection reported usage") {
		t.Fatalf("no summary line:\n%s", out)
	}
	if strings.Contains(out, "goroutine") {
		t.Fatalf("a stack trace reached the user:\n%s", out)
	}
}

// The summary shows the headroom line when the gateway reported one, and no
// line at all when it did not.
func TestSummaryPrintsTheQuotaLine(t *testing.T) {
	s := newRunSummary()
	s.quota = "quota completions 1900/2000 · ai_credits unlimited"
	var buf bytes.Buffer
	s.print(&buf, "sess1")
	if !strings.Contains(buf.String(), "quota    quota completions 1900/2000") {
		t.Fatalf("summary has no quota line:\n%s", buf.String())
	}

	empty := newRunSummary()
	var buf2 bytes.Buffer
	empty.print(&buf2, "sess1")
	if strings.Contains(buf2.String(), "quota") {
		t.Fatalf("summary invented a quota line:\n%s", buf2.String())
	}
}
