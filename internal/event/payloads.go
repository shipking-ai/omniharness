package event

import (
	"time"

	"omniharness/internal/task"
)

// This file defines the typed payloads for every event the runtime can
// publish. Payload structs live here so the event package is the single
// vocabulary of the system; fields are JSON-friendly and self-contained.

// Register all payload factories so sessions can be replayed into typed
// structs.
func init() {
	register := func(f func() Payload) { Register(f) }
	register(func() Payload { return &SessionStartedData{} })
	register(func() Payload { return &SessionEndedData{} })
	register(func() Payload { return &TaskCreatedData{} })
	register(func() Payload { return &TaskAnalyzedData{} })
	register(func() Payload { return &TaskStateData{} })
	register(func() Payload { return &TaskPausedData{} })
	register(func() Payload { return &TaskResumedData{} })
	register(func() Payload { return &TaskCancelledData{} })
	register(func() Payload { return &TaskCompletedData{} })
	register(func() Payload { return &TaskFailedData{} })
	register(func() Payload { return &StrategySelectedData{} })
	register(func() Payload { return &AgentCreatedData{} })
	register(func() Payload { return &AgentStateData{} })
	register(func() Payload { return &AgentStartedData{} })
	register(func() Payload { return &AgentPausedData{} })
	register(func() Payload { return &AgentResumedData{} })
	register(func() Payload { return &AgentCompletedData{} })
	register(func() Payload { return &AgentFailedData{} })
	register(func() Payload { return &AgentCancelledData{} })
	register(func() Payload { return &AgentTranscriptData{} })
	register(func() Payload { return &ModelRequestedData{} })
	register(func() Payload { return &ModelDeltaData{} })
	register(func() Payload { return &ModelRespondedData{} })
	register(func() Payload { return &ModelFailedData{} })
	register(func() Payload { return &ToolRequestedData{} })
	register(func() Payload { return &ToolStartedData{} })
	register(func() Payload { return &ToolFinishedData{} })
	register(func() Payload { return &ToolFailedData{} })
	register(func() Payload { return &ObservationCreatedData{} })
	register(func() Payload { return &ContextData{} })
	register(func() Payload { return &ContextCondensedData{} })
	register(func() Payload { return &EvaluationData{} })
	register(func() Payload { return &EvaluationCompletedData{} })
	register(func() Payload { return &RepairData{} })
	register(func() Payload { return &RepairCompletedData{} })
	register(func() Payload { return &ApprovalData{} })
	register(func() Payload { return &ApprovalGrantedData{} })
	register(func() Payload { return &ApprovalDeniedData{} })
	register(func() Payload { return &BudgetExceededData{} })
	register(func() Payload { return &CheckpointSavedData{} })
	register(func() Payload { return &ProviderLostData{} })
	register(func() Payload { return &LogMessageData{} })
}

// SessionStartedData is published when a session begins.
type SessionStartedData struct {
	CWD   string `json:"cwd"`
	Title string `json:"title,omitempty"`
}

func (*SessionStartedData) EventType() Type { return SessionStarted }

// SessionEndedData is published when a session terminates.
type SessionEndedData struct {
	Reason string `json:"reason,omitempty"`
}

func (*SessionEndedData) EventType() Type { return SessionEnded }

// TaskCreatedData accompanies TaskCreated.
type TaskCreatedData struct {
	Prompt string `json:"prompt"`
}

func (*TaskCreatedData) EventType() Type { return TaskCreated }

// TaskAnalyzedData accompanies TaskAnalyzed and carries the full profile.
type TaskAnalyzedData struct {
	Profile task.Profile `json:"profile"`
}

func (*TaskAnalyzedData) EventType() Type { return TaskAnalyzed }

// TaskStateData accompanies lifecycle transitions (started/paused/resumed/
// cancelled) and status changes.
type TaskStateData struct {
	Status  task.Status `json:"status"`
	Message string      `json:"message,omitempty"`
}

func (*TaskStateData) EventType() Type { return TaskStarted } // overridden below

// ---- task state events reuse TaskStateData with distinct types ----

// TaskPausedData accompanies TaskPaused.
type TaskPausedData TaskStateData

func (*TaskPausedData) EventType() Type { return TaskPaused }

