// Package gateway is the ONLY integration point between OmniHarness and
// OmniRoute. It speaks the OpenAI-compatible chat completions dialect that
// OmniRoute's gateway exposes, addressing models as "provider/model". OmniHarness
// never touches provider credentials, accounts or upstream routing — it
// expresses model-selection intent and lets OmniRoute execute.
package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind classifies gateway failures for the repair engine.
type Kind string

const (
	KindNetwork    Kind = "network"
	KindAuth       Kind = "auth"
	KindRateLimit  Kind = "rate_limit"
	KindServer     Kind = "server"
	KindBadRequest Kind = "bad_request"
	KindTimeout    Kind = "timeout"
	KindUnknown    Kind = "unknown"
)

// Error is a typed gateway error.
type Error struct {
	Kind    Kind
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("omniroute %s: %s (http %d)", e.Kind, e.Message, e.Status)
}

// Classify converts an HTTP status into a Kind.
func Classify(status int) Kind {
	switch {
	case status == 401 || status == 403:
		return KindAuth
	case status == 429:
		return KindRateLimit
	case status >= 500:
		return KindServer
	case status >= 400:
		return KindBadRequest
	}
	return KindUnknown
}

// Message is one chat message in OpenAI wire format.
type Message struct {
	Role       string     `json:"role"` // system | user | assistant | tool
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	// Images, when set, turn Content into a multimodal content-parts array on
	// the wire (see multimodal.go). Only user messages may carry them: the
	// OpenAI dialect has no place for an image in a tool result, which is why
	// an image observation arrives as a following user message.
	Images []ImageRef `json:"images,omitempty"`
}

// ToolCall is a function invocation requested by the model.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // JSON-encoded arguments
	} `json:"function"`
}

// ToolSpec describes an available tool to the model.
type ToolSpec struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"` // JSON schema
	} `json:"function"`
}

// ChatRequest is an OpenAI-style chat completion request.
type ChatRequest struct {
	Model       string     `json:"model"`
	Messages    []Message  `json:"messages"`
	Tools       []ToolSpec `json:"tools,omitempty"`
	Temperature float64    `json:"temperature,omitempty"`
	MaxTokens   int        `json:"max_tokens,omitempty"`
	Stream      bool       `json:"stream"`
}

// ChatResponse is an OpenAI-style chat completion response, plus what the
// gateway says about the route it took.
//
// OmniRoute reports the route and the charge in response headers
// (docs/reference/API_REFERENCE.md in its repository). Dropping them left a
// run unable to name the provider that answered, and let the caller put a
// price-table estimate where the real charge belonged.
type ChatResponse struct {
	Choices []Choice  `json:"choices"`
	Usage   Usage     `json:"usage"`
	Error   *APIError `json:"error,omitempty"`

	// Provider is the route that answered, from X-OmniRoute-Provider, or the
	// provider part of X-OmniRoute-Decision when that header is the only one.
	Provider string
	// Model is the model that produced the reply: the gateway's JSON model
	// field, or X-OmniRoute-Model when the reply carried no model field. The
	// requested id may be a combo that ran elsewhere.
	Model string `json:"model,omitempty"`
	// Strategy is the routing strategy the gateway applied, from
	// X-OmniRoute-Decision (`strategy=auto`).
	Strategy string
	// CostUSD is the price the gateway charged for this completion, and
	// CostKnown says whether it reported one at all. A free reply reports
	// zero, which is not the same as nobody pricing it.
	CostUSD   float64
	CostKnown bool
	// Attempts is how many upstream attempts the gateway needed, from
	// X-OmniRoute-Fallback-Attempts.
	Attempts int
}

// Choice is one completion candidate.
type Choice struct {
	Index        int     `json:"index"`
	Message      Message `json:"message"`
	FinishReason string  `json:"finish_reason"`
}

// Usage is the token accounting the gateway reports for one call.
type Usage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	// PromptTokensDetails reports how much of PromptTokens the provider
	// served from its prompt cache. Absent means not reported, not zero.
	PromptTokensDetails *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
}

