package arena_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omniharness/internal/arena"
	"omniharness/internal/gateway"
)

func testJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// sseChunk writes one content delta frame.
func sseContent(w http.ResponseWriter, text string) {
	fmt.Fprintf(w, "data: %s\n\n", testJSON(map[string]any{
		"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": text}}},
	}))
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// sseFinish writes the closing usage frame and [DONE].
func sseFinish(w http.ResponseWriter, model, finish string, completionTokens int) {
	fmt.Fprintf(w, "data: %s\n\n", testJSON(map[string]any{
		"model": "resolved-" + model,
		"choices": []map[string]any{{
			"index": 0, "delta": map[string]any{}, "finish_reason": finish,
		}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": completionTokens, "total_tokens": 10 + completionTokens},
	}))
	fmt.Fprint(w, "data: [DONE]\n\n")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func startGateway(t *testing.T, handler func(model string, w http.ResponseWriter, r *http.Request)) *gateway.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req gateway.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		handler(req.Model, w, r)
	}))
	t.Cleanup(srv.Close)
	return gateway.New(srv.URL, 10*time.Second, "")
}

func waitRun(t *testing.T, mgr *arena.Manager, runID string) arena.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		run, ok := mgr.Run(runID)
		if ok && run.Status != arena.StatusRunning {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run %s did not finish in time", runID)
	return arena.Run{}
}

// TestFanOutIsParallel proves every model request is in flight at the same
// time: each handler waits until all N have arrived, so a sequential loop
// would hit the barrier timeout and fail.
func TestFanOutIsParallel(t *testing.T) {
	const n = 3
	var arrived int32
	allHere := make(chan struct{})
	var openOnce sync.Once
	models := []string{"fake/a", "fake/b", "fake/c"}

	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&arrived, 1) == n {
			openOnce.Do(func() { close(allHere) })
		}
		select {
		case <-allHere:
		case <-time.After(3 * time.Second):
			http.Error(w, "requests were not parallel", http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseContent(w, "answer from "+model)
		sseFinish(w, model, "stop", 4)
	})

	mgr := arena.NewManager(client, arena.Options{})
	run, err := mgr.Start("which is fastest?", models)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	final := waitRun(t, mgr, run.ID)
	if final.Status != arena.StatusDone {
		t.Fatalf("run status = %s, want done", final.Status)
	}
	if got := atomic.LoadInt32(&arrived); got != n {
		t.Fatalf("gateway saw %d requests, want %d", got, n)
	}
	for _, res := range final.Results {
		if res.Status != arena.ResultDone {
			t.Errorf("%s status = %s (%s), want done", res.Model, res.Status, res.Error)
		}
		if res.Answer != "answer from "+res.Model {
			t.Errorf("%s answer = %q", res.Model, res.Answer)
		}
	}
}