// TaskResumedData accompanies TaskResumed.
type TaskResumedData TaskStateData

func (*TaskResumedData) EventType() Type { return TaskResumed }

// TaskCancelledData accompanies TaskCancelled.
type TaskCancelledData TaskStateData

func (*TaskCancelledData) EventType() Type { return TaskCancelled }

// TaskCompletedData accompanies TaskCompleted.
type TaskCompletedData struct {
	Summary   string   `json:"summary,omitempty"`
	Output    string   `json:"output,omitempty"`
	Artifacts []string `json:"artifacts,omitempty"`
}

func (*TaskCompletedData) EventType() Type { return TaskCompleted }

// TaskFailedData accompanies TaskFailed.
type TaskFailedData struct {
	Status task.Status `json:"status"`
	Error  string      `json:"error,omitempty"`
}

func (*TaskFailedData) EventType() Type { return TaskFailed }

// StrategySelectedData accompanies StrategySelected.
type StrategySelectedData struct {
	Strategy string   `json:"strategy"`
	Reason   string   `json:"reason"`
	Steps    []string `json:"steps,omitempty"`
}

func (*StrategySelectedData) EventType() Type { return StrategySelected }

// AgentCreatedData accompanies AgentCreated.
type AgentCreatedData struct {
	Role      string `json:"role"`
	Model     string `json:"model"`
	TaskID    string `json:"taskId"`
	SessionID string `json:"sessionId"`
}

func (*AgentCreatedData) EventType() Type { return AgentCreated }

// AgentStateData accompanies agent lifecycle transitions.
type AgentStateData struct {
	Role    string        `json:"role,omitempty"`
	Status  task.Status   `json:"status"`
	Model   string        `json:"model,omitempty"`
	Action  string        `json:"action,omitempty"`
	Tokens  int64         `json:"tokens,omitempty"`
	CostUSD float64       `json:"costUsd,omitempty"`
	Latency time.Duration `json:"latency,omitempty"`
	Error   string        `json:"error,omitempty"`
	Message string        `json:"message,omitempty"`
}

func (*AgentStateData) EventType() Type { return AgentUpdated }

// AgentStartedData accompanies AgentStarted.
type AgentStartedData AgentStateData

func (*AgentStartedData) EventType() Type { return AgentStarted }

// AgentPausedData accompanies AgentPaused.
type AgentPausedData AgentStateData

func (*AgentPausedData) EventType() Type { return AgentPaused }

// AgentResumedData accompanies AgentResumed.
type AgentResumedData AgentStateData

func (*AgentResumedData) EventType() Type { return AgentResumed }

// AgentCompletedData accompanies AgentCompleted.
type AgentCompletedData AgentStateData

func (*AgentCompletedData) EventType() Type { return AgentCompleted }

// AgentFailedData accompanies AgentFailed.
type AgentFailedData AgentStateData

func (*AgentFailedData) EventType() Type { return AgentFailed }

// AgentCancelledData accompanies AgentCancelled.
type AgentCancelledData AgentStateData

func (*AgentCancelledData) EventType() Type { return AgentCancelled }

// AgentTranscriptData carries a transcript update for an agent (used for
// durable resumability and session replay).
type AgentTranscriptData struct {
	Messages int `json:"messages"`
}

func (*AgentTranscriptData) EventType() Type { return AgentTranscript }

// ModelRequestedData accompanies ModelRequested.
type ModelRequestedData struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	TaskID   string `json:"taskId,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	Stream   bool   `json:"stream"`
	// Reason explains the selection (config capability, explicit ref, or
	// performance-memory override).
	Reason string `json:"reason,omitempty"`
}

func (*ModelRequestedData) EventType() Type { return ModelRequested }

// ModelDeltaData accompanies ModelDelta: one piece of a reply as it arrives
// from a streamed call. Text is the new piece only; Chars is how much of the
// reply has arrived so far, which is what a live line shows — a stream can
// send a single character per event.
type ModelDeltaData struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	TaskID   string `json:"taskId,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	Text     string `json:"text"`
	Chars    int64  `json:"chars"`
}

func (*ModelDeltaData) EventType() Type { return ModelDelta }