// APIError is an error envelope some gateways return with a 200 status.
type APIError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

// Client talks to an OmniRoute server.
type Client struct {
	endpoint string
	apiKey   string
	http     *http.Client
}

// Redact replaces every occurrence of secret in text with a placeholder. It is
// applied to every error message the client produces so a credential can never
// leak through server error bodies, proxy diagnostics or transport errors.
func Redact(secret, text string) string {
	if secret == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

// redact applies key redaction to arbitrary text.
func (c *Client) redact(text string) string { return Redact(c.apiKey, text) }

// errf builds a typed gateway error with the API key redacted from the message.
func (c *Client) errf(kind Kind, status int, format string, args ...any) error {
	return &Error{Kind: kind, Status: status, Message: c.redact(fmt.Sprintf(format, args...))}
}

// New creates a gateway client. Timeout bounds a single request.
func New(endpoint string, timeout time.Duration, apiKey string) *Client {
	return &Client{
		endpoint: strings.TrimSuffix(endpoint, "/"),
		apiKey:   apiKey,
		http:     &http.Client{Timeout: timeout},
	}
}

// SetAPIKey swaps the credential used on subsequent requests. Intended for
// interactive startup (the user pastes a key into the harness before any agent
// runs); call it before starting concurrent work. The key is held in memory
// only and is never persisted or logged.
func (c *Client) SetAPIKey(key string) { c.apiKey = key }

// Chat performs a chat completion request.
func (c *Client) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, c.errf(KindBadRequest, 0, "encode request: %v", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, c.errf(KindTimeout, 0, "request timed out")
		}
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "read response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "%s", msg)
	}
	var out ChatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, c.errf(KindBadRequest, 0, "decode response: %v", err)
	}
	if out.Error != nil {
		return nil, c.errf(KindServer, resp.StatusCode, "%s", out.Error.Message)
	}
	readRouteHeaders(resp.Header, &out)
	return &out, nil
}

// ChatStream performs a chat completion with streaming enabled and hands each
// piece of assistant text to onText as it arrives, so a caller can show the
// reply while the model is still producing it. It returns the assembled reply,
// with the same route and cost fields Chat fills in.
//
// A server that will not stream — an older gateway, a route that cannot — is
// not a failure: the request is retried once without stream, and the caller
// gets the same shape either way. Only a status that means the fallback cannot
// help is reported with the error the non-streaming path would give.
func (c *Client) ChatStream(ctx context.Context, req ChatRequest, onText func(string)) (*ChatResponse, error) {
	streamReq := req
	streamReq.Stream = true
	body, err := json.Marshal(streamReq)
	if err != nil {
		return nil, c.errf(KindBadRequest, 0, "encode request: %v", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	started := time.Now()
	resp, err := c.http.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, c.errf(KindTimeout, 0, "request timed out")
		}
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}

	if resp.StatusCode == http.StatusOK && isEventStream(resp.Header) {
		defer resp.Body.Close()
		out, err := c.readStream(resp, onText)
		if err != nil {
			return nil, err
		}
		// A streamed reply carries no route headers, so the route comes from
		// the gateway's own routing log. See fillRouteFromLog.
		c.fillRouteFromLog(ctx, out, started)
		return out, nil
	}

	// Not a stream. A 200 here is a server that ignored stream:true and sent
	// the whole completion as JSON, which is a correct answer; anything else
	// may still succeed without stream, so try that before giving up.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	resp.Body.Close()
	if readErr != nil {
		return nil, c.errf(KindNetwork, 0, "read response: %v", readErr)
	}
	if resp.StatusCode == http.StatusOK {
		var out ChatResponse
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, c.errf(KindBadRequest, 0, "decode response: %v", err)
		}
		readRouteHeaders(resp.Header, &out)
		return &out, nil
	}
	if !streamFallbackStatus(resp.StatusCode) {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "%s", msg)
	}
	return c.Chat(ctx, req)
}