// TestStreamingEventsAndTimings checks that deltas arrive in order, the run
// stream ends with run.done, and the measured figures are populated (and the
// unmeasured first-token case is left absent).
func TestStreamingEventsAndTimings(t *testing.T) {
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		sseContent(w, "hello ")
		sseContent(w, "world")
		sseFinish(w, model, "stop", 20)
	})
	mgr := arena.NewManager(client, arena.Options{})
	run, err := mgr.Start("say hello", []string{"fake/stream"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	var events []arena.Event
	if err := mgr.Stream(t.Context(), run.ID, 0, func(e arena.Event) error {
		events = append(events, e)
		return nil
	}); err != nil {
		t.Fatalf("stream: %v", err)
	}

	var deltas []string
	sawDone := false
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d, want contiguous", i, e.Seq)
		}
		switch e.Type {
		case "contender.delta":
			deltas = append(deltas, e.Delta)
		case "run.done":
			sawDone = true
		}
	}
	if !sawDone {
		t.Fatal("stream did not end with run.done")
	}
	if strings.Join(deltas, "") != "hello world" {
		t.Fatalf("deltas = %q, want hello world", strings.Join(deltas, ""))
	}
	// At least the very first delta must carry the measured first-token time.
	if len(events) == 0 || events[0].Type != "contender.started" {
		t.Fatalf("expected contender.started first, got %+v", events[0])
	}
	foundFirst := false
	for _, e := range events {
		if e.Type == "contender.delta" && e.FirstTokenMs != nil && *e.FirstTokenMs >= 0 {
			foundFirst = true
		}
	}
	if !foundFirst {
		t.Fatal("no delta carried a measured firstTokenMs")
	}

	final := waitRun(t, mgr, run.ID)
	res := final.Results[0]
	if res.Status != arena.ResultDone {
		t.Fatalf("status = %s (%s)", res.Status, res.Error)
	}
	if res.Answer != "hello world" {
		t.Fatalf("answer = %q", res.Answer)
	}
	if res.FirstTokenMs == nil || res.TotalMs == nil {
		t.Fatalf("timings missing: first=%v total=%v", res.FirstTokenMs, res.TotalMs)
	}
	if res.CompletionTokens == nil || *res.CompletionTokens != 20 {
		t.Fatalf("completion tokens = %v, want 20", res.CompletionTokens)
	}
	if res.TokensPerSec == nil || *res.TokensPerSec <= 0 {
		t.Fatalf("tokens/sec = %v, want measured positive speed", res.TokensPerSec)
	}
	if res.ResolvedModel != "resolved-fake/stream" {
		t.Fatalf("resolved model = %q", res.ResolvedModel)
	}

	// Replaying from a cursor must not resend earlier events.
	var replayed []arena.Event
	if err := mgr.Stream(t.Context(), run.ID, len(events)-1, func(e arena.Event) error {
		replayed = append(replayed, e)
		return nil
	}); err != nil {
		t.Fatalf("replay stream: %v", err)
	}
	if len(replayed) != 1 || replayed[0].Type != "run.done" {
		t.Fatalf("replay from last-1 = %+v, want only run.done", replayed)
	}
}

// TestFirstTokenAbsentWithoutStreaming: a gateway that answers with plain JSON
// never streams, so no first-token time was observed. The result must leave it
// absent rather than report the total time as the first token.
func TestFirstTokenAbsentWithoutStreaming(t *testing.T) {
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "plain reply"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 2, "total_tokens": 7},
		})
	})
	mgr := arena.NewManager(client, arena.Options{})
	run, err := mgr.Start("hi", []string{"fake/plain"})
	if err != nil {
		t.Fatal(err)
	}
	final := waitRun(t, mgr, run.ID)
	res := final.Results[0]
	if res.Status != arena.ResultDone {
		t.Fatalf("status = %s (%s)", res.Status, res.Error)
	}
	if res.FirstTokenMs != nil {
		t.Fatalf("first token was not observed but got %d ms", *res.FirstTokenMs)
	}
	if res.TotalMs == nil {
		t.Fatal("total time was not recorded")
	}
}

