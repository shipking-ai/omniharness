// Package runtime wires every subsystem together: configuration, event bus,
// durable store, gateway, tools, policy, context, evaluation, repair and the
// orchestrator. The CLI and TUI are thin consumers of this layer.
package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omniharness/internal/agent"
	"omniharness/internal/budget"
	"omniharness/internal/command"
	"omniharness/internal/config"
	composer "omniharness/internal/context"
	"omniharness/internal/envguard"
	"omniharness/internal/evaluate"
	"omniharness/internal/event"
	"omniharness/internal/gateway"
	"omniharness/internal/id"
	"omniharness/internal/mcp"
	"omniharness/internal/memory"
	"omniharness/internal/model"
	"omniharness/internal/orchestrator"
	"omniharness/internal/policy"
	"omniharness/internal/repair"
	"omniharness/internal/session"
	"omniharness/internal/strategy"
	"omniharness/internal/task"
	"omniharness/internal/tools"
)

// Runtime is the composed application.
type Runtime struct {
	Cfg          config.Config
	Bus          *event.Bus
	Store        *session.Store
	Gateway      *gateway.Client
	ModelSel     *model.Selector
	Tools        *tools.Registry
	Policy       *policy.Engine
	Composer     *composer.Composer
	Evaluators   *evaluate.Registry
	Repair       *repair.Engine
	Analyzer     *task.Analyzer
	Orchestrator *orchestrator.Orchestrator
	Workspace    string

	// CommandIssues records configured commands that could not be registered,
	// almost always because the program is not installed. Not an error: the
	// rest of the harness still works without ffmpeg.
	CommandIssues []string

	MCPClients []*mcp.Client
	stopSinks  []func()

	sink *persistenceSink
}

// persistenceSink drains bus events into the store asynchronously. lastWritten
// is the publish-seq of the most recent event durably handled (written or
// skipped for lack of a session), so FlushEvents can prove ordering.
type persistenceSink struct {
	ch          <-chan event.Event
	done        chan struct{} // closed when the drain goroutine has fully exited
	lastWritten atomic.Uint64
}

// Options tweak construction (used in tests).
type Options struct {
	// Store overrides the default SQLite store location (tests).
	Store *session.Store
	// Gateway overrides the OmniRoute client (tests).
	Gateway *gateway.Client
	// DisablePersistenceSink skips event→store persistence.
	DisablePersistenceSink bool
}

