package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The fixtures are real responses captured from a live gateway: chat and
// completions as integers, credits as a fraction, and speed with fractional
// rates.
func TestUsageDecodesTheRealPayload(t *testing.T) {
	raw, err := os.ReadFile("testdata/usage_connection.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/usage/") {
			t.Errorf("path = %s, want /api/usage/<id>", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
	}))
	defer srv.Close()

	c := New(srv.URL, 5*time.Second, "k")
	u, err := c.Usage(context.Background(), "conn-1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u == nil {
		t.Fatal("usage returned nil for a real payload")
	}
	if u.Plan != "Copilot Free" {
		t.Fatalf("plan = %q", u.Plan)
	}
	if u.ResetDate != "2027-01-01" {
		t.Fatalf("reset = %q", u.ResetDate)
	}
	chat := u.Quotas["chat"]
	if chat.Used == nil || *chat.Used != 0 || chat.Total == nil || *chat.Total != 200 {
		t.Fatalf("chat quota = %+v, want 0/200", chat)
	}
	if chat.RemainingPercent == nil || *chat.RemainingPercent != 100 {
		t.Fatalf("chat remainingPercent = %v", chat.RemainingPercent)
	}
	credits := u.Quotas["ai_credits"]
	if !credits.Unlimited {
		t.Fatal("ai_credits should be unlimited in this payload")
	}
	if u.Speed.AvgTps == 0 || u.Speed.Samples == 0 {
		t.Fatalf("speed did not decode: %+v", u.Speed)
	}
}

// A fractional number must decode: the whole document is lost when it does not,
// which is how the routing log was invisible for a release.
func TestUsageDecodesFractionalNumbers(t *testing.T) {
	body := `{"plan":"Fractional","quotas":{"chat":{"used":5.5,"total":10.25,"remaining":4.75,"remainingPercentage":46.341463,"unlimited":false},"ai_credits":{"used":0,"total":0,"unlimited":true}},"speed":{"avgTps":11.66,"lastTps":15.29,"avgTtftMs":951.5,"samples":4}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()

	u, err := New(srv.URL, 5*time.Second, "").Usage(context.Background(), "c")
	if err != nil {
		t.Fatalf("fractional payload did not decode: %v", err)
	}
	if got := *u.Quotas["chat"].RemainingPercent; got < 46 || got > 47 {
		t.Fatalf("remainingPercent = %v, want 46.34", got)
	}
	if u.Speed.AvgTtftMs != 951.5 {
		t.Fatalf("avgTtftMs = %v", u.Speed.AvgTtftMs)
	}
}

// A gateway with no usage endpoint is not an error, and it proves nothing.
func TestUsageWithNoEndpointReturnsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":{"message":"Unknown API route: /api/usage/x"}}`))
	}))
	defer srv.Close()

	u, err := New(srv.URL, 5*time.Second, "").Usage(context.Background(), "x")
	if err != nil {
		t.Fatalf("a missing usage endpoint is not an error: %v", err)
	}
	if u != nil {
		t.Fatalf("usage = %+v, want nil", u)
	}
}

// The line names the tightest quota and the credit balance, and nothing at all
// when nothing was measured.
func TestHeadroomNamesTheTightestQuota(t *testing.T) {
	u := &ConnectionUsage{Quotas: map[string]Quota{
		"chat":        {Used: f64(12), Total: f64(200), RemainingPercent: f64(94)},
		"completions": {Used: f64(1900), Total: f64(2000), RemainingPercent: f64(5)},
		"ai_credits":  {Unlimited: true},
	}}
	got := u.Headroom()
	if !strings.Contains(got, "quota completions 1900/2000") {
		t.Fatalf("headroom = %q, want the tightest quota", got)
	}
	if !strings.Contains(got, "ai_credits unlimited") {
		t.Fatalf("headroom = %q, want the unlimited credits named", got)
	}

	var none *ConnectionUsage
	if none.Headroom() != "" {
		t.Fatalf("nil usage printed %q", none.Headroom())
	}
	empty := &ConnectionUsage{}
	if empty.Headroom() != "" {
		t.Fatalf("empty usage printed %q", empty.Headroom())
	}
}

// The key limits are money, and they are absent unless an operator set them.
// "No limit" must print nothing: a "$0.00 limit" reads as a real ceiling.
func TestKeyLimitsReadThisKeyOnly(t *testing.T) {
	raw, err := os.ReadFile("testdata/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string][]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	key := doc["keys"][0]
	prefix, _ := key["keyPrefix"].(string)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(raw)
	}))
	defer srv.Close()

	// The client holds the key whose prefix the fixture kept.
	c := New(srv.URL, 5*time.Second, prefix+"-rest-of-key")
	l, err := c.KeyLimits(context.Background())
	if err != nil {
		t.Fatalf("limits: %v", err)
	}
	if l == nil || !l.Found {
		t.Fatalf("limits = %+v, want this key found by prefix", l)
	}
	if l.UsageLimitEnabled {
		t.Fatal("this key has usageLimitEnabled false in the fixture")
	}
	if got := l.Money(); got != "" {
		t.Fatalf("money = %q, want nothing for a key with no limit", got)
	}
}

// With a real limit set, the money is shown.
func TestKeyLimitsShowMoneyWhenSet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"keys":[{"key":"sk-test-123456","keyPrefix":"sk-test-","usageLimitEnabled":true,"dailyUsageLimitUsd":2.5,"weeklyUsageLimitUsd":10}]}`))
	}))
	defer srv.Close()

	l, err := New(srv.URL, 5*time.Second, "sk-test-123456").KeyLimits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := l.Money()
	if !strings.Contains(got, "daily $2.50") || !strings.Contains(got, "weekly $10.00") {
		t.Fatalf("money = %q", got)
	}
}
