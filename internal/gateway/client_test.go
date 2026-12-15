package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeOmniRoute implements the minimal OmniRoute surface.
func fakeOmniRoute(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, New(srv.URL, 5*time.Second, "")
}

func TestChatSuccess(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		var req ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Model != "cursor/claude-x" {
			t.Errorf("model = %q", req.Model)
		}
		if len(req.Messages) != 2 || req.Messages[0].Role != "system" {
			t.Errorf("messages = %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": "hello",
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	})
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model: "cursor/claude-x",
		Messages: []Message{
			{Role: "system", Content: "be helpful"},
			{Role: "user", Content: "hi"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Choices[0].Message.Content != "hello" {
		t.Fatalf("content = %q", resp.Choices[0].Message.Content)
	}
	if resp.Usage.TotalTokens != 15 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
}

func TestChatErrorClassification(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("rate limited"))
	})
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "x"}}})
	if err == nil {
		t.Fatal("expected error")
	}
	gwErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("error type %T", err)
	}
	if gwErr.Kind != KindRateLimit {
		t.Fatalf("kind = %s", gwErr.Kind)
	}
}

func TestChatAuthError(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"bad key"}}`))
	})
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m"})
	if err == nil {
		t.Fatal("expected error")
	}
	if e, ok := err.(*Error); !ok || e.Kind != KindAuth {
		t.Fatalf("got %v", err)
	}
}

func TestChatNetworkError(t *testing.T) {
	c := New("http://127.0.0.1:1", time.Second, "") // nothing listens on port 1
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m"})
	if err == nil {
		t.Fatal("expected error")
	}
	if e, ok := err.(*Error); !ok || e.Kind != KindNetwork {
		t.Fatalf("got %v", err)
	}
}

func TestChatToolCallRoundTrip(t *testing.T) {
	var got ChatRequest
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      "read_file",
							"arguments": `{"path":"a.txt"}`,
						},
					}},
				},
				"finish_reason": "tool_calls",
			}},
			"usage": map[string]any{},
		})
	})
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model: "cursor/claude-x",
		Messages: []Message{
			{Role: "user", Content: "read a.txt"},
		},
		Tools: []ToolSpec{{Type: "function"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tc := resp.Choices[0].Message.ToolCalls[0]
	if tc.ID != "call_1" || tc.Function.Name != "read_file" || tc.Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("tool call %+v", tc)
	}
	if got.Model != "cursor/claude-x" {
		t.Fatalf("model = %q", got.Model)
	}
}

func TestPing(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping to answering server failed: %v", err)
	}
}

func TestPingUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", 500*time.Millisecond, "")
	if err := c.Ping(context.Background()); err == nil {
		t.Fatal("expected ping failure")
	}
}

func TestListProvidersAndModels(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			json.NewEncoder(w).Encode(map[string]any{
				"connections": []map[string]any{{"id": "p1", "provider": "cursor", "authType": "key", "isActive": true, "testStatus": "active"}},
			})
		case "/api/providers/p1/models":
			json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{{"id": "m1", "name": "claude-x"}},
			})
		default:
			w.WriteHeader(404)
		}
	})
	providers, err := c.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 1 || providers[0].ID != "p1" {
		t.Fatalf("providers %+v", providers)
	}
	models, err := c.ListModels(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "m1" {
		t.Fatalf("models %+v", models)
	}
}

func TestListCombosDecodesOpenAIEnvelope(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/combos" {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{{
				"name":     "free-stack",
				"strategy": "auto",
				"models":   []map[string]any{{"kind": "model", "model": "if/kimi-k2-thinking", "providerId": "if"}},
			}},
		})
	})
	combos, err := c.ListCombos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(combos) != 1 || combos[0].Name != "free-stack" || len(combos[0].Models) != 1 || combos[0].Models[0].Model != "if/kimi-k2-thinking" {
		t.Fatalf("combos %+v", combos)
	}
}

func TestListCombosDecodesBareArray(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/combos" {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{{"name": "coding", "strategy": "priority", "models": []map[string]any{}}})
	})
	combos, err := c.ListCombos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(combos) != 1 || combos[0].Name != "coding" {
		t.Fatalf("combos %+v", combos)
	}
}

func TestListCombosRejectsUnknownShape(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"unexpected": true})
	})
	if _, err := c.ListCombos(context.Background()); err == nil {
		t.Fatal("expected decode error for unknown response shape")
	}
}

func TestSplitModel(t *testing.T) {
	p, m := SplitModel("cursor/claude-x")
	if p != "cursor" || m != "claude-x" {
		t.Fatalf("%q %q", p, m)
	}
}

// OmniRoute reports who answered and what it charged in response headers. The
// client dropped all of them, so a run could not name its provider and the CLI
// substituted a price-table estimate for the real charge.
func TestChatKeepsOmniRouteTelemetry(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-OmniRoute-Decision", "strategy=auto; provider=in-ai; latency_ms=812")
		w.Header().Set("X-OmniRoute-Model", "gpt-6.1-sol-thinking")
		w.Header().Set("X-OmniRoute-Provider", "in-ai")
		w.Header().Set("X-OmniRoute-Response-Cost", "0.00042")
		w.Header().Set("X-OmniRoute-Fallback-Attempts", "1")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 1982, "completion_tokens": 0, "total_tokens": 1982},
		})
	})
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "auto/best-coding",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "in-ai" {
		t.Errorf("provider = %q, want the one the gateway named", resp.Provider)
	}
	if resp.Model != "gpt-6.1-sol-thinking" {
		t.Errorf("answered model = %q, want the one in X-OmniRoute-Model", resp.Model)
	}
	if resp.Strategy != "auto" {
		t.Errorf("strategy = %q", resp.Strategy)
	}
	if !resp.CostKnown {
		t.Error("the response cost header was not read")
	}
	if math.Abs(resp.CostUSD-0.00042) > 1e-9 {
		t.Errorf("cost = %v, want the gateway's 0.00042", resp.CostUSD)
	}
	if resp.Attempts != 1 {
		t.Errorf("attempts = %d", resp.Attempts)
	}
}

func TestParseDecisionHeader(t *testing.T) {
	strategy, provider, latency := parseDecisionHeader("strategy=auto; provider=in-ai; latency_ms=2745")
	if strategy != "auto" || provider != "in-ai" || latency != 2745 {
		t.Fatalf("parsed %q %q %d", strategy, provider, latency)
	}
	// Absent or malformed fields are absent, not zero-valued claims.
	strategy, provider, latency = parseDecisionHeader("")
	if strategy != "" || provider != "" || latency != 0 {
		t.Fatalf("empty header parsed as %q %q %d", strategy, provider, latency)
	}
	strategy, provider, _ = parseDecisionHeader("provider = openai ; latency_ms = oops")
	if strategy != "" || provider != "openai" {
		t.Fatalf("parsed %q %q", strategy, provider)
	}
}

// A streamed reply arrives in pieces. The client must hand each piece to the
// caller as it lands — a client that concatenates and returns one blob makes
// the live line jump from "asking" to the whole answer with nothing between.
func TestChatStreamHandsTextOutInPieces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if !req.Stream {
			t.Error("the request did not ask for a stream")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-OmniRoute-Decision", "strategy=auto; provider=nw; latency_ms=1200")
		w.Header().Set("X-OmniRoute-Model", "gemini-3.1-pro")
		w.Header().Set("X-OmniRoute-Response-Cost", "0.0000042")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		for _, piece := range []string{"hel", "lo ", "world"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", piece)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	var pieces []string
	resp, err := New(srv.URL, 10*time.Second, "").ChatStream(context.Background(), ChatRequest{
		Model:    "auto/cheap",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(piece string) { pieces = append(pieces, piece) })
	if err != nil {
		t.Fatal(err)
	}
	if len(pieces) != 3 {
		t.Fatalf("text arrived in %d pieces, want 3: %q", len(pieces), pieces)
	}
	if got := strings.Join(pieces, ""); got != "hello world" {
		t.Fatalf("streamed text = %q", got)
	}
	if got := resp.Choices[0].Message.Content; got != "hello world" {
		t.Fatalf("assembled reply = %q", got)
	}
	if resp.Usage.PromptTokens != 7 || resp.Usage.CompletionTokens != 3 {
		t.Fatalf("usage from the final chunk = %+v", resp.Usage)
	}
	// The route headers arrive on the streamed response too, and the run has to
	// keep reporting who answered and what it charged.
	if resp.Provider != "nw" || resp.Model != "gemini-3.1-pro" {
		t.Fatalf("route = %q / %q", resp.Provider, resp.Model)
	}
	if !resp.CostKnown || math.Abs(resp.CostUSD-0.0000042) > 1e-12 {
		t.Fatalf("cost = %v (known %v)", resp.CostUSD, resp.CostKnown)
	}
}

// One tool call is split across chunks: the id and name first, then pieces of
// its arguments. Joining them by index is the whole job.
func TestChatStreamAssemblesSplitToolCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"write_file\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.txt\\\",\\\"content\\\":\\\"hi\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	resp, err := New(srv.URL, 10*time.Second, "").ChatStream(context.Background(), ChatRequest{
		Model: "auto/cheap", Messages: []Message{{Role: "user", Content: "go"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := resp.Choices[0].Message.ToolCalls
	if len(calls) != 1 {
		t.Fatalf("tool calls = %d", len(calls))
	}
	if calls[0].ID != "call_1" || calls[0].Function.Name != "write_file" {
		t.Fatalf("call = %+v", calls[0])
	}
	if calls[0].Function.Arguments != `{"path":"a.txt","content":"hi"}` {
		t.Fatalf("arguments = %q", calls[0].Function.Arguments)
	}
}

// A gateway that will not stream still has to work: one retry without stream,
// and the caller sees the same reply shape.
func TestChatStreamFallsBackWhenRefused(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var req ChatRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			http.Error(w, `{"error":{"message":"streaming not supported here"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"plain"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	}))
	defer srv.Close()

	resp, err := New(srv.URL, 10*time.Second, "").ChatStream(context.Background(), ChatRequest{
		Model: "auto/old", Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(string) {})
	if err != nil {
		t.Fatalf("a refused stream must fall back, not fail: %v", err)
	}
	if resp.Choices[0].Message.Content != "plain" {
		t.Fatalf("content = %q", resp.Choices[0].Message.Content)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want one stream attempt and one fallback", requests)
	}
}