// New builds a fully wired runtime from configuration.
func New(cfg config.Config, opts Options) (*Runtime, error) {
	bus := event.NewBus()

	var store *session.Store
	var err error
	if opts.Store != nil {
		store = opts.Store
	} else {
		store, err = session.Open(cfg.Persistence.Dir)
		if err != nil {
			return nil, err
		}
	}

	// Every failure below this point returns before the Runtime exists, so
	// nothing would ever close the store we just opened: on Windows that
	// leaves the database file locked, and the process holds a handle for its
	// lifetime. Only a store this function opened is closed — one passed in
	// belongs to the caller.
	ownStore := opts.Store == nil
	failed := true
	defer func() {
		if failed && ownStore {
			store.Close()
		}
	}()

	gw := opts.Gateway
	if gw == nil {
		gw = gateway.New(cfg.OmniRoute.Endpoint, cfg.OmniRoute.Timeout, cfg.OmniRoute.APIKey)
	}

	workspace, err := os.Getwd()
	if err != nil {
		workspace = "."
	}
	workspace, _ = filepath.Abs(workspace)
	if cfg.Policy.WorkspaceRoot != "" {
		workspace = cfg.Policy.WorkspaceRoot
	}

	// Applies before any tool can spawn a subprocess.
	envguard.Configure(cfg.Policy.SecretEnv)

	// A tool name the model API refuses is rewritten, not fatal: one line says
	// what changed, and the run goes on.
	tools.OnNameRewritten = func(from, to string) {
		fmt.Fprintf(os.Stderr, "note: tool %q is offered to the model as %q (the model API allows letters, digits, _ and -)\n", from, to)
	}

	projectMemory := memory.Project(store)

	var commandIssues []string
	reg := tools.NewRegistry()
	native := tools.NewNative(workspace)
	native.Memory = projectMemory
	if err := native.Register(reg); err != nil {
		return nil, fmt.Errorf("register native tools: %w", err)
	}

	// Commands the operator declared. A configured program that is not
	// installed is reported and skipped rather than registered: a tool that
	// cannot possibly run should be visible as absent, not as a failure on
	// first use.
	for _, c := range cfg.Commands {
		caps, err := tools.ParseCapabilities(c.Capabilities)
		if err != nil {
			return nil, fmt.Errorf("command %q: %w", c.Name, err)
		}
		effects, err := tools.ParseEffects(c.Effects)
		if err != nil {
			return nil, fmt.Errorf("command %q: %w", c.Name, err)
		}
		ct, err := command.New(command.Spec{
			Name: c.Name, Description: c.Description, Command: c.Command,
			Args: c.Args, ArgsParam: c.ArgsParam,
			Capabilities: caps, Effects: effects,
			Risk: tools.Risk(c.Risk), Timeout: c.Timeout,
		}, workspace)
		if err != nil {
			return nil, err
		}
		if err := ct.Available(); err != nil {
			commandIssues = append(commandIssues, fmt.Sprintf("%s: %v", c.Name, err))
			continue
		}
		if err := reg.Register(ct); err != nil {
			return nil, fmt.Errorf("register command %q: %w", c.Name, err)
		}
	}

	pol := policy.NewEngine(policy.Config{
		RiskAction:              cfg.Policy.RiskAction,
		AllowedTools:            cfg.Policy.AllowedTools,
		BlockedTools:            cfg.Policy.BlockedTools,
		WorkspaceRoot:           workspace,
		ShellAllowed:            cfg.Policy.ShellAllowed,
		GitPushRequiresApproval: cfg.Policy.GitPushRequiresApproval,
	}, nil)

	evals := evaluate.NewRegistry()
	if err := evals.RegisterDefaults(); err != nil {
		return nil, err
	}
	// Build and test evaluators run code the model can write (a package.json
	// script, a test file). With the shell off, that would be a shell by
	// another name, so they only run when the shell is allowed.
	evals.AllowWorkspaceCode = cfg.Policy.ShellAllowed

	composerLimits := composer.Limits{CondenseAt: 96 << 10}
	advisor := &memory.Advisor{Store: store}
	modelSel := model.NewSelector(cfg.Models.Default, cfg.Models.Capabilities)
	// A typo here silently removes a capability — a model declared "vison"
	// would never be offered an image — so it fails at startup instead.
	if err := modelSel.SetSupports(cfg.Models.Supports); err != nil {
		return nil, err
	}
	// Performance memory can substitute an empirically better model among the
	// configured candidates, with an explainable reason; cold start declines.
	modelSel.Empirical = func(resolved string, candidates []string) (string, string, bool) {
		advice, ok := advisor.RecommendModel(candidates)
		if !ok {
			return "", "", false
		}
		return advice.Model, advice.Reason, true
	}
	r := &Runtime{
		Cfg:        cfg,
		Bus:        bus,
		Store:      store,
		Gateway:    gw,
		ModelSel:   modelSel,
		Tools:      reg,
		Policy:     pol,
		Composer:   composer.NewComposer(composerLimits),
		Evaluators: evals,
		Repair:     &repair.Engine{MaxAttempts: 2},
		Analyzer:   &task.Analyzer{RepoRoot: workspace},
		Workspace:  workspace,
	}
	r.CommandIssues = commandIssues

	// Off by default (see config.Task.DeepAnalysis) — nil disables the pass
	// entirely, exactly as if this field didn't exist.
	var deepAnalyzer *task.DeepAnalyzer
	if cfg.Task.DeepAnalysis {
		deepAnalyzer = &task.DeepAnalyzer{Gateway: gw, ModelSel: r.ModelSel}
	}

	r.Orchestrator = orchestrator.New(orchestrator.Deps{
		Bus:      bus,
		Store:    store,
		Gateway:  gw,
		ModelSel: r.ModelSel,
		Roles:    agent.DefaultRoles(),
		// One source of truth: the models declared able to see, read from the
		// same place selection reads.
		VisionModels:   modelSel.Supporting(model.PropVision),
		Evaluators:     evals,
		Repair:         r.Repair,
		Analyzer:       r.Analyzer,
		DeepAnalyzer:   deepAnalyzer,
		Strategist:     strategy.Selector{},
		Tools:          reg,
		Policy:         pol,
		Composer:       r.Composer,
		Workspace:      workspace,
		Advisor:        advisor,
		Memory:         projectMemory,
		MaxConcurrency: cfg.Budgets.MaxAgents,
		MaxTaskRepairs: cfg.Budgets.MaxRepairCycl,
	})

	if !opts.DisablePersistenceSink {
		r.startPersistenceSink()
	}
	failed = false
	return r, nil
} // startPersistenceSink persists every event to the session store.
func (r *Runtime) startPersistenceSink() {
	ch, cancel := r.Bus.Subscribe(1024)
	s := &persistenceSink{ch: ch, done: make(chan struct{})}
	r.sink = s
	r.stopSinks = append(r.stopSinks, cancel)
	go func() {
		defer close(s.done)
		for e := range ch {
			if e.SessionID != "" {
				if err := r.Store.AppendEvent(e.SessionID, e); err != nil {
					// Persistence failure must not kill the runtime, but it must
					// not vanish silently either: surface it on the bus.
					r.Bus.Publish(event.New(&event.LogMessageData{Message: "persist event: " + err.Error()}))
				}
			}
			// Record AFTER the write so lastWritten is a durable-handled marker.
			s.lastWritten.Store(e.Seq)
		}
	}()
}

