package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"omniharness/internal/arena"
	"omniharness/internal/config"
	"omniharness/internal/envguard"
	"omniharness/internal/gateway"
)

func newArenaCmd() *cobra.Command {
	var (
		port   int
		noOpen bool
	)
	cmd := &cobra.Command{
		Use:   "arena",
		Short: "Race several models on one prompt and vote the winner",
		Example: `  omniharness arena
  omniharness arena --port 20141 --no-open`,
		Long: `Races several models against each other on one prompt through OmniRoute.

Starts the local server and opens the Model Arena in your browser. One prompt
goes to every chosen model at the same time; the answers stream side by side
with first-token time, total time and speed for each. Vote the best answer or
call it a draw, and the votes and per-model records are saved in the harness
data directory (arena.json).

The gateway address, API key and default model list come from the same
configuration the rest of omniharness uses (OMNIROUTE_URL, OMNIROUTE_API_KEY,
[arena] in ~/.omniharness.toml). Models can also be picked from the live
gateway catalog in the page.

The server stays up until you press ctrl-c. --no-open prints the address
without launching a browser.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := context.WithCancel(cmd.Context())
			defer stop()
			installInterrupt(stop)

			base := fmt.Sprintf("http://127.0.0.1:%d/", port)
			serveErr := make(chan error, 1)
			go func() { serveErr <- runServer(ctx, port) }()

			if err := waitForServer(ctx, base, 20*time.Second); err != nil {
				stop()
				return err
			}
			url := base + "arena"
			fmt.Printf("omniharness arena · %s\npress ctrl-c to stop\n", url)
			if !noOpen {
				openBrowser(url)
			}

			select {
			case err := <-serveErr:
				return err
			case <-ctx.Done():
				return nil
			}
		},
	}
	cmd.Flags().IntVar(&port, "port", 20140, "loopback port for the arena server")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "do not launch a browser, only print the URL")
	return cmd
}

// openBrowser opens url in the first browser found on this machine. It is best
// effort: when no browser is found the page's URL was already printed, and the
// server keeps serving.
func openBrowser(url string) {
	browser, err := findBrowser()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no browser found; open %s in a browser\n", url)
		return
	}
	// The browser is a child process like any other: it must not inherit the
	// harness credentials.
	cmd := exec.Command(browser, url)
	cmd.Env = envguard.Filter()
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "could not open a browser (%v); open %s manually\n", err, url)
		return
	}
	go func() { _ = cmd.Wait() }()
}

// arenaStorePath is where arena history and votes live, next to the session
// database in the harness data directory.
func arenaStorePath(cfg config.Config) string {
	return filepath.Join(cfg.Persistence.Dir, "arena.json")
}

// newArenaManager builds the arena manager from the resolved config.
func newArenaManager(gw *gateway.Client, cfg config.Config) (*arena.Manager, error) {
	store, err := arena.OpenStore(arenaStorePath(cfg))
	if err != nil {
		return nil, err
	}
	timeout := cfg.Arena.Timeout
	if timeout <= 0 {
		timeout = cfg.OmniRoute.Timeout
	}
	return arena.NewManager(gw, arena.Options{
		Store:       store,
		Timeout:     timeout,
		MaxTokens:   cfg.Arena.MaxTokens,
		Temperature: cfg.Arena.Temperature,
	}), nil
}

// arenaAPIHandler serves /v1/arena/*: the model catalog, run start/stream/
// cancel/vote, history and the computed model records.
func arenaAPIHandler(mgr *arena.Manager, defaults []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v1/arena/")
		path = strings.TrimSuffix(path, "/")

		switch {
		case path == "models":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			ids, err := mgr.Models(r.Context())
			body := map[string]any{"models": ids, "defaults": defaults}
			if err != nil {
				body["models"] = []string{}
				body["error"] = err.Error()
			}
			writeJSON(w, http.StatusOK, body)
			return

		case path == "stats":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"stats": mgr.Stats()})
			return

		case path == "history":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"runs": mgr.History()})
			return

		case path == "runs":
			switch r.Method {
			case http.MethodGet:
				writeJSON(w, http.StatusOK, map[string]any{"runs": mgr.History()})
			case http.MethodPost:
				var req struct {
					Prompt string   `json:"prompt"`
					Models []string `json:"models"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad request: " + err.Error()})
					return
				}
				models := req.Models
				if len(models) == 0 {
					models = defaults
				}
				run, err := mgr.Start(req.Prompt, models)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusCreated, map[string]any{"run": run})
			default:
				methodNotAllowed(w)
			}
			return

		case strings.HasPrefix(path, "runs/"):
			rest := strings.TrimPrefix(path, "runs/")
			runID, action, _ := strings.Cut(rest, "/")
			if runID == "" {
				http.NotFound(w, r)
				return
			}
			switch action {
			case "":
				if r.Method != http.MethodGet {
					methodNotAllowed(w)
					return
				}
				run, ok := mgr.Run(runID)
				if !ok {
					writeJSON(w, http.StatusNotFound, map[string]any{"error": arena.ErrRunNotFound.Error()})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"run": run})
				return
			case "events":
				if r.Method != http.MethodGet {
					methodNotAllowed(w)
					return
				}
				arenaEventsHandler(mgr, runID)(w, r)
				return
			case "cancel":
				if r.Method != http.MethodPost {
					methodNotAllowed(w)
					return
				}
				if !mgr.Cancel(runID) {
					writeJSON(w, http.StatusNotFound, map[string]any{
						"cancelled": false, "error": "no such running arena run",
					})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"runId": runID, "cancelled": true})
				return
			case "vote":
				if r.Method != http.MethodPost {
					methodNotAllowed(w)
					return
				}
				var req struct {
					Winner string `json:"winner"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad request: " + err.Error()})
					return
				}
				run, err := mgr.Vote(runID, req.Winner)
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, arena.ErrRunNotFound) {
						status = http.StatusNotFound
					}
					writeJSON(w, status, map[string]any{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"run": run})
				return
			}
		}
		http.NotFound(w, r)
	}
}

func methodNotAllowed(w http.ResponseWriter) {
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// arenaEventsHandler streams one run's events as Server-Sent Events. Each
// message uses the default event type (so EventSource.onmessage sees it), and
// its id is the event sequence, which also makes reconnects resumable via
// ?since= or the Last-Event-ID header.
func arenaEventsHandler(mgr *arena.Manager, runID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		since := 0
		if raw := r.URL.Query().Get("since"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				since = n
			}
		} else if raw := r.Header.Get("Last-Event-ID"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				since = n
			}
		}
		// Check the run exists before committing to a 200 stream, so a typo'd
		// id gets a plain 404 rather than an empty stream.
		if _, exists := mgr.Run(runID); !exists {
			http.Error(w, arena.ErrRunNotFound.Error(), http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		_ = mgr.Stream(r.Context(), runID, since, func(e arena.Event) error {
			raw, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, raw); err != nil {
				return err
			}
			flusher.Flush()
			return nil
		})
	}
}