// A 200 that turns out to be ordinary JSON (a gateway that ignored stream) is a
// complete answer, not an error.
func TestChatStreamAcceptsJSONInsteadOfStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"whole"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	resp, err := New(srv.URL, 10*time.Second, "").ChatStream(context.Background(), ChatRequest{
		Model: "auto/x", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Choices[0].Message.Content != "whole" {
		t.Fatalf("content = %q", resp.Choices[0].Message.Content)
	}
}

// A routing alias is not a model. OmniRoute answers a request for
// "auto/best-coding" with the model it chose, and the client used to drop that
// field on the floor — so every front-end displayed the alias as though it
// were the model, and the cost estimator priced a name no pricing table knows.
func TestChatReportsTheModelThatActuallyAnswered(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"model": "anthropic/claude-sonnet-5",
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	})

	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "auto/best-coding",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Model != "anthropic/claude-sonnet-5" {
		t.Errorf("resolved model = %q, want %q; the alias would be shown to the user as the model",
			resp.Model, "anthropic/claude-sonnet-5")
	}
}

// --- prompt cache accounting -------------------------------------------------

// An agent loop re-sends the same frame every turn, so what the provider
// served from cache is the difference between paying for that frame once and
// paying for it once per step. It is read off the reply, never inferred.
func TestChatReadsCachedPromptTokens(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{
				"prompt_tokens": 4000, "completion_tokens": 20, "total_tokens": 4020,
				"prompt_tokens_details": map[string]any{"cached_tokens": 3600},
			},
		})
	})
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.PromptTokensDetails == nil {
		t.Fatal("cached token detail was dropped")
	}
	if got := resp.Usage.PromptTokensDetails.CachedTokens; got != 3600 {
		t.Fatalf("cached tokens = %d, want 3600", got)
	}
}

// A provider that says nothing about caching must leave the field absent, not
// report zero — the two mean different things, and a surface that renders an
// unreported value as a 0% hit rate is inventing a measurement.
func TestChatLeavesCacheDetailAbsentWhenProviderIsSilent(t *testing.T) {
	_, c := fakeOmniRoute(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 5, "total_tokens": 105},
		})
	})
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.PromptTokensDetails != nil {
		t.Fatalf("expected no cache detail, got %+v", resp.Usage.PromptTokensDetails)
	}
	if resp.Usage.PromptTokens != 100 {
		t.Fatalf("prompt tokens = %d", resp.Usage.PromptTokens)
	}
}
