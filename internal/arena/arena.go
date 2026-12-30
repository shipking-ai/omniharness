// Package arena races several models against one prompt through OmniRoute and
// records which answer the user preferred.
//
// A run fans the prompt out to every chosen model at once. Each model streams
// its own answer independently: one model timing out, refusing or failing
// records an error in its column and leaves the others running. Every measured
// figure (first token, total time, tokens, speed) is optional — an absent value
// means it was not measured, never zero.
//
// All model calls go through gateway.Client, the only OmniRoute client in the
// Go program; this package adds no HTTP client of its own.
package arena

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"omniharness/internal/gateway"
	"omniharness/internal/id"
)

// Run statuses.
const (
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusCancelled = "cancelled"
)

// Model result statuses.
const (
	ResultDone      = "done"
	ResultError     = "error"
	ResultTimeout   = "timeout"
	ResultCancelled = "cancelled"
)

// VoteDraw is the winner value that counts a run as a draw.
const VoteDraw = "draw"

// Errors returned by Manager.
var (
	ErrRunNotFound  = errors.New("no such arena run")
	ErrRunActive    = errors.New("this run is still streaming; wait for it to finish")
	ErrAlreadyVoted = errors.New("this run already has a vote")
)

// ModelResult is one model's answer and measurements in a run.
type ModelResult struct {
	Model string `json:"model"`
	// Status is running | done | error | timeout | cancelled.
	Status string `json:"status"`
	Answer string `json:"answer"`
	Error  string `json:"error,omitempty"`
	// Measured figures. Each is absent (nil) when it was not observed: a
	// non-streaming answer has no first-token time, and a gateway that
	// reports no completion tokens gets no speed.
	FirstTokenMs     *int64   `json:"firstTokenMs,omitempty"`
	TotalMs          *int64   `json:"totalMs,omitempty"`
	CompletionTokens *int64   `json:"completionTokens,omitempty"`
	TokensPerSec     *float64 `json:"tokensPerSec,omitempty"`
	Provider         string   `json:"provider,omitempty"`
	ResolvedModel    string   `json:"resolvedModel,omitempty"`
	FinishReason     string   `json:"finishReason,omitempty"`
}

// Vote is a user's verdict on a finished run.
type Vote struct {
	Winner string    `json:"winner"` // a model id, or VoteDraw
	At     time.Time `json:"at"`
}

// Run is one arena race: one prompt, several models, at most one vote.
type Run struct {
	ID        string        `json:"id"`
	Prompt    string        `json:"prompt"`
	CreatedAt time.Time     `json:"createdAt"`
	Status    string        `json:"status"`
	Results   []ModelResult `json:"results"`
	Vote      *Vote         `json:"vote,omitempty"`
}

// ModelStats is the running record for one model across saved runs.
type ModelStats struct {
	Model  string `json:"model"`
	Runs   int    `json:"runs"`
	Wins   int    `json:"wins"`
	Losses int    `json:"losses"`
	Draws  int    `json:"draws"`
	Errors int    `json:"errors"`
	// Averages over completed answers that actually measured the figure.
	AvgFirstTokenMs *float64 `json:"avgFirstTokenMs,omitempty"`
	AvgTotalMs      *float64 `json:"avgTotalMs,omitempty"`
	AvgTokensPerSec *float64 `json:"avgTokensPerSec,omitempty"`
}