// TestErrorIsolation: one model fails with an upstream error, one times out,
// one refuses and one succeeds. The run finishes with every column accounted
// for and the healthy model unaffected.
func TestErrorIsolation(t *testing.T) {
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		switch model {
		case "fake/good":
			w.Header().Set("Content-Type", "text/event-stream")
			sseContent(w, "good answer")
			sseFinish(w, model, "stop", 5)
		case "fake/boom":
			http.Error(w, "upstream exploded", http.StatusBadGateway)
		case "fake/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
				sseContent(w, "too late")
				sseFinish(w, model, "stop", 2)
			}
		case "fake/refuse":
			w.Header().Set("Content-Type", "text/event-stream")
			sseFinish(w, model, "content_filter", 0)
		}
	})
	mgr := arena.NewManager(client, arena.Options{Timeout: 120 * time.Millisecond})
	run, err := mgr.Start("race", []string{"fake/good", "fake/boom", "fake/slow", "fake/refuse"})
	if err != nil {
		t.Fatal(err)
	}
	final := waitRun(t, mgr, run.ID)
	if final.Status != arena.StatusDone {
		t.Fatalf("run status = %s, want done", final.Status)
	}
	byModel := map[string]arena.ModelResult{}
	for _, r := range final.Results {
		byModel[r.Model] = r
	}
	if r := byModel["fake/good"]; r.Status != arena.ResultDone || r.Answer != "good answer" {
		t.Errorf("fake/good = %+v", r)
	}
	if r := byModel["fake/boom"]; r.Status != arena.ResultError || !strings.Contains(r.Error, "upstream exploded") {
		t.Errorf("fake/boom = %+v, want error with upstream message", r)
	}
	if r := byModel["fake/slow"]; r.Status != arena.ResultTimeout || !strings.Contains(r.Error, "timed out") {
		t.Errorf("fake/slow = %+v, want timeout", r)
	}
	if r := byModel["fake/refuse"]; r.Status != arena.ResultError || !strings.Contains(r.Error, "refused") {
		t.Errorf("fake/refuse = %+v, want refusal error", r)
	}

	// Voting for a model that failed must be rejected, and the good model wins.
	if _, err := mgr.Vote(run.ID, "fake/boom"); err == nil {
		t.Fatal("voting for a failed model must fail")
	}
	voted, err := mgr.Vote(run.ID, "fake/good")
	if err != nil {
		t.Fatalf("vote: %v", err)
	}
	if voted.Vote == nil || voted.Vote.Winner != "fake/good" {
		t.Fatalf("vote = %+v", voted.Vote)
	}
}

// TestCancelStopsRunCleanly: cancelling interrupts the in-flight model calls,
// marks the run cancelled, and sends run.done so watchers stop.
func TestCancelStopsRunCleanly(t *testing.T) {
	arrived := make(chan struct{}, 1)
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	mgr := arena.NewManager(client, arena.Options{Timeout: 5 * time.Second})
	run, err := mgr.Start("hang", []string{"fake/hang"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-arrived:
	case <-time.After(2 * time.Second):
		t.Fatal("model request never arrived")
	}
	if !mgr.Cancel(run.ID) {
		t.Fatal("cancel of a running run returned false")
	}
	final := waitRun(t, mgr, run.ID)
	if final.Status != arena.StatusCancelled {
		t.Fatalf("run status = %s, want cancelled", final.Status)
	}
	if len(final.Results) != 1 || final.Results[0].Status != arena.ResultCancelled {
		t.Fatalf("results = %+v, want cancelled contender", final.Results)
	}
	if mgr.Cancel(run.ID) {
		t.Fatal("cancel of a finished run returned true")
	}
}

// TestVoteStatsAndPersistence saves votes and stats to a real file, reopens
// the store in a fresh manager and checks the record survived.
func TestVoteStatsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "arena.json")
	store, err := arena.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseContent(w, model+" says hi")
		sseFinish(w, model, "stop", 10)
	})
	mgr := arena.NewManager(client, arena.Options{Store: store})

	// Run 1: model A wins.
	r1, err := mgr.Start("first", []string{"fake/a", "fake/b"})
	if err != nil {
		t.Fatal(err)
	}
	final1 := waitRun(t, mgr, r1.ID)
	if _, err := mgr.Vote(final1.ID, "fake/a"); err != nil {
		t.Fatalf("vote run1: %v", err)
	}
	if _, err := mgr.Vote(final1.ID, "fake/a"); err == nil {
		t.Fatal("a second vote on the same run must fail")
	}

	// Run 2: draw.
	r2, err := mgr.Start("second", []string{"fake/a", "fake/b"})
	if err != nil {
		t.Fatal(err)
	}
	final2 := waitRun(t, mgr, r2.ID)
	// Voting while active is rejected; finish is already done here, so check
	// the active guard on a fresh running run instead.
	if _, err := mgr.Vote(final2.ID, "draw"); err != nil {
		t.Fatalf("vote draw: %v", err)
	}

	// Reopen from disk in a new manager.
	reopened, err := arena.OpenStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	mgr2 := arena.NewManager(client, arena.Options{Store: reopened})
	history := mgr2.History()
	if len(history) != 2 {
		t.Fatalf("history has %d runs, want 2", len(history))
	}
	if history[0].ID != final2.ID || history[0].Prompt != "second" {
		t.Fatalf("history newest = %+v, want the second run", history[0])
	}
	if history[0].Vote == nil || history[0].Vote.Winner != "draw" {
		t.Fatalf("draw vote was not persisted: %+v", history[0].Vote)
	}
	if history[1].Vote == nil || history[1].Vote.Winner != "fake/a" {
		t.Fatalf("winner vote was not persisted: %+v", history[1].Vote)
	}

	stats := mgr2.Stats()
	byModel := map[string]arena.ModelStats{}
	for _, s := range stats {
		byModel[s.Model] = s
	}
	a := byModel["fake/a"]
	if a.Wins != 1 || a.Draws != 1 || a.Losses != 0 {
		t.Errorf("fake/a record = %d-%d-%d, want 1-0-1", a.Wins, a.Losses, a.Draws)
	}
	b := byModel["fake/b"]
	if b.Wins != 0 || b.Losses != 1 || b.Draws != 1 {
		t.Errorf("fake/b record = %d-%d-%d, want 0-1-1", b.Wins, b.Losses, b.Draws)
	}
	if a.AvgTokensPerSec == nil || *a.AvgTokensPerSec <= 0 {
		t.Errorf("fake/a avg speed missing: %v", a.AvgTokensPerSec)
	}
	if a.AvgTotalMs == nil || a.AvgFirstTokenMs == nil {
		t.Errorf("fake/a avg timings missing: first=%v total=%v", a.AvgFirstTokenMs, a.AvgTotalMs)
	}
}