// FlushEvents waits (bounded by ctx) until every event published before the
// call has been durably handled (written, or skipped for lacking a session).
// RunTask calls it before returning so a completed task is never represented
// as finished while its terminal events are still in flight. It snapshots the
// bus publish sequence, so events published concurrently after the call are
// not covered (correct: they are not part of this task's completion).
// Returns true when fully flushed.
func (r *Runtime) FlushEvents(ctx context.Context) bool {
	s := r.sink
	if s == nil {
		return true
	}
	target := r.Bus.Sequence()
	for s.lastWritten.Load() < target {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Millisecond):
		}
	}
	return true
}

// Close shuts down the runtime: MCP clients, sinks, store.
func (r *Runtime) Close() {
	for _, cancel := range r.stopSinks {
		cancel()
	}
	// Wait for the persistence sink to finish draining buffered events before
	// closing the store. Subscribe's cancel only closes the channel; the drain
	// goroutine still processes whatever is buffered, so a late AppendEvent
	// would otherwise race Store.Close and (in tests) t.TempDir's RemoveAll,
	// leaving files behind ("directory not empty").
	if r.sink != nil {
		select {
		case <-r.sink.done:
		case <-time.After(5 * time.Second):
		}
	}
	for _, c := range r.MCPClients {
		_ = c.Close()
	}
	r.Store.Close()
}

// SetApprover installs the human-approval callback into the policy engine.
func (r *Runtime) SetApprover(a policy.Approver) { r.Policy.SetApprover(a) }

// CancelTask stops one running task and reports whether it was running. The
// task id comes from the task.created event, so a client watching the stream
// can cancel a run it is only observing — POST /v1/tasks does not return until
// the run is over, so the socket that started it is not a usable handle.
func (r *Runtime) CancelTask(taskID string) bool {
	return r.Orchestrator.CancelTask(taskID)
}

// NewSession creates and records a session.
func (r *Runtime) NewSession(cwd, title string) (*session.Session, error) {
	ss := &session.Session{ID: id.New(), CWD: cwd, Title: title, Status: "active"}
	if err := r.Store.CreateSession(ss); err != nil {
		return nil, err
	}
	e := event.New(&event.SessionStartedData{CWD: cwd, Title: title})
	e.SessionID = ss.ID
	r.Bus.Publish(e)
	return ss, nil
}

// RunOptions control RunTask.
type RunOptions struct {
	// TaskID reuses an existing task (resume path).
	TaskID string
	// Headless suppresses interactive output.
	Headless bool
	// Deadline caps wall-clock time.
	Deadline time.Duration
	// Budget overrides per-task budgets.
	Budget budget.Budget
	// ApproveAll auto-grants high-risk approvals.
	ApproveAll bool
	// Mode is the working mode for this run (plan, build, research, crazy).
	// Empty keeps the historical no-mode behavior.
	Mode task.Mode
}

// RunTask analyzes, plans and executes a task, returning the durable task.
// budgetFor resolves the ceilings for a run: an explicit per-run value wins,
// and each dimension the caller left at zero falls back to the config file.
// Without this the [budgets] section only reached the orchestrator concurrency
// and repair caps — max_tokens, max_cost_usd, max_duration and max_tool_calls
// were read from the file, stored, and never consulted again.
func (r *Runtime) budgetFor(override budget.Budget) budget.Budget {
	b := override
	if b.MaxTokens == 0 {
		b.MaxTokens = r.Cfg.Budgets.MaxTokens
	}
	if b.MaxCostUSD == 0 {
		b.MaxCostUSD = r.Cfg.Budgets.MaxCostUSD
	}
	if b.MaxDuration == 0 {
		b.MaxDuration = r.Cfg.Budgets.MaxDuration
	}
	if b.MaxToolCalls == 0 {
		b.MaxToolCalls = r.Cfg.Budgets.MaxToolCalls
	}
	return b
}