// ModelRespondedData accompanies ModelResponded.
type ModelRespondedData struct {
	Provider string `json:"provider,omitempty"`
	// Model is the ref that was requested, which may be a routing alias.
	Model string `json:"model"`
	// ResolvedModel is the model the gateway actually used. For a direct ref
	// the two are the same; for an alias like "auto/best-coding" this is the
	// only place the real model appears, and it is what a reader wants to see.
	// Empty when the gateway did not say.
	ResolvedModel string `json:"resolvedModel,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	AgentID       string `json:"agentId,omitempty"`
	// Strategy is the routing strategy the gateway applied, from
	// X-OmniRoute-Decision (`strategy=auto`). Empty when it named none.
	Strategy string `json:"strategy,omitempty"`
	// Attempts is how many upstream attempts the gateway needed, from
	// X-OmniRoute-Fallback-Attempts. Zero means it did not say.
	Attempts  int   `json:"attempts,omitempty"`
	TokensIn  int64 `json:"tokensIn"`
	TokensOut int64 `json:"tokensOut"`
	// CachedIn is the part of TokensIn the provider served from its prompt
	// cache. Reported, never estimated: a provider that does not say leaves
	// this zero, and zero means "not reported" rather than "measured miss" —
	// so no surface may render it as a 0% hit rate.
	CachedIn int64         `json:"cachedIn,omitempty"`
	CostUSD  float64       `json:"costUsd"`
	Latency  time.Duration `json:"latency"`
}

func (*ModelRespondedData) EventType() Type { return ModelResponded }

// ModelFailedData accompanies ModelFailed.
type ModelFailedData struct {
	Model    string `json:"model"`
	TaskID   string `json:"taskId,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	Error    string `json:"error"`
	Attempts int    `json:"attempts"`
}

func (*ModelFailedData) EventType() Type { return ModelFailed }

// ToolRequestedData accompanies ToolRequested (before policy evaluation).
type ToolRequestedData struct {
	Tool    string `json:"tool"`
	Input   string `json:"input,omitempty"` // truncated for logs
	Risk    string `json:"risk"`
	AgentID string `json:"agentId,omitempty"`
	// Path and Command are the two arguments a reader acts on, carried as the
	// strings the tool was actually given. A client that searched Input for
	// them was reading a truncated rendering of JSON and could come back empty
	// on a call that named a file perfectly well.
	Path    string `json:"path,omitempty"`
	Command string `json:"command,omitempty"`
}

func (*ToolRequestedData) EventType() Type { return ToolRequested }

// ToolStartedData accompanies ToolStarted.
type ToolStartedData struct {
	Tool    string `json:"tool"`
	AgentID string `json:"agentId,omitempty"`
}

func (*ToolStartedData) EventType() Type { return ToolStarted }

// ToolFinishedData accompanies ToolCompleted and ToolFailed.
type ToolFinishedData struct {
	Tool     string        `json:"tool"`
	AgentID  string        `json:"agentId,omitempty"`
	Status   string        `json:"status"` // "completed" | "failed" | "denied" | "cancelled"
	Duration time.Duration `json:"duration"`
	Error    string        `json:"error,omitempty"`
	// Output is the tool's result, capped. A browser cannot read the
	// terminal's scrollback, and OutputLen alone told a client that something
	// came back without showing any of it — the one thing a transcript is for.
	Output string `json:"output,omitempty"`
	// OutputLen is the full length before the cap.
	OutputLen int `json:"outputLen"`
}

func (*ToolFinishedData) EventType() Type { return ToolCompleted }

// ToolFailedData accompanies ToolFailed.
type ToolFailedData ToolFinishedData

func (*ToolFailedData) EventType() Type { return ToolFailed }

// ObservationCreatedData accompanies ObservationCreated (tool result fed
// back into the agent loop).
type ObservationCreatedData struct {
	Tool      string `json:"tool"`
	AgentID   string `json:"agentId,omitempty"`
	Summary   string `json:"summary"`
	OutputLen int    `json:"outputLen"`
}

func (*ObservationCreatedData) EventType() Type { return ObservationCreated }

