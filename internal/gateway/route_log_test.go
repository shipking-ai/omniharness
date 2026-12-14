package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// streamServer serves a streamed completion with no route headers, plus the
// routing log the gateway writes for it. This is the live shape: the chunks
// name the model and carry usage, and nothing else.
func streamServer(t *testing.T, events []RoutingEvent) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		write := func(s string) { fmt.Fprintf(w, "data: %s\n\n", s) }
		write(`{"id":"chatcmpl-keepalive","object":"chat.completion.chunk","model":"keepalive","choices":[]}`)
		write(`{"id":"req-1","object":"chat.completion.chunk","model":"agnes-3.0-flash","choices":[{"index":0,"delta":{"content":"pong"}}]}`)
		write(`{"id":"req-1","object":"chat.completion.chunk","model":"agnes-3.0-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":76,"completion_tokens":3,"total_tokens":79}}`)
		write("[DONE]")
	})
	mux.HandleFunc("/v1/explain/routing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Encoded the way the live gateway does it: fractional ttftMs and
		// itlMs. A struct that reads them as integers cannot decode this at
		// all, which made the routing log unusable against a real gateway.
		raw := make([]map[string]any, 0, len(events))
		for _, e := range events {
			m := map[string]any{
				"requestId": e.RequestID, "provider": e.Provider, "model": e.Model,
				"strategy": e.Strategy, "ts": e.TS, "retries": e.Retries,
				"fallbackUsed": e.FallbackUsed, "outcome": "success",
				"ttftMs": 715.875900000101, "itlMs": 1.4478600000031292,
			}
			if e.InputTokens != nil {
				m["inputTokens"] = *e.InputTokens
			}
			if e.OutputTokens != nil {
				m["outputTokens"] = *e.OutputTokens
			}
			if e.Cost != nil {
				m["cost"] = *e.Cost
			}
			raw = append(raw, m)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "routing_explain", "events": raw})
	})
	return httptest.NewServer(mux)
}

// A streamed reply carries no X-OmniRoute-* headers, so the provider, strategy,
// cost and retry count are read from the gateway's routing log. Without this the
// live line a user watches during a run can name no route at all.
func TestStreamedReplyTakesItsRouteFromTheRoutingLog(t *testing.T) {
	now := time.Now().UnixMilli()
	events := []RoutingEvent{
		{RequestID: "other", Provider: "nw", Model: "gemini-3.7-flash", Strategy: "auto", TS: now, InputTokens: i64(120), OutputTokens: i64(9)},
		{RequestID: "req-1", Provider: "agnes", Model: "agnes-3.0-flash", Strategy: "auto", TS: now,
			InputTokens: i64(76), OutputTokens: i64(3), Cost: f64(0), Retries: 2, FallbackUsed: true},
	}
	srv := streamServer(t, events)
	defer srv.Close()

	c := New(srv.URL, 10*time.Second, "")
	resp, err := c.ChatStream(context.Background(), ChatRequest{
		Model:    "auto/best-free",
		Messages: []Message{{Role: "user", Content: "say pong"}},
	}, nil)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if resp.Model != "agnes-3.0-flash" {
		t.Fatalf("model = %q, want the model the chunks named", resp.Model)
	}
	if resp.Provider != "agnes" {
		t.Fatalf("provider = %q, want agnes from the routing log", resp.Provider)
	}
	if resp.Strategy != "auto" {
		t.Fatalf("strategy = %q, want auto", resp.Strategy)
	}
	if resp.Attempts != 3 {
		t.Fatalf("attempts = %d, want 3 (two retries plus the answer)", resp.Attempts)
	}
	if !resp.CostKnown || resp.CostUSD != 0 {
		t.Fatalf("cost = %v known=%v, want a measured 0", resp.CostUSD, resp.CostKnown)
	}
}

// A log with no event for this call leaves the route empty. An absent route is
// honest; a guessed one is not.
func TestStreamedReplyWithoutALogEntryNamesNobody(t *testing.T) {
	srv := streamServer(t, []RoutingEvent{
		{RequestID: "other", Provider: "nw", Model: "gemini-3.7-flash", Strategy: "auto", TS: time.Now().UnixMilli(),
			InputTokens: i64(120), OutputTokens: i64(9)},
	})
	defer srv.Close()

	c := New(srv.URL, 10*time.Second, "")
	resp, err := c.ChatStream(context.Background(), ChatRequest{
		Model:    "auto/best-free",
		Messages: []Message{{Role: "user", Content: "say pong"}},
	}, nil)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if resp.Provider != "" || resp.Strategy != "" {
		t.Fatalf("invented a route: provider=%q strategy=%q", resp.Provider, resp.Strategy)
	}
	if resp.Model != "agnes-3.0-flash" {
		t.Fatalf("model = %q, want the streamed model even with no log entry", resp.Model)
	}
}

func i64(v int64) *int64     { return &v }
func f64(v float64) *float64 { return &v }