func (r *Runtime) RunTask(ctx context.Context, sessionID, prompt string, opts RunOptions) (*task.Task, error) {
	spec := task.Spec{
		Prompt:    prompt,
		CWD:       r.Workspace,
		SessionID: sessionID,
		Mode:      opts.Mode,
		Budget:    r.budgetFor(opts.Budget),
		Deadline:  time.Now().Add(opts.Deadline).UTC(),
	}
	if opts.ApproveAll {
		// Scoped to this run's context. Replacing the engine's approver here
		// changed the whole process permanently, so one approve-all task left
		// every later task on a `serve` process auto-approving.
		ctx = policy.WithAutoApprove(ctx)
	}
	if opts.Deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Deadline)
		defer cancel()
	}
	tsk, err := r.Orchestrator.Run(ctx, sessionID, spec, opts.TaskID)
	// Durability barrier: the task row is written synchronously by the
	// orchestrator; this bounds the async event sink so the terminal event
	// (task.completed / task.failed) is durable before the caller sees the
	// result. The task row itself is already durable either way.
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer flushCancel()
	if !r.FlushEvents(flushCtx) {
		r.Bus.Publish(event.New(&event.LogMessageData{Message: "event flush timed out; terminal events may lag the task row"}))
	}
	return tsk, err
}

// Ping verifies OmniRoute connectivity.
func (r *Runtime) Ping(ctx context.Context) error { return r.Gateway.Ping(ctx) }

// LoadMCPServers starts configured MCP servers and registers their tools.
// Servers that fail to start are reported; the rest still load.
func (r *Runtime) LoadMCPServers(ctx context.Context, servers []mcp.Server) error {
	if len(servers) == 0 {
		return nil
	}
	var failures []string
	for _, srv := range servers {
		// Before spawning anything: a mistyped capability makes the server's
		// tools unreachable, which looks like the server never loaded.
		if err := mcp.ValidateCapabilities(srv); err != nil {
			failures = append(failures, err.Error())
			continue
		}
		c := mcp.NewClient(srv)
		if err := c.Start(ctx); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", srv.Name, err))
			continue
		}
		toolInfos, err := c.ListTools(ctx)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: list tools: %v", srv.Name, err))
			_ = c.Close()
			continue
		}
		artifactDir := filepath.Join(r.Workspace, ".omniharness", "artifacts")
		for _, ti := range toolInfos {
			adapter := &mcp.ToolAdapter{Client: c, Info: ti, ArtifactDir: artifactDir}
			if err := r.Tools.Register(adapter); err != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", srv.Name, err))
			}
		}
		r.MCPClients = append(r.MCPClients, c)
		r.watchProvider(c)
	}
	if len(failures) > 0 {
		return fmt.Errorf("MCP load issues: %s", strings.Join(failures, "; "))
	}
	return nil
}

// watchProvider removes a provider's tools when its process goes away. An MCP
// server that dies otherwise leaves its tools registered: they keep being
// offered to every model, and every call to one fails with a timeout the agent
// cannot interpret. Removing them narrows what the agent can do, which is
// true, instead of leaving it reaching for something that is gone.
func (r *Runtime) watchProvider(c *mcp.Client) {
	provider := mcp.ProviderName(c.Name())
	done := make(chan struct{})
	// Close runs every stopSink, and nothing promises it runs only once, so
	// closing this channel directly would panic on a second Close.
	var once sync.Once
	r.stopSinks = append(r.stopSinks, func() { once.Do(func() { close(done) }) })
	go func() {
		select {
		case <-done:
			// Runtime shutting down: Close() handles the process, and the
			// registry is about to be discarded with it.
			return
		case <-c.Done():
		}
		removed := r.Tools.UnregisterProvider(provider)
		r.Bus.Publish(event.New(&event.ProviderLostData{
			Provider: provider,
			Reason:   "the MCP server process ended",
			Tools:    removed,
		}))
	}()
}

// ListSessions lists recent sessions.
func (r *Runtime) ListSessions(limit int) ([]*session.Session, error) {
	return r.Store.ListSessions(limit)
}

// SessionEvents replays events for a session.
func (r *Runtime) SessionEvents(sessionID string, limit int) ([]event.Event, error) {
	return r.Store.Events(sessionID, limit)
}