// streamFallbackStatus reports whether a refused stream is worth retrying
// without one. A rate limit or a server error is not: the same request would
// fail the same way, and retrying it would only spend the budget twice.
func streamFallbackStatus(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusUnsupportedMediaType, http.StatusNotImplemented:
		return true
	}
	return false
}

// isEventStream reports whether the response is an SSE document.
func isEventStream(h http.Header) bool {
	return strings.Contains(strings.ToLower(h.Get("Content-Type")), "text/event-stream")
}

// readStream assembles an SSE completion. Text is passed to onText as it
// arrives; tool-call fragments are joined by index, because the wire format
// splits one call across chunks (id first, then pieces of its arguments).
func (c *Client) readStream(resp *http.Response, onText func(string)) (*ChatResponse, error) {
	var out ChatResponse
	readRouteHeaders(resp.Header, &out)

	var text strings.Builder
	calls := map[int]*ToolCall{}
	var order []int
	finish := ""

	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue // comments, event: lines, and keep-alive blanks
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}
		var chunk struct {
			// Model is the provider model that answered, not the combo that was
			// asked for: "auto/best-free" comes back as "agnes-3.0-flash".
			Model   string `json:"model"`
			Choices []struct {
				Index        int    `json:"index"`
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *Usage    `json:"usage"`
			Error *APIError `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue // a keep-alive or an unreadable chunk is not a crash
		}
		if chunk.Error != nil {
			return nil, c.errf(KindServer, resp.StatusCode, "%s", chunk.Error.Message)
		}
		if chunk.Usage != nil {
			out.Usage = *chunk.Usage
		}
		// Keep-alive frames name themselves "keepalive"; they are not the
		// model that answered.
		if chunk.Model != "" && chunk.Model != "keepalive" {
			out.Model = chunk.Model
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				if onText != nil {
					onText(ch.Delta.Content)
				}
			}
			for _, part := range ch.Delta.ToolCalls {
				call, ok := calls[part.Index]
				if !ok {
					call = &ToolCall{}
					calls[part.Index] = call
					order = append(order, part.Index)
				}
				if part.ID != "" {
					call.ID = part.ID
				}
				if part.Type != "" {
					call.Type = part.Type
				}
				if part.Function.Name != "" {
					call.Function.Name += part.Function.Name
				}
				call.Function.Arguments += part.Function.Arguments
			}
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
	}
	if err := scan.Err(); err != nil && text.Len() == 0 && len(calls) == 0 {
		return nil, c.errf(KindNetwork, 0, "read stream: %v", err)
	}

	msg := Message{Role: "assistant", Content: text.String()}
	sort.Ints(order)
	for _, i := range order {
		call := calls[i]
		if call.Type == "" {
			call.Type = "function"
		}
		msg.ToolCalls = append(msg.ToolCalls, *call)
	}
	if finish == "" {
		finish = "stop"
		if len(msg.ToolCalls) > 0 {
			finish = "tool_calls"
		}
	}
	out.Choices = []Choice{{Index: 0, Message: msg, FinishReason: finish}}
	return &out, nil
}

// fillRouteFromLog completes a streamed reply from the gateway's routing log.
//
// A streamed response sends no X-OmniRoute-* headers (a non-streamed one does),
// so the provider, strategy, cost and retry count are read from
// GET /v1/explain/routing, which records the call the stream just made.
//
// The match is the answering model plus the token counts of this call inside
// its time window. No match leaves every field empty: an absent route is
// honest, a guessed one is not. The lookup is a free read of the gateway's own
// log — it never spends a model call.
func (c *Client) fillRouteFromLog(ctx context.Context, out *ChatResponse, since time.Time) {
	if out == nil || out.Model == "" {
		return
	}
	if out.Provider != "" || out.Strategy != "" {
		return // headers answered; nothing to fill
	}
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	explain, err := c.ExplainRouting(lookupCtx, 50)
	if err != nil || explain == nil {
		return
	}
	windowStart := since.Add(-2 * time.Second).UnixMilli()
	for _, e := range explain.Events {
		if e.Model != out.Model {
			continue
		}
		if e.TS != 0 && e.TS < windowStart {
			continue
		}
		if e.InputTokens != nil && *e.InputTokens != out.Usage.PromptTokens {
			continue
		}
		if e.OutputTokens != nil && *e.OutputTokens != out.Usage.CompletionTokens {
			continue
		}
		out.Provider = e.Provider
		out.Strategy = e.Strategy
		if e.Cost != nil {
			out.CostUSD = *e.Cost
			out.CostKnown = true
		}
		if e.Retries > 0 {
			out.Attempts = e.Retries + 1
		}
		return
	}
}

// readRouteHeaders copies OmniRoute's route and cost headers onto the response.
// Every field is optional: a gateway that sends none of them leaves the caller
// with an unattributed reply rather than a zero that reads as measured.
func readRouteHeaders(h http.Header, out *ChatResponse) {
	out.Provider = strings.TrimSpace(h.Get("X-OmniRoute-Provider"))
	strategy, decisionProvider, _ := parseDecisionHeader(h.Get("X-OmniRoute-Decision"))
	if out.Provider == "" {
		out.Provider = decisionProvider
	}
	out.Strategy = strategy
	// The reply's JSON model field names what actually answered; use the
	// header only when the reply carried no model field of its own.
	if m := strings.TrimSpace(h.Get("X-OmniRoute-Model")); m != "" && out.Model == "" {
		out.Model = m
	}
	if v, ok := headerNumber(h, "X-OmniRoute-Response-Cost"); ok {
		out.CostUSD = v
		out.CostKnown = true
	}
	if v, ok := headerNumber(h, "X-OmniRoute-Fallback-Attempts"); ok {
		out.Attempts = int(v)
	}
}

// parseDecisionHeader reads the composite header the gateway sends:
// `strategy=auto; provider=in-ai; latency_ms=2745`. Unknown keys are ignored;
// a malformed number is absent rather than zero.
func parseDecisionHeader(value string) (strategy, provider string, latencyMs int64) {
	for _, part := range strings.Split(value, ";") {
		eq := strings.IndexByte(part, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(part[:eq]))
		raw := strings.TrimSpace(part[eq+1:])
		if raw == "" {
			continue
		}
		switch key {
		case "strategy":
			strategy = raw
		case "provider":
			provider = raw
		case "latency_ms":
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				latencyMs = n
			}
		}
	}
	return strategy, provider, latencyMs
}

// headerNumber reads one non-negative numeric header, and says whether it was
// there. An unparsable or negative value is absent: a cost of -1 is not a
// measurement.
func headerNumber(h http.Header, name string) (float64, bool) {
	raw := strings.TrimSpace(h.Get(name))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

// Ping verifies the OmniRoute server is reachable. It probes a few well-known
// health-ish paths; any HTTP response (even 404/401) proves the server is up.
func (c *Client) Ping(ctx context.Context) error {
	paths := []string{"/healthz", "/api/health", "/api/providers", "/v1/models"}
	var last error
	for _, p := range paths {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+p, nil)
		if err != nil {
			return err
		}
		resp, err := c.http.Do(req)
		if err == nil {
			resp.Body.Close()
			return nil // server answered
		}
		last = err
	}
	return c.errf(KindNetwork, 0, "server unreachable: %v", last)
}

// AuthState classifies the OmniRoute connectivity and authentication state.
// These mirror the states `omniharness doctor` reports.
type AuthState string

const (
	// AuthOK: reachable and the configured API key was accepted.
	AuthOK AuthState = "ok"
	// AuthNotRequired: reachable, but the server accepts anonymous requests
	// (OmniRoute's REQUIRE_API_KEY is off); no key is configured.
	AuthNotRequired AuthState = "auth_not_required"
	// AuthNotConfigured: reachable, the server requires an API key, and none
	// is configured.
	AuthNotConfigured AuthState = "auth_not_configured"
	// AuthRejected: reachable, a key is configured, and the server rejected it.
	AuthRejected AuthState = "auth_rejected"
	// AuthUnreachable: no HTTP response; the server is down or the endpoint is
	// wrong.
	AuthUnreachable AuthState = "unreachable"
	// AuthMisconfigured: reachable but the probe path misbehaved (e.g. an
	// unrelated server or a gateway that returns an unexpected status).
	AuthMisconfigured AuthState = "misconfigured"
)

// Diagnosis is the result of a connectivity/auth probe.
type Diagnosis struct {
	State    AuthState `json:"state"`
	Endpoint string    `json:"endpoint"`
	Status   int       `json:"status,omitempty"`
	Detail   string    `json:"detail,omitempty"`
}

// Diagnose probes the OmniRoute server and classifies reachability and
// authentication. The probe is GET /v1/models with the configured key sent as
// `Authorization: Bearer <key>` — the header OmniRoute's OpenAI-compatible
// gateway documents and validates (src/sse/services/auth.ts). Never returns an
// error; the classification lives in Diagnosis.State.
func (c *Client) Diagnose(ctx context.Context) Diagnosis {
	d := Diagnosis{Endpoint: c.endpoint}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/v1/models", nil)
	if err != nil {
		d.State = AuthMisconfigured
		d.Detail = c.redact(err.Error())
		return d
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		d.State = AuthUnreachable
		d.Detail = c.redact(err.Error())
		return d
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	d.Status = resp.StatusCode
	switch {
	case resp.StatusCode == http.StatusOK:
		if c.apiKey == "" {
			d.State = AuthNotRequired
			d.Detail = "server accepts anonymous requests; no API key configured"
		} else {
			d.State = AuthOK
			d.Detail = "reachable and authenticated"
		}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		if c.apiKey == "" {
			d.State = AuthNotConfigured
			d.Detail = "server requires an API key; set OMNIROUTE_API_KEY"
		} else {
			d.State = AuthRejected
			d.Detail = "API key rejected by server"
		}
	case resp.StatusCode == 426: // Upgrade Required
		// OmniRoute listens with a WebSocket-only front door (returns 426
		// "Use WebSocket" to plain HTTP) alongside the HTTP API port. This is
		// almost always a wrong port, not a broken server.
		d.State = AuthMisconfigured
		d.Detail = "endpoint answered 426 Upgrade Required (WebSocket-only listener); point OMNIROUTE_URL at the HTTP API port (default http://127.0.0.1:20128)"
	default:
		d.State = AuthMisconfigured
		d.Detail = fmt.Sprintf("reachable; /v1/models returned HTTP %d", resp.StatusCode)
	}
	return d
}

// Provider describes one OmniRoute provider.
type Provider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Channel string `json:"channel,omitempty"`
	Status  string `json:"status,omitempty"`
}

// ModelInfo describes a model in OmniRoute's catalog.
type ModelInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"`
}

// ListProviders fetches the provider catalog.
func (c *Client) ListProviders(ctx context.Context) ([]Provider, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/providers", nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "list providers")
	}
	// OmniRoute returns {"connections":[{id, provider, authType, isActive,
	// testStatus, providerSpecificData…}]}. We decode only the fields we
	// display; anything else (including provider credentials embedded in
	// providerSpecificData) is dropped.
	var out struct {
		Connections []struct {
			ID         string `json:"id"`
			Name       string `json:"provider"`
			AuthType   string `json:"authType"`
			IsActive   bool   `json:"isActive"`
			TestStatus string `json:"testStatus"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(raw, &out); err == nil && len(out.Connections) > 0 {
		providers := make([]Provider, 0, len(out.Connections))
		for _, c := range out.Connections {
			status := "inactive"
			if c.IsActive {
				status = "active"
			}
			if c.TestStatus != "" {
				status = c.TestStatus
			}
			providers = append(providers, Provider{
				ID:      c.ID,
				Name:    c.Name,
				Channel: c.AuthType,
				Status:  status,
			})
		}
		return providers, nil
	}
	// Some deployments return a bare array.
	var arr []Provider
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	return nil, c.errf(KindBadRequest, 0, "decode providers: %v", err)
}

// ListModels fetches the model catalog for a provider.
func (c *Client) ListModels(ctx context.Context, providerID string) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/providers/"+providerID+"/models", nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "list models")
	}
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.Unmarshal(raw, &out); err == nil && len(out.Models) > 0 {
		return out.Models, nil
	}
	// Some deployments return a bare array.
	var arr []ModelInfo
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	return nil, c.errf(KindBadRequest, 0, "decode models: %v", err)
}

// ListCatalog fetches the global model catalog (ids only). It mirrors the
// OpenAI-style /v1/models listing OmniRoute exposes; only the id fields are
// decoded — the payload can carry large per-model metadata we don't need.
// Returns ids in catalog order. When the catalog is unreachable or unreadable
// the error is classified (network vs auth vs availability).
func (c *Client) ListCatalog(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/v1/models", nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "list catalog")
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, c.errf(KindBadRequest, 0, "decode catalog: %v", err)
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

// SplitModel splits a "provider/model" reference into its parts.
func SplitModel(ref string) (provider, model string) {
	i := strings.Index(ref, "/")
	if i < 0 {
		return "", ref
	}
	return ref[:i], ref[i+1:]
}

// Combo describes a user's configured combo from the OmniRoute account.
type Combo struct {
	Name         string       `json:"name"`
	Strategy     string       `json:"strategy"`
	Models       []ComboModel `json:"models"`
	Capabilities ComboCaps    `json:"capabilities,omitempty"`
	IsDefault    bool         `json:"isDefault,omitempty"`
}

// ComboModel is one model step in a combo chain.
type ComboModel struct {
	Kind       string `json:"kind"`  // "model" | "combo"
	Model      string `json:"model"` // provider/model reference or combo name
	ProviderID string `json:"providerId,omitempty"`
}

// ComboCaps describes combo capabilities.
type ComboCaps struct {
	Multimodal bool `json:"multimodal,omitempty"`
	Reasoning  bool `json:"reasoning,omitempty"`
	Caching    bool `json:"caching,omitempty"`
}

// ListCombos fetches the user's configured combos from the OmniRoute account.
// It returns an error instead of silently treating auth or transport failures
// as an empty account; an empty successful response means the user has no
// configured combos.
func (c *Client) ListCombos(ctx context.Context) ([]Combo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/v1/combos", nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "read combos: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "list combos")
	}
	// The endpoint returns [{name, strategy, models, ...}].
	var combos []Combo
	if err := json.Unmarshal(raw, &combos); err == nil {
		return combos, nil
	}
	// OpenAI-style envelopes: {"data":[...]} (OmniRoute's actual shape) and
	// {"combos":[...]}.
	var wrapped struct {
		Data   []Combo `json:"data"`
		Combos []Combo `json:"combos"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && (wrapped.Data != nil || wrapped.Combos != nil) {
		if wrapped.Data != nil {
			return wrapped.Data, nil
		}
		return wrapped.Combos, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) > 200 {
		trimmed = trimmed[:200]
	}
	return nil, c.errf(KindBadRequest, 0, "decode combos: %s", trimmed)
}

// RoutingEvent is one recent routing decision from OmniRoute's in-memory ring
// buffer. It carries decision metadata only — never a prompt, a body, or a
// credential — which is what OmniRoute's own handler documents as the safety
// boundary for this endpoint.
type RoutingEvent struct {
	RequestID string `json:"requestId"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Strategy  string `json:"strategy"` // combo name, or "direct" when not routed through one
	LatencyMS int64  `json:"latencyMs"`
	// Both are fractional on the live gateway (ttftMs 715.875900000101,
	// itlMs 1.4478600000031292). They were *int64, so every real response
	// failed to decode and the whole routing log was unusable.
	TTFTMS       *float64 `json:"ttftMs"` // null for non-streaming, or when nothing was forwarded
	ITLMS        *float64 `json:"itlMs"`  // null unless streaming
	InputTokens  *int64   `json:"inputTokens"`
	OutputTokens *int64   `json:"outputTokens"`
	Cost         *float64 `json:"cost"`
	Retries      int      `json:"retries"`
	FallbackUsed bool     `json:"fallbackUsed"`
	Outcome      string   `json:"outcome"`
	Status       *int     `json:"status"` // null when the request never reached a provider
	FinishReason *string  `json:"finishReason"`
	TS           int64    `json:"ts"`
}

// RoutingQualityClass mirrors OmniRoute's own classifyQuality: "cold" means
// never observed, "warming" means too few samples to trust yet, "degraded"
// means the operational score has fallen at or below neutral, "healthy" is
// everything else. Absent or unrecognised values are left as the zero value
// rather than guessed at.
type RoutingQualityClass string

const (
	QualityHealthy  RoutingQualityClass = "healthy"
	QualityDegraded RoutingQualityClass = "degraded"
	QualityWarming  RoutingQualityClass = "warming"
	QualityCold     RoutingQualityClass = "cold"
)

// RoutingQuality is OmniRoute's live confidence-adjusted quality snapshot for
// one (provider, model) pair, built from real traffic rather than a static
// table — this is what a "which model is actually behaving right now" check
// should read, in preference to any table this codebase maintains itself.
type RoutingQuality struct {
	Provider           string              `json:"provider"`
	Model              string              `json:"model"`
	Operational        float64             `json:"operational"` // [0,1], confidence-adjusted, 0.5 neutral cold
	Semantic           *float64            `json:"semantic"`    // [0,1] from an evaluator, or absent
	Confidence         float64             `json:"confidence"`  // [0,1], sample-count based
	SemanticConfidence *float64            `json:"semanticConfidence"`
	Samples            int64               `json:"samples"`
	Anomalies          int64               `json:"anomalies"`
	RateLimited        int64               `json:"rateLimited"`
	LatencyEwmaMS      float64             `json:"latencyEwmaMs"`
	RecencyMS          *int64              `json:"recencyMs"` // ms since last observed event, absent if never
	Classification     RoutingQualityClass `json:"classification"`
}

// RoutingExplain is the response from GET /v1/explain/routing: a bounded
// window of recent routing decisions across the whole gateway, plus the live
// per-model quality snapshot. This is retrospective, gateway-wide data — not
// a prediction for one upcoming request — so it belongs in a diagnostic
// surface like doctor, not injected into an agent's per-turn context.
type RoutingExplain struct {
	Events  []RoutingEvent   `json:"events"`
	Quality []RoutingQuality `json:"quality"`
}

// ExplainRouting fetches OmniRoute's own routing-decision ring buffer and
// live quality snapshot. limit bounds how many recent events come back (the
// server itself clamps to [1,500]; 0 lets the server apply its own default).
//
// A 404 is treated as "not supported by this OmniRoute instance" rather than
// an error: the endpoint is recent, and a harness talking to an older gateway
// should degrade to not showing this, not fail doctor outright.
func (c *Client) ExplainRouting(ctx context.Context, limit int) (*RoutingExplain, error) {
	url := c.endpoint + "/v1/explain/routing"
	if limit > 0 {
		url += fmt.Sprintf("?limit=%d", limit)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "read routing explain: %v", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "explain routing")
	}
	var body struct {
		Events  []RoutingEvent   `json:"events"`
		Quality []RoutingQuality `json:"quality"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		trimmed := strings.TrimSpace(string(raw))
		if len(trimmed) > 200 {
			trimmed = trimmed[:200]
		}
		return nil, c.errf(KindBadRequest, 0, "decode routing explain: %s", trimmed)
	}
	return &RoutingExplain{Events: body.Events, Quality: body.Quality}, nil
}
