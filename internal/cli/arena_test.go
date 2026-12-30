package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omniharness/internal/arena"
	"omniharness/internal/config"
	"omniharness/internal/gateway"
)

// arenaTestGateway serves /v1/models and a streaming /chat/completions that
// answers each model differently: fake/good streams text, fake/bad fails.
func arenaTestGateway(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"fake/good"},{"id":"fake/bad"},{"id":"fake/other"}]}`)
	})
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req gateway.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if req.Model == "fake/bad" {
			http.Error(w, "provider down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunk := func(content string) {
			b, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": content}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		chunk("answer from " + req.Model)
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newArenaTestServer(t *testing.T, defaults []string) (*httptest.Server, *arena.Manager) {
	t.Helper()
	gwSrv := arenaTestGateway(t)
	cfg := config.Default()
	cfg.Persistence.Dir = t.TempDir()
	cfg.Arena.Models = defaults
	gw := gateway.New(gwSrv.URL, 5*time.Second, "")
	mgr, err := newArenaManager(gw, cfg)
	if err != nil {
		t.Fatalf("newArenaManager: %v", err)
	}
	srv := httptest.NewServer(arenaAPIHandler(mgr, defaults))
	t.Cleanup(srv.Close)
	return srv, mgr
}

func postArena(t *testing.T, url string, body any) (*http.Response, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

// TestArenaAPIEndToEnd drives the real HTTP handler the way the browser page
// does: list models, start a run, follow the SSE stream, vote, then read the
// saved history and stats.
func TestArenaAPIEndToEnd(t *testing.T) {
	srv, _ := newArenaTestServer(t, []string{"fake/good", "fake/bad"})

	resp, err := http.Get(srv.URL + "/v1/arena/models")
	if err != nil {
		t.Fatal(err)
	}
	var modelsBody struct {
		Models   []string `json:"models"`
		Defaults []string `json:"defaults"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&modelsBody); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(modelsBody.Models) != 3 || len(modelsBody.Defaults) != 2 {
		t.Fatalf("models = %+v", modelsBody)
	}

	runResp, runBody := postArena(t, srv.URL+"/v1/arena/runs", map[string]any{
		"prompt": "hello arena",
	})
	if runResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d, body = %v", runResp.StatusCode, runBody)
	}
	runObj := runBody["run"].(map[string]any)
	runID := runObj["id"].(string)

	// Read the event stream until run.done.
	evResp, err := http.Get(srv.URL + "/v1/arena/runs/" + runID + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer evResp.Body.Close()
	if ct := evResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	sawDelta, sawDone := false, false
	var doneEvent arena.Event
	scanner := bufio.NewScanner(evResp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	deadline := time.AfterFunc(5*time.Second, func() { evResp.Body.Close() })
	defer deadline.Stop()
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var e arena.Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e); err != nil {
			t.Fatalf("bad event json: %v", err)
		}
		if e.Type == "contender.delta" {
			sawDelta = true
		}
		if e.Type == "run.done" {
			sawDone = true
			doneEvent = e
			break
		}
	}
	if !sawDelta || !sawDone {
		t.Fatalf("stream sawDelta=%v sawDone=%v", sawDelta, sawDone)
	}
	if doneEvent.Run == nil || doneEvent.Run.Status != arena.StatusDone {
		t.Fatalf("run.done = %+v", doneEvent)
	}

	// One column succeeded, one errored, and the run still finished.
	statuses := map[string]string{}
	for _, r := range doneEvent.Run.Results {
		statuses[r.Model] = r.Status
	}
	if statuses["fake/good"] != arena.ResultDone || statuses["fake/bad"] != arena.ResultError {
		t.Fatalf("statuses = %v", statuses)
	}

	voteResp, voteBody := postArena(t, srv.URL+"/v1/arena/runs/"+runID+"/vote", map[string]any{"winner": "fake/good"})
	if voteResp.StatusCode != http.StatusOK {
		t.Fatalf("vote status = %d, body = %v", voteResp.StatusCode, voteBody)
	}
	// A second vote is refused.
	againResp, _ := postArena(t, srv.URL+"/v1/arena/runs/"+runID+"/vote", map[string]any{"winner": "fake/good"})
	if againResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("second vote status = %d, want 400", againResp.StatusCode)
	}

	// Stats reflect the vote.
	statsResp, err := http.Get(srv.URL + "/v1/arena/stats")
	if err != nil {
		t.Fatal(err)
	}
	var statsBody struct {
		Stats []arena.ModelStats `json:"stats"`
	}
	json.NewDecoder(statsResp.Body).Decode(&statsBody)
	statsResp.Body.Close()
	byModel := map[string]arena.ModelStats{}
	for _, s := range statsBody.Stats {
		byModel[s.Model] = s
	}
	if byModel["fake/good"].Wins != 1 {
		t.Fatalf("fake/good stats = %+v", byModel["fake/good"])
	}
	if byModel["fake/bad"].Errors != 1 || byModel["fake/bad"].Losses != 0 {
		t.Fatalf("fake/bad stats = %+v, want 1 error and no loss (it did not finish)", byModel["fake/bad"])
	}

	// History carries the run and its vote.
	histResp, err := http.Get(srv.URL + "/v1/arena/history")
	if err != nil {
		t.Fatal(err)
	}
	var histBody struct {
		Runs []arena.Run `json:"runs"`
	}
	json.NewDecoder(histResp.Body).Decode(&histBody)
	histResp.Body.Close()
	if len(histBody.Runs) != 1 || histBody.Runs[0].Vote == nil || histBody.Runs[0].Vote.Winner != "fake/good" {
		t.Fatalf("history = %+v", histBody.Runs)
	}
}

// TestArenaAPIErrors checks the bad-request and not-found paths.
func TestArenaAPIErrors(t *testing.T) {
	srv, _ := newArenaTestServer(t, []string{"fake/good"})

	if resp, _ := postArena(t, srv.URL+"/v1/arena/runs", map[string]any{"prompt": ""}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty prompt status = %d, want 400", resp.StatusCode)
	}
	if resp, _ := postArena(t, srv.URL+"/v1/arena/runs/nope/cancel", map[string]any{}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("cancel unknown status = %d, want 404", resp.StatusCode)
	}
	if resp, _ := postArena(t, srv.URL+"/v1/arena/runs/nope/vote", map[string]any{"winner": "fake/good"}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("vote unknown status = %d, want 404", resp.StatusCode)
	}
	if resp, err := http.Get(srv.URL + "/v1/arena/runs/nope/events"); err != nil {
		t.Errorf("events unknown: %v", err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("events unknown status = %d, want 404", resp.StatusCode)
		}
	}
	if resp, err := http.Get(srv.URL + "/v1/arena/runs"); err != nil {
		t.Errorf("history: %v", err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("history status = %d", resp.StatusCode)
		}
	}
}

// TestArenaHistoryPath pins the store location to the harness data directory.
func TestArenaHistoryPath(t *testing.T) {
	cfg := config.Default()
	cfg.Persistence.Dir = filepath.Join(t.TempDir(), "data")
	if got := arenaStorePath(cfg); got != filepath.Join(cfg.Persistence.Dir, "arena.json") {
		t.Fatalf("arenaStorePath = %q", got)
	}
}