// Event is one item on a run's stream. Seq starts at 1 and is contiguous.
type Event struct {
	Seq    int    `json:"seq"`
	Type   string `json:"type"` // contender.started | contender.delta | contender.done | contender.error | run.done
	Model  string `json:"model,omitempty"`
	Delta  string `json:"delta,omitempty"`
	Status string `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	// FirstTokenMs is set on the first delta event, when it was measured.
	FirstTokenMs *int64       `json:"firstTokenMs,omitempty"`
	Result       *ModelResult `json:"result,omitempty"`
	Run          *Run         `json:"run,omitempty"`
}

// Store persists arena history to a JSON file. An empty path keeps it in
// memory only (used by tests). Saves are atomic (temp file + rename).
type Store struct {
	path string
	mu   sync.Mutex
	runs []Run // oldest first
}

const maxStoredRuns = 500

// OpenStore loads the arena history at path, creating nothing until a save.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("read arena history %s: %w", path, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	var disk struct {
		Runs []Run `json:"runs"`
	}
	if err := json.Unmarshal(raw, &disk); err != nil {
		return nil, fmt.Errorf("decode arena history %s: %w", path, err)
	}
	s.runs = disk.Runs
	return s, nil
}

// Path returns the file the store writes to, or "" for an in-memory store.
func (s *Store) Path() string { return s.path }

// upsert writes run into the store (replacing an earlier copy of the same id,
// appending when new) and persists the whole file.
func (s *Store) upsert(run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	replaced := false
	for i := range s.runs {
		if s.runs[i].ID == run.ID {
			s.runs[i] = run
			replaced = true
			break
		}
	}
	if !replaced {
		s.runs = append(s.runs, run)
		if len(s.runs) > maxStoredRuns {
			s.runs = s.runs[len(s.runs)-maxStoredRuns:]
		}
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create arena history directory: %w", err)
	}
	raw, err := json.MarshalIndent(struct {
		Runs []Run `json:"runs"`
	}{s.runs}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write arena history: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace arena history: %w", err)
	}
	return nil
}

func (s *Store) get(runID string) (Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.runs {
		if s.runs[i].ID == runID {
			return cloneRun(s.runs[i]), true
		}
	}
	return Run{}, false
}

// list returns stored runs newest first.
func (s *Store) list() []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, 0, len(s.runs))
	for i := len(s.runs) - 1; i >= 0; i-- {
		out = append(out, cloneRun(s.runs[i]))
	}
	return out
}

// Options configure a Manager. Timeout bounds each model's call; zero uses the
// gateway client's own timeout.
type Options struct {
	Store       *Store
	Timeout     time.Duration
	MaxTokens   int
	Temperature float64
}

// Manager owns live runs and the persisted history.
type Manager struct {
	gw          *gateway.Client
	store       *Store
	timeout     time.Duration
	maxTokens   int
	temperature float64

	mu     sync.Mutex
	live   map[string]*liveRun
	active map[string]*Run
}

// NewManager builds a manager over gw. A nil store becomes an in-memory store.
func NewManager(gw *gateway.Client, opts Options) *Manager {
	store := opts.Store
	if store == nil {
		store = &Store{}
	}
	return &Manager{
		gw:          gw,
		store:       store,
		timeout:     opts.Timeout,
		maxTokens:   opts.MaxTokens,
		temperature: opts.Temperature,
		live:        map[string]*liveRun{},
		active:      map[string]*Run{},
	}
}

// liveRun holds the event log of one run. Subscribers wait on the changed
// channel and read from the log, so a slow client never drops a delta and a
// reconnecting client can replay from where it stopped.
type liveRun struct {
	mu      sync.Mutex
	events  []Event
	done    bool
	changed chan struct{}
	cancel  context.CancelFunc
}

func (l *liveRun) append(e Event) {
	l.mu.Lock()
	e.Seq = len(l.events) + 1
	l.events = append(l.events, e)
	l.notifyLocked()
	l.mu.Unlock()
}

func (l *liveRun) notifyLocked() {
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *liveRun) markDone() {
	l.mu.Lock()
	if !l.done {
		l.done = true
		l.notifyLocked()
	}
	l.mu.Unlock()
}

func (l *liveRun) read(since int) ([]Event, bool, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if since < 0 {
		since = 0
	}
	if since >= len(l.events) {
		return nil, l.done, l.changed
	}
	out := make([]Event, len(l.events)-since)
	copy(out, l.events[since:])
	return out, l.done, l.changed
}

// Start launches a run with one goroutine per model and returns immediately
// with the run snapshot while its answers are still streaming.
func (m *Manager) Start(prompt string, models []string) (*Run, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	models = dedupeModels(models)
	if len(models) == 0 {
		return nil, errors.New("select at least one model")
	}
	run := &Run{
		ID:        id.New(),
		Prompt:    prompt,
		CreatedAt: time.Now().UTC(),
		Status:    StatusRunning,
		Results:   make([]ModelResult, 0, len(models)),
	}
	for _, mod := range models {
		run.Results = append(run.Results, ModelResult{Model: mod, Status: StatusRunning})
	}

	runCtx, cancel := context.WithCancel(context.Background())
	live := &liveRun{changed: make(chan struct{}), cancel: cancel}
	m.mu.Lock()
	m.live[run.ID] = live
	m.active[run.ID] = run
	// Persist the running run now so it is visible in history while it
	// streams; finish() stores the final snapshot.
	persistErr := m.store.upsert(cloneRun(*run))
	m.mu.Unlock()
	if persistErr != nil {
		cancel()
		return nil, persistErr
	}

	modelsCopy := append([]string(nil), models...)
	go func() {
		var wg sync.WaitGroup
		for i := range modelsCopy {
			wg.Add(1)
			go func(idx int, model string) {
				defer wg.Done()
				m.runContender(runCtx, run.ID, live, idx, model, prompt)
			}(i, modelsCopy[i])
		}
		wg.Wait()
		m.finish(runCtx, run.ID, live, cancel)
	}()
	snapshot := cloneRun(*run)
	return &snapshot, nil
}

// runContender performs one model call and records everything it observed.
// It never returns an error to its caller: every failure becomes that model's
// own result, leaving the other columns untouched.
func (m *Manager) runContender(parent context.Context, runID string, live *liveRun, idx int, model, prompt string) {
	live.append(Event{Type: "contender.started", Model: model})

	ctx := parent
	var cancel context.CancelFunc
	if m.timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, m.timeout)
		defer cancel()
	}
	req := gateway.ChatRequest{
		Model:       model,
		Messages:    []gateway.Message{{Role: "user", Content: prompt}},
		MaxTokens:   m.maxTokens,
		Temperature: m.temperature,
	}

	start := time.Now()
	var firstTokenMs *int64
	var answer strings.Builder
	onText := func(chunk string) {
		if chunk == "" {
			return
		}
		var eventFirst *int64
		if firstTokenMs == nil {
			ms := time.Since(start).Milliseconds()
			firstTokenMs = &ms
			eventFirst = cloneInt(firstTokenMs)
		}
		answer.WriteString(chunk)
		live.append(Event{Type: "contender.delta", Model: model, Delta: chunk, FirstTokenMs: eventFirst})
	}

	resp, err := m.gw.ChatStream(ctx, req, onText)
	elapsed := time.Since(start)
	totalMs := elapsed.Milliseconds()

	// A gateway that answers without streaming never calls onText. Its whole
	// reply still belongs to the answer (and to watchers as one delta), but
	// there is no first-token time: that was not observed.
	if answer.Len() == 0 && resp != nil && len(resp.Choices) > 0 {
		if content := resp.Choices[0].Message.Content; content != "" {
			answer.WriteString(content)
			live.append(Event{Type: "contender.delta", Model: model, Delta: content})
		}
	}

	result := ModelResult{Model: model, Answer: answer.String()}
	if firstTokenMs != nil {
		result.FirstTokenMs = cloneInt(firstTokenMs)
	}
	result.TotalMs = cloneInt(&totalMs)

	var finish string
	if resp != nil && len(resp.Choices) > 0 {
		finish = resp.Choices[0].FinishReason
	}
	switch {
	case err != nil && parent.Err() != nil:
		result.Status = ResultCancelled
		result.Error = "cancelled"
	case err != nil && (ctx.Err() == context.DeadlineExceeded || isTimeout(err)):
		result.Status = ResultTimeout
		if m.timeout > 0 {
			result.Error = fmt.Sprintf("timed out after %s", m.timeout)
		} else {
			result.Error = "timed out"
		}
	case err != nil:
		result.Status = ResultError
		result.Error = err.Error()
	case strings.TrimSpace(result.Answer) == "" && (finish == "content_filter" || finish == "refusal"):
		result.Status = ResultError
		result.Error = "the model refused to answer"
	case strings.TrimSpace(result.Answer) == "":
		result.Status = ResultError
		result.Error = "the model returned an empty answer"
	default:
		result.Status = ResultDone
		result.FinishReason = finish
		if resp != nil {
			result.Provider = resp.Provider
			result.ResolvedModel = resp.Model
			if resp.Usage.CompletionTokens > 0 {
				tokens := resp.Usage.CompletionTokens
				result.CompletionTokens = &tokens
				if secs := elapsed.Seconds(); secs > 0 {
					tps := float64(tokens) / secs
					result.TokensPerSec = &tps
				}
			}
		}
	}

	m.mu.Lock()
	if run := m.active[runID]; run != nil && idx < len(run.Results) {
		run.Results[idx] = result
	}
	m.mu.Unlock()

	evType := "contender.done"
	if result.Status != ResultDone {
		evType = "contender.error"
	}
	resCopy := cloneResult(result)
	live.append(Event{
		Type:   evType,
		Model:  model,
		Status: result.Status,
		Error:  result.Error,
		Result: &resCopy,
	})
}

// finish stores the completed run, publishes run.done, and keeps the event log
// around briefly so a client that connects just after the run ends still sees
// its full stream.
func (m *Manager) finish(runCtx context.Context, runID string, live *liveRun, cancel context.CancelFunc) {
	defer cancel()

	m.mu.Lock()
	run := m.active[runID]
	if run == nil {
		m.mu.Unlock()
		live.markDone()
		return
	}
	if runCtx.Err() != nil {
		run.Status = StatusCancelled
	} else {
		run.Status = StatusDone
	}
	snapshot := cloneRun(*run)
	persistErr := m.store.upsert(snapshot)
	delete(m.active, runID)
	m.mu.Unlock()

	if persistErr != nil {
		// The run still streams to the client; persistence failure is
		// surfaced on the run itself rather than dropped.
		live.append(Event{Type: "run.done", Status: snapshot.Status, Error: persistErr.Error(), Run: &snapshot})
	} else {
		live.append(Event{Type: "run.done", Status: snapshot.Status, Run: &snapshot})
	}
	live.markDone()
	time.AfterFunc(10*time.Minute, func() {
		m.mu.Lock()
		delete(m.live, runID)
		m.mu.Unlock()
	})
}

// Run returns a snapshot of one run, live or stored.
func (m *Manager) Run(runID string) (Run, bool) {
	m.mu.Lock()
	if run := m.active[runID]; run != nil {
		out := cloneRun(*run)
		m.mu.Unlock()
		return out, true
	}
	m.mu.Unlock()
	return m.store.get(runID)
}

// History returns saved runs newest first.
func (m *Manager) History() []Run { return m.store.list() }

// Cancel stops a running run. It reports false when the run is unknown or has
// already finished.
func (m *Manager) Cancel(runID string) bool {
	m.mu.Lock()
	run := m.active[runID]
	live := m.live[runID]
	running := run != nil && run.Status == StatusRunning
	m.mu.Unlock()
	if !running || live == nil || live.cancel == nil {
		return false
	}
	live.cancel()
	return true
}

// Vote records the user's verdict for a finished run and persists it.
func (m *Manager) Vote(runID, winner string) (Run, error) {
	winner = strings.TrimSpace(winner)
	if winner == "" {
		return Run{}, errors.New("vote requires a model id or \"draw\"")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[runID] != nil {
		return Run{}, ErrRunActive
	}
	run, ok := m.store.get(runID)
	if !ok {
		return Run{}, ErrRunNotFound
	}
	if run.Vote != nil {
		return Run{}, ErrAlreadyVoted
	}
	completed := 0
	winnerFound := false
	for _, r := range run.Results {
		if r.Status != ResultDone {
			continue
		}
		completed++
		if r.Model == winner {
			winnerFound = true
		}
	}
	if winner == VoteDraw {
		if completed < 2 {
			return Run{}, errors.New("a draw needs at least two completed answers")
		}
	} else if !winnerFound {
		return Run{}, fmt.Errorf("%q is not a completed answer in this run", winner)
	}
	run.Vote = &Vote{Winner: winner, At: time.Now().UTC()}
	if err := m.store.upsert(run); err != nil {
		return Run{}, err
	}
	return cloneRun(run), nil
}

// Stats computes each model's win/loss/draw record and measured averages from
// saved runs.
func (m *Manager) Stats() []ModelStats {
	type acc struct {
		stats    ModelStats
		nFT      int
		nTotal   int
		nTPS     int
		sumFT    float64
		sumTotal float64
		sumTPS   float64
	}
	byModel := map[string]*acc{}
	get := func(model string) *acc {
		a := byModel[model]
		if a == nil {
			a = &acc{stats: ModelStats{Model: model}}
			byModel[model] = a
		}
		return a
	}

	for _, run := range m.store.list() {
		for _, r := range run.Results {
			if r.Model == "" {
				continue
			}
			a := get(r.Model)
			a.stats.Runs++
			if r.Status != ResultDone {
				a.stats.Errors++
			}
			if r.Status == ResultDone {
				if r.FirstTokenMs != nil {
					a.sumFT += float64(*r.FirstTokenMs)
					a.nFT++
				}
				if r.TotalMs != nil {
					a.sumTotal += float64(*r.TotalMs)
					a.nTotal++
				}
				if r.TokensPerSec != nil {
					a.sumTPS += *r.TokensPerSec
					a.nTPS++
				}
			}
		}
		if run.Vote == nil {
			continue
		}
		if run.Vote.Winner == VoteDraw {
			for _, r := range run.Results {
				if r.Status == ResultDone {
					get(r.Model).stats.Draws++
				}
			}
			continue
		}
		for _, r := range run.Results {
			if r.Status != ResultDone {
				continue
			}
			if r.Model == run.Vote.Winner {
				get(r.Model).stats.Wins++
			} else {
				get(r.Model).stats.Losses++
			}
		}
	}

	out := make([]ModelStats, 0, len(byModel))
	for _, a := range byModel {
		if a.nFT > 0 {
			v := a.sumFT / float64(a.nFT)
			a.stats.AvgFirstTokenMs = &v
		}
		if a.nTotal > 0 {
			v := a.sumTotal / float64(a.nTotal)
			a.stats.AvgTotalMs = &v
		}
		if a.nTPS > 0 {
			v := a.sumTPS / float64(a.nTPS)
			a.stats.AvgTokensPerSec = &v
		}
		out = append(out, a.stats)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Wins != out[j].Wins {
			return out[i].Wins > out[j].Wins
		}
		if out[i].Runs != out[j].Runs {
			return out[i].Runs > out[j].Runs
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// Stream replays a run's events after seq "since" and follows it live until it
// finishes or ctx ends. send is called synchronously in order.
func (m *Manager) Stream(ctx context.Context, runID string, since int, send func(Event) error) error {
	m.mu.Lock()
	live := m.live[runID]
	m.mu.Unlock()
	if live == nil {
		// A finished run whose live log expired (or one from an earlier
		// process): send the stored snapshot as a single run.done event.
		if run, ok := m.store.get(runID); ok {
			return send(Event{Seq: 1, Type: "run.done", Status: run.Status, Run: &run})
		}
		return ErrRunNotFound
	}
	if since < 0 {
		since = 0
	}
	for {
		events, done, changed := live.read(since)
		for _, e := range events {
			if err := send(e); err != nil {
				return err
			}
			since = e.Seq
		}
		if done && len(events) == 0 {
			return nil
		}
		if done {
			// Events were just drained; the log cannot grow further.
			if len(events) > 0 {
				continue
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}

// Models returns the gateway's model catalog.
func (m *Manager) Models(ctx context.Context) ([]string, error) {
	return m.gw.ListCatalog(ctx)
}

func isTimeout(err error) bool {
	var ge *gateway.Error
	return errors.As(err, &ge) && ge.Kind == gateway.KindTimeout
}

func dedupeModels(models []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(models))
	for _, mod := range models {
		mod = strings.TrimSpace(mod)
		if mod == "" || seen[mod] {
			continue
		}
		seen[mod] = true
		out = append(out, mod)
	}
	return out
}

func cloneInt(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneFloat(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneResult(r ModelResult) ModelResult {
	r.FirstTokenMs = cloneInt(r.FirstTokenMs)
	r.TotalMs = cloneInt(r.TotalMs)
	r.CompletionTokens = cloneInt(r.CompletionTokens)
	r.TokensPerSec = cloneFloat(r.TokensPerSec)
	return r
}

func cloneRun(r Run) Run {
	out := r
	out.Results = make([]ModelResult, len(r.Results))
	for i, res := range r.Results {
		out.Results[i] = cloneResult(res)
	}
	if r.Vote != nil {
		v := *r.Vote
		out.Vote = &v
	}
	return out
}