// TestVoteRejectedWhileRunning: the active guard must reject a vote before the
// run finishes.
func TestVoteRejectedWhileRunning(t *testing.T) {
	release := make(chan struct{})
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-release
		sseContent(w, "late")
		sseFinish(w, model, "stop", 2)
	})
	mgr := arena.NewManager(client, arena.Options{Timeout: 5 * time.Second})
	run, err := mgr.Start("in flight", []string{"fake/a", "fake/b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Vote(run.ID, "fake/a"); err != arena.ErrRunActive {
		t.Fatalf("vote while running = %v, want ErrRunActive", err)
	}
	if !mgr.Cancel(run.ID) {
		t.Fatal("cancel failed")
	}
	close(release)
	waitRun(t, mgr, run.ID)
}

// TestStartValidation: empty prompt and empty model list are refused, repeated
// models are de-duplicated, and unknown run ids are not found.
func TestStartValidation(t *testing.T) {
	client := startGateway(t, func(model string, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseContent(w, "ok")
		sseFinish(w, model, "stop", 1)
	})
	mgr := arena.NewManager(client, arena.Options{})
	if _, err := mgr.Start("   ", []string{"fake/a"}); err == nil {
		t.Fatal("empty prompt must be rejected")
	}
	if _, err := mgr.Start("hi", nil); err == nil {
		t.Fatal("empty model list must be rejected")
	}
	run, err := mgr.Start("hi", []string{"fake/a", "fake/a", "fake/b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 2 {
		t.Fatalf("results = %d, want 2 after de-duplicating models", len(run.Results))
	}
	if _, ok := mgr.Run("missing-id"); ok {
		t.Fatal("unknown run id must not be found")
	}
	if _, err := mgr.Vote("missing-id", "fake/a"); err != arena.ErrRunNotFound {
		t.Fatalf("vote unknown run = %v, want ErrRunNotFound", err)
	}
}