// ContextData accompanies ContextUpdated and ContextCondensed.
type ContextData struct {
	TokensBefore int64  `json:"tokensBefore"`
	TokensAfter  int64  `json:"tokensAfter"`
	Reason       string `json:"reason,omitempty"`
}

func (*ContextData) EventType() Type { return ContextUpdated }

// ContextCondensedData accompanies ContextCondensed.
type ContextCondensedData ContextData

func (*ContextCondensedData) EventType() Type { return ContextCondensed }

// EvaluationData accompanies EvaluationStarted and EvaluationCompleted.
type EvaluationData struct {
	Evaluator string `json:"evaluator"`
	Outcome   string `json:"outcome"` // PASS | FAIL | PASS_WITH_WARNINGS | NEEDS_REVIEW
	Detail    string `json:"detail,omitempty"`
	TaskID    string `json:"taskId,omitempty"`
}

func (*EvaluationData) EventType() Type { return EvaluationStarted }

// EvaluationCompletedData accompanies EvaluationCompleted.
type EvaluationCompletedData EvaluationData

func (*EvaluationCompletedData) EventType() Type { return EvaluationComplete }

// RepairData accompanies RepairStarted and RepairCompleted.
type RepairData struct {
	Attempt  int      `json:"attempt"`
	Strategy string   `json:"strategy"`
	Reason   string   `json:"reason"`
	Changed  []string `json:"changed,omitempty"` // variables altered
}

func (*RepairData) EventType() Type { return RepairStarted }

// RepairCompletedData accompanies RepairCompleted.
type RepairCompletedData RepairData

func (*RepairCompletedData) EventType() Type { return RepairCompleted }

// ApprovalData accompanies ApprovalRequested/Granted/Denied.
type ApprovalData struct {
	// What the action would do, so a client can show it rather than a tool
	// name: the exact command, the path an edit targets, and — for an edit —
	// the content it would write and the content it would replace (both
	// capped). A person deciding whether to allow a write needs the change,
	// not the name of the tool that would make it.
	Command string `json:"command,omitempty"`
	Path    string `json:"path,omitempty"`
	Content string `json:"content,omitempty"`
	Before  string `json:"before,omitempty"`
	// ID addresses one pending approval. A client that sees the request on the
	// event stream needs something to answer with; without it the only
	// possible reply is "approve whatever is currently waiting", which is a
	// race as soon as two agents ask at once.
	ID        string `json:"id,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Action    string `json:"action,omitempty"`
	Risk      string `json:"risk,omitempty"`
	Requester string `json:"requester,omitempty"` // agent or "user"
	Reason    string `json:"reason,omitempty"`
	Decision  string `json:"decision,omitempty"` // granted | denied
}

func (*ApprovalData) EventType() Type { return ApprovalRequested }

// ApprovalGrantedData accompanies ApprovalGranted.
type ApprovalGrantedData ApprovalData

func (*ApprovalGrantedData) EventType() Type { return ApprovalGranted }

// ApprovalDeniedData accompanies ApprovalDenied.
type ApprovalDeniedData ApprovalData

func (*ApprovalDeniedData) EventType() Type { return ApprovalDenied }

// BudgetExceededData accompanies BudgetExceeded.
type BudgetExceededData struct {
	Dimension string `json:"dimension"`
	TaskID    string `json:"taskId,omitempty"`
}

func (*BudgetExceededData) EventType() Type { return BudgetExceeded }

// CheckpointSavedData accompanies CheckpointSaved.
type CheckpointSavedData struct {
	TaskID  string `json:"taskId,omitempty"`
	AgentID string `json:"agentId,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func (*CheckpointSavedData) EventType() Type { return CheckpointSaved }

// LogMessageData accompanies LogMessage — free-form structured log lines
// that are also observable as events.
type LogMessageData struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

func (*LogMessageData) EventType() Type { return LogMessage }

// ProviderLostData is published when a tool provider goes away mid-session
// and its tools are removed from the registry. The agent loop keeps running:
// losing a provider narrows what is possible, it does not fail the task.
type ProviderLostData struct {
	Provider string   `json:"provider"`
	Reason   string   `json:"reason"`
	Tools    []string `json:"tools,omitempty"`
}

func (*ProviderLostData) EventType() Type { return ProviderLost }
