// Package tui implements the OmniHarness cockpit: a single-screen chat
// interface with overlay dialogs, inspired by OpenCode's TUI design.
package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/combo"
	"omniharness/internal/config"
	"omniharness/internal/event"
	"omniharness/internal/fault"
	"omniharness/internal/gateway"
	"omniharness/internal/policy"
	"omniharness/internal/runtime"
	"omniharness/internal/session"
	"omniharness/internal/task"
	"omniharness/internal/telemetry"
	"omniharness/internal/text"
	"omniharness/internal/version"
)

// Overlay identifies what dialog is open on top of the chat.
type Overlay int

const (
	OverlayNone Overlay = iota
	OverlayModelPicker
	OverlaySessions
	OverlayHelp
	OverlayKeyInput
	OverlayEndpointInput
	OverlayBoot
	OverlayCapabilities
)

// agentRow is a live snapshot of one agent.
type agentRow struct {
	ID     string
	Role   string
	Model  string
	State  string
	Action string
	Tokens int64
	Cost   float64
}

// eventLine is a rendered event for the stream.
type eventLine struct {
	Time string
	Type string
	Text string
}

// chatKind identifies a conversation bubble.
type chatKind int

const (
	chatUser chatKind = iota
	chatHarness
	chatRoute
	chatResult
	chatError
	chatTool
)

// toolRow is one tool call in the transcript: the call as a person reads it
// and the result that hangs below it.
type toolRow struct {
	Tool   string // raw tool name from the event
	Label  string // display form, e.g. "Bash(npm test)"
	Output string
	Status string // "", "completed" or "failed"
	Err    string
}

// chatLine is one bubble in the chat thread.
type chatLine struct {
	Kind chatKind
	Text string
	Time string
	// Working marks a route line that is the live spinner row rather than
	// the past-tense summary it becomes when the turn ends.
	Working bool
	Tool    *toolRow
}

// modelStat aggregates one model's usage in the current session.
type modelStat struct {
	ID        string
	Calls     int
	TokensIn  int64
	TokensOut int64
	Cost      float64
	Failures  int
	LastState string
	Reason    string
}

// usageMsg carries the gateway headroom line, or nothing when it reported
// no quota.
type usageMsg struct{ Line string }

// combosMsg carries the fetched account combos and catalog. The two errors
// are kept apart: one group can be missing while the other answers, and the
// picker must not offer a group the gateway did not give.
type combosMsg struct {
	AccountCombos []accountCombo
	Catalog       []string
	Err           error
	CatalogErr    error
}

// providerInfo describes a connected provider.
type providerInfo struct {
	ID     string
	Name   string
	Status string
}

// accountCombo is a user-configured combo from OmniRoute.
type accountCombo struct {
	Name     string
	Strategy string
	Models   []string
	Default  bool
}

// approvalReq is a pending human approval.
type approvalReq struct {
	Tool   string
	Risk   string
	Reason string
	Reply  chan bool
}

// taskDoneMsg carries the finished task.
type taskDoneMsg struct {
	Task *task.Task
	Err  error
}

// eventMsg carries a runtime event into the TUI.
type eventMsg struct{ E event.Event }

// approvalMsg asks the user to approve an action.
type approvalMsg struct{ Req *approvalReq }

// approvalAnswerMsg is the user's answer.
type approvalAnswerMsg struct {
	Req   *approvalReq
	Grant bool
}

// tickMsg is a periodic refresh pulse.
type tickMsg time.Time

// sessionsMsg carries the session list.
type sessionsMsg struct{ Sessions []*session.Session }

// taskStartedMsg fires when a task begins running.
type taskStartedMsg struct {
	SessionID string
	TaskID    string
}

// bootMsg is a boot sequence step.
type bootMsg struct {
	phase int
	msg   string
}

// bootCompleteMsg signals boot is done.
type bootCompleteMsg struct{}

// Model is the TUI state.
type Model struct {
	cfg           config.Config
	configPath    string
	rt            *runtime.Runtime
	program       *tea.Program
	width, height int

	// mode is the working mode for the next task: plan, build, research or
	// crazy. It is switched with Ctrl+E or /mode <name>.
	mode task.Mode

	// Live task state.
	sessionID      string
	taskID         string
	status         task.Status
	strategy       string
	strategyReason string
	steps          []string
	prompt         string
	agents         []agentRow
	events         []eventLine
	metrics        telemetry.SessionMetrics
	repairs        int
	conversation   []chatLine
	frame          int
	// turnStart is when the current prompt was sent, used for the route
	// line's time when the gateway did not report a latency.
	turnStart time.Time
	// turnRouteIdx is the index in conversation of this turn's single route
	// line, or -1 when there is none yet. The same row is the live spinner
	// while working and the past-tense summary when the turn ends.
	turnRouteIdx int
	// turnAnswerIdx is the 1-based index in conversation of this turn's answer,
	// or 0 when there is none yet. The completion event and the finished task
	// both carry the answer; this keeps the second copy from being appended.
	turnAnswerIdx int
	// work is the spinner word and its past-tense partner for this turn. It
	// is picked at random once per turn, so ticks only animate the glyph and
	// clock.
	work workWord
	// turnTokensIn and turnTokensOut are the measured tokens for this turn,
	// shown on the working row once a call has been measured and on the
	// final summary line.
	turnTokensIn  int64
	turnTokensOut int64
	// toolsExpanded shows every output line of collapsed tool results. Ctrl+O
	// toggles it when there is something collapsed, otherwise it opens the
	// model picker.
	toolsExpanded bool
	// Slash command menu: open while the prompt starts with / and the filter
	// has no spaces. slashSel is the highlighted entry.
	slashOpen       bool
	slashSel        int
	slashFilterLast string
	// liveWorking is true while a model call for this turn is in flight: the
	// route line shows a working marker until the reply lands.
	liveWorking bool
	// liveProvider is the provider named by the streamed reply as it arrives.
	liveProvider string
	// previewText is the model's reply as it arrives from a streamed call,
	// shown while the call is still open. previewModel names who is writing.
	previewText  string
	previewModel string

	// Model picker: one list built from local presets, the account's combos
	// and the gateway catalog, filtered by what is typed.
	pickerSel    int
	pickerFilter string
	// pickedID is the id chosen on Enter. Setup reads it directly instead of
	// inferring the choice from the current config, which can be stale.
	pickedID string
	// catalog is what /v1/models listed. combosErr and catalogErr mean the
	// gateway did not answer for that group, so it contributes no entries.
	catalog        []string
	combosErr      bool
	catalogErr     bool
	catalogMatches int
	catalogShown   int

	// Connected providers and user's combos.
	providers     []providerInfo
	accountCombos []accountCombo

	// Per-model usage.
	modelStats  []modelStat
	modelStatID map[string]int
	lastModel   string
	// The route the gateway named for the last reply: who answered, the
	// strategy it applied and whether it fell back. Shown in the footer.
	lastProvider string
	lastStrategy string
	lastAttempts int

	// quotaLine is the gateway headroom line, when it reported one.
	quotaLine string

	// Control.
	running      bool
	cancel       context.CancelFunc
	approval     *approvalReq
	input        textinput.Model
	inputFocused bool
	selected     int

	// lostProviders names tool providers that went away during the session,
	// so the capabilities view can say why something is missing rather than
	// simply not listing it.
	lostProviders []string

	// Overlay state.
	overlay       Overlay
	keyInput      bool
	endpointInput bool

	// Sessions view.
	sessions []*session.Session

	// Boot sequence.
	bootPhase int
	bootMsgs  []string
	bootDone  bool

	// Style.
	styles Styles
}

// Styles holds the visual language.
type Styles struct {
	base   lipgloss.Style
	muted  lipgloss.Style
	subtle lipgloss.Style
	accent lipgloss.Style
	ok     lipgloss.Style
	err    lipgloss.Style
	warn   lipgloss.Style
	rule   lipgloss.Style
	border lipgloss.Style
	footer lipgloss.Style
	title  lipgloss.Style
	// Chat bubbles: the user's has a tint; the assistant's is a clean box.
	userBubble      lipgloss.Style
	assistantBubble lipgloss.Style
	userBorder      lipgloss.Style
	assistantBorder lipgloss.Style
	// Markdown runs inside the assistant bubble.
	bold       lipgloss.Style
	italic     lipgloss.Style
	inlineCode lipgloss.Style
	heading    lipgloss.Style
	bullet     lipgloss.Style
	palette    palette
}

// New builds the TUI model.
func New(cfg config.Config, rt *runtime.Runtime, configPath string) *Model {
	styles := makeStyles(cfg.TUI.Color)
	in := textinput.New()
	in.Placeholder = "describe a task…"
	in.Prompt = "❯ "
	in.PromptStyle = styles.accent
	in.PlaceholderStyle = styles.muted
	in.CharLimit = 1000

	return &Model{
		cfg:          cfg,
		configPath:   configPath,
		rt:           rt,
		overlay:      OverlayBoot,
		input:        in,
		inputFocused: false,
		status:       task.StatusPending,
		mode:         task.ModeBuild,
		styles:       styles,
		modelStatID:  map[string]int{},
		turnRouteIdx: -1,
	}
}

func makeStyles(color bool) Styles {
	light, truecolor := detectTerminalTheme()
	return makeStylesFor(light, truecolor, color)
}

// makeStylesFor builds the styles for an explicit theme, so tests can check
// both truecolor variants and the 16-colour fallback without touching the
// environment.
func makeStylesFor(light, truecolor, color bool) Styles {
	p := themePalette(light, truecolor)
	if !color {
		return Styles{
			base:            lipgloss.NewStyle(),
			muted:           lipgloss.NewStyle().Faint(true),
			subtle:          lipgloss.NewStyle().Faint(true),
			accent:          lipgloss.NewStyle().Bold(true),
			ok:              lipgloss.NewStyle().Bold(true),
			err:             lipgloss.NewStyle().Bold(true),
			warn:            lipgloss.NewStyle().Bold(true),
			rule:            lipgloss.NewStyle().Faint(true),
			border:          lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1),
			footer:          lipgloss.NewStyle().Faint(true).Padding(0, 1),
			title:           lipgloss.NewStyle().Bold(true),
			userBubble:      lipgloss.NewStyle(),
			assistantBubble: lipgloss.NewStyle(),
			userBorder:      lipgloss.NewStyle().Bold(true),
			assistantBorder: lipgloss.NewStyle().Faint(true),
			bold:            lipgloss.NewStyle().Bold(true),
			italic:          lipgloss.NewStyle().Italic(true),
			inlineCode:      lipgloss.NewStyle().Bold(true),
			heading:         lipgloss.NewStyle().Bold(true),
			bullet:          lipgloss.NewStyle().Bold(true),
			palette:         p,
		}
	}
	c := func(v string) lipgloss.Color { return lipgloss.Color(v) }
	return Styles{
		base:            lipgloss.NewStyle(),
		muted:           lipgloss.NewStyle().Foreground(c(p.dim)),
		subtle:          lipgloss.NewStyle().Foreground(c(p.subtle)),
		accent:          lipgloss.NewStyle().Bold(true).Foreground(c(p.accent)),
		ok:              lipgloss.NewStyle().Foreground(c(p.success)),
		err:             lipgloss.NewStyle().Bold(true).Foreground(c(p.err)),
		warn:            lipgloss.NewStyle().Bold(true).Foreground(c(p.warning)),
		rule:            lipgloss.NewStyle().Foreground(c(p.rule)),
		border:          lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(c(p.subtle)).Padding(0, 1),
		footer:          lipgloss.NewStyle().Foreground(c(p.dim)).Padding(0, 1),
		title:           lipgloss.NewStyle().Bold(true),
		userBubble:      lipgloss.NewStyle().Background(c(p.userBg)).Foreground(c(p.userFg)),
		assistantBubble: lipgloss.NewStyle(),
		userBorder:      lipgloss.NewStyle().Background(c(p.userBg)).Foreground(c(p.accent)).Bold(true),
		assistantBorder: lipgloss.NewStyle().Foreground(c(p.subtle)),
		bold:            lipgloss.NewStyle().Bold(true),
		italic:          lipgloss.NewStyle().Italic(true),
		inlineCode:      lipgloss.NewStyle().Bold(true).Foreground(c(p.accent)),
		heading:         lipgloss.NewStyle().Bold(true).Foreground(c(p.accent)),
		bullet:          lipgloss.NewStyle().Bold(true).Foreground(c(p.accent)),
		palette:         p,
	}
}

// Init starts the TUI.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.tick(), m.startBoot())
}

// startBoot kicks off the boot sequence.
func (m *Model) startBoot() tea.Cmd {
	return func() tea.Msg {
		return bootMsg{phase: 0, msg: "initializing omniharness v" + version.Version}
	}
}

func (m *Model) refreshInterval() time.Duration {
	ms := m.cfg.TUI.RefreshMS
	if ms <= 0 {
		ms = 120
	}
	if ms < 30 {
		ms = 30
	}
	return time.Duration(ms) * time.Millisecond
}

func (m *Model) tick() tea.Cmd {
	return tea.Tick(m.refreshInterval(), func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update handles messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case bootMsg:
		if m.bootDone || m.overlay != OverlayBoot {
			return m, nil
		}
		m.bootPhase = msg.phase
		m.bootMsgs = append(m.bootMsgs, msg.msg)
		switch msg.phase {
		case 0:
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				err := m.rt.Gateway.Ping(ctx)
				if err != nil {
					return bootMsg{phase: 1, msg: "! gateway unreachable at " + m.cfg.OmniRoute.Endpoint}
				}
				return bootMsg{phase: 1, msg: "connected to " + m.cfg.OmniRoute.Endpoint}
			}
		case 1:
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				diag := m.rt.Gateway.Diagnose(ctx)
				if m.cfg.OmniRoute.APIKey != "" {
					if diag.State == gateway.AuthRejected {
						return bootMsg{phase: 2, msg: "! API key rejected — press Ctrl+K to replace it"}
					}
					return bootMsg{phase: 2, msg: "authenticated (key_" + last4(m.cfg.OmniRoute.APIKey) + ")"}
				}
				switch diag.State {
				case gateway.AuthNotRequired:
					return bootMsg{phase: 2, msg: "anonymous mode (no API key needed)"}
				default:
					return bootMsg{phase: 2, msg: "! no API key — press Ctrl+K to set one"}
				}
			}
		case 2:
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				var providers []providerInfo
				if conns, err := m.rt.Gateway.ListProviders(ctx); err == nil {
					for _, c := range conns {
						providers = append(providers, providerInfo{ID: c.ID, Name: c.Name, Status: c.Status})
					}
				}
				var accountCombos []accountCombo
				combos, comboErr := m.rt.Gateway.ListCombos(ctx)
				if comboErr != nil {
					combos = nil
				}
				for _, gc := range combos {
					var models []string
					for _, md := range gc.Models {
						if md.Model != "" {
							models = append(models, md.Model)
						}
					}
					accountCombos = append(accountCombos, accountCombo{Name: gc.Name, Strategy: gc.Strategy, Models: models, Default: gc.IsDefault})
				}
				m.providers = providers
				m.accountCombos = accountCombos
				m.combosErr = comboErr != nil
				// The catalog is its own request: an older gateway can answer
				// one and not the other.
				if ids, err := m.rt.Gateway.ListCatalog(ctx); err == nil {
					m.catalog, m.catalogErr = ids, false
				} else {
					m.catalog, m.catalogErr = nil, true
				}
				count := len(accountCombos)
				if count > 0 {
					return bootMsg{phase: 3, msg: fmt.Sprintf("loaded %d account combos, %d providers", count, len(providers))}
				}
				if comboErr != nil {
					return bootMsg{phase: 3, msg: "! could not load account combos — check API key and endpoint"}
				}
				return bootMsg{phase: 3, msg: fmt.Sprintf("%d providers connected", len(providers))}
			}
		case 3:
			return m, func() tea.Msg {
				return bootCompleteMsg{}
			}
		}
		return m, nil

	case bootCompleteMsg:
		m.bootDone = true
		m.overlay = OverlayNone
		m.inputFocused = true
		return m, tea.Batch(m.input.Focus(), m.loadQuota())

	case usageMsg:
		m.quotaLine = msg.Line
		return m, nil

	case tickMsg:
		m.frame++
		if m.liveWorking {
			m.setTurnRoute(m.workingLine(), true)
		}
		if m.sessionID != "" {
			if mm, err := telemetry.ForSession(m.rt.Store, m.sessionID); err == nil {
				m.metrics = mm
			}
		}
		return m, m.tick()

	case eventMsg:
		m.applyEvent(msg.E)
		return m, nil

	case combosMsg:
		// A failed fetch empties its group rather than leaving the previous
		// answer in place: the picker must never save an id that came from a
		// gateway that is no longer answering.
		if msg.Err != nil {
			m.accountCombos = nil
			m.combosErr = true
		} else {
			m.accountCombos = msg.AccountCombos
			m.combosErr = false
		}
		if msg.CatalogErr != nil {
			m.catalog = nil
			m.catalogErr = true
		} else if len(msg.Catalog) > 0 {
			m.catalog = msg.Catalog
			m.catalogErr = false
		}
		if m.pickerSel >= len(m.filteredEntries()) {
			m.pickerSel = 0
		}
		return m, nil

	case approvalMsg:
		m.approval = msg.Req
		return m, nil

	case approvalAnswerMsg:
		if m.approval != nil && m.approval == msg.Req {
			m.approval.Reply <- msg.Grant
			m.approval = nil
		}
		return m, nil

	case taskStartedMsg:
		m.running = true
		m.sessionID = msg.SessionID
		m.taskID = msg.TaskID
		m.status = task.StatusRunning
		m.agents = nil
		m.events = nil
		m.strategy = ""
		m.strategyReason = ""
		m.steps = nil
		m.repairs = 0
		m.lastModel = ""
		m.modelStats = nil
		m.modelStatID = map[string]int{}
		m.turnStart = time.Now()
		m.turnRouteIdx = -1
		m.turnAnswerIdx = 0
		m.turnTokensIn = 0
		m.turnTokensOut = 0
		m.liveWorking = false
		m.liveProvider = ""
		return m, nil

	case taskDoneMsg:
		m.running = false
		m.cancel = nil
		if msg.Task != nil {
			m.status = msg.Task.Status
			if msg.Task.Result != nil {
				m.addAnswer(resultText(msg.Task))
			}
		} else if msg.Err != nil {
			m.status = task.StatusFailed
			m.chat(chatError, msg.Err.Error())
		}
		m.stopWorking()
		m.refreshSessions()
		return m, nil

	case sessionsMsg:
		m.sessions = msg.Sessions
		return m, nil

	default:
		return m, nil
	}
}

// handleKey routes keys by context.
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Boot screen: any key skips to home.
	if m.overlay == OverlayBoot && !m.bootDone {
		return m, nil
	}
	if m.overlay == OverlayBoot && m.bootDone {
		m.overlay = OverlayNone
		m.inputFocused = true
		return m, m.input.Focus()
	}

	// Approval modal.
	if m.approval != nil {
		switch msg.String() {
		case "y", "Y":
			return m, func() tea.Msg { return approvalAnswerMsg{Req: m.approval, Grant: true} }
		case "n", "N", "esc", "ctrl+c":
			return m, func() tea.Msg { return approvalAnswerMsg{Req: m.approval, Grant: false} }
		}
		return m, nil
	}

	// Overlay navigation.
	if m.overlay != OverlayNone && m.overlay != OverlayBoot {
		return m.handleOverlayKey(msg)
	}

	// Global shortcuts work with the prompt focused too: that is the home
	// screen's state, and a shortcut that only works after Esc is not a
	// shortcut anyone finds.
	switch msg.String() {
	case "ctrl+o", "ctrl+O":
		// Expand collapsed tool output first: there is something on screen
		// waiting for the key. With nothing collapsed it picks a model.
		if m.hasCollapsibleTools() {
			m.toolsExpanded = !m.toolsExpanded
			return m, nil
		}
		return m, m.openPicker()
	case "ctrl+a", "ctrl+A":
		m.overlay = OverlaySessions
		m.refreshSessions()
		return m, nil
	case "ctrl+k", "ctrl+K":
		m.closeSlash()
		m.keyInput = true
		m.endpointInput = false
		m.input.SetValue("")
		m.input.Placeholder = "paste your OmniRoute API key (sk-…)"
		m.inputFocused = true
		return m, m.input.Focus()
	case "ctrl+e", "ctrl+E":
		m.cycleMode()
		return m, m.input.Focus()
	case "ctrl+t", "ctrl+T":
		// Diagnostics, not front-line: what this run can actually do, by
		// capability rather than by tool name. Kept behind a key so the main
		// view stays task/plan/action and does not become a dashboard.
		m.overlay = OverlayCapabilities
		return m, nil
	case "?", "ctrl+/":
		// On an empty prompt, ? opens help. Once something is typed, ? is a
		// normal character in the question being typed.
		if !m.inputFocused || strings.TrimSpace(m.input.Value()) == "" {
			m.overlay = OverlayHelp
			return m, nil
		}
	}

	// Input mode.
	if m.inputFocused {
		switch msg.String() {
		case "enter":
			if m.slashOpen && !m.keyInput && !m.endpointInput {
				cmd := strings.TrimSpace(m.input.Value())
				entries := m.slashEntries()
				if len(entries) > 0 && m.slashSel >= 0 && m.slashSel < len(entries) {
					cmd = entries[m.slashSel].Name
				}
				m.input.SetValue("")
				m.closeSlash()
				m.inputFocused = false
				return m, m.handleCommand(cmd)
			}
			val := strings.TrimSpace(m.input.Value())
			if val == "" {
				return m, nil
			}
			m.input.SetValue("")
			m.inputFocused = false
			if m.keyInput {
				return m, m.applyKey(val)
			}
			if m.endpointInput {
				return m, m.applyEndpoint(val)
			}
			if strings.HasPrefix(val, "/") {
				return m, m.handleCommand(val)
			}
			return m, m.startTask(val)
		case "esc":
			if m.slashOpen {
				m.input.SetValue("")
				m.closeSlash()
				return m, nil
			}
			m.inputFocused = false
			m.keyInput = false
			m.endpointInput = false
			m.input.Placeholder = "describe a task…"
			return m, nil
		case "up", "ctrl+p":
			if m.slashOpen && m.slashSel > 0 {
				m.slashSel--
				return m, nil
			}
			if m.slashOpen {
				return m, nil
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		case "down", "ctrl+n":
			if m.slashOpen {
				if n := len(m.slashEntries()); m.slashSel < n-1 {
					m.slashSel++
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		default:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			m.syncSlash()
			return m, cmd
		}
	}

	// Shortcuts that apply when the prompt does not have focus. Typing q, i
	// or c in the prompt is text, not a command.
	switch msg.String() {
	case "ctrl+c", "q":
		if m.running {
			m.cancelTask()
			return m, nil
		}
		return m, tea.Quit
	case "i":
		m.inputFocused = true
		return m, m.input.Focus()
	case "c":
		m.cancelTask()
		return m, nil
	case "enter":
		m.inputFocused = true
		return m, m.input.Focus()
	}
	return m, nil
}

// handleOverlayKey handles keys when an overlay is open.
func (m *Model) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.overlay {
	case OverlayModelPicker:
		return m.handleModelPickerKey(msg)
	case OverlaySessions:
		return m.handleSessionsKey(msg)
	case OverlayHelp:
		if msg.String() == "esc" || msg.String() == "?" {
			m.overlay = OverlayNone
		}
		return m, nil
	}
	return m, nil
}

// loadQuota reads the gateway quota once, for the footer. A gateway that
// reports none leaves the footer without the line: nothing is invented.
func (m *Model) loadQuota() tea.Cmd {
	rt := m.rt
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		providers, err := rt.Gateway.ListProviders(ctx)
		if err != nil || len(providers) == 0 {
			return usageMsg{}
		}
		rows := gateway.ScanUsage(ctx, rt.Gateway, providers, 2*time.Second, 16)
		limits, _ := rt.Gateway.KeyLimits(ctx)
		return usageMsg{Line: gateway.HeadroomAcross(rows, limits)}
	}
}

func (m *Model) loadAccountCombos() tea.Cmd {
	rt := m.rt
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		var msg combosMsg
		combos, err := rt.Gateway.ListCombos(ctx)
		if err != nil {
			msg.Err = err
		} else {
			accountCombos := make([]accountCombo, 0, len(combos))
			for _, combo := range combos {
				models := make([]string, 0, len(combo.Models))
				for _, model := range combo.Models {
					if model.Model != "" {
						models = append(models, model.Model)
					}
				}
				accountCombos = append(accountCombos, accountCombo{Name: combo.Name, Strategy: combo.Strategy, Models: models, Default: combo.IsDefault})
			}
			msg.AccountCombos = accountCombos
		}
		if ids, err := rt.Gateway.ListCatalog(ctx); err == nil {
			msg.Catalog = ids
		} else {
			msg.CatalogErr = err
		}
		return msg
	}
}

// handleSessionsKey handles the sessions overlay.
func (m *Model) handleSessionsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.overlay = OverlayNone
		return m, nil
	case "up", "k":
		if m.selected > 0 {
			m.selected--
		}
		return m, nil
	case "down", "j":
		if m.selected < len(m.sessions)-1 {
			m.selected++
		}
		return m, nil
	case "enter":
		m.overlay = OverlayNone
		return m, m.resumeSession()
	}
	return m, nil
}

// handleMouse processes mouse events.
func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.MouseLeft:
		// The prompt box sits in the last five rows, above the status bar.
		if msg.Y >= m.height-5 {
			m.inputFocused = true
			return m, m.input.Focus()
		}
	case tea.MouseWheelUp:
		if m.overlay == OverlayModelPicker && m.pickerSel > 0 {
			m.pickerSel--
		}
	case tea.MouseWheelDown:
		if m.overlay == OverlayModelPicker {
			if n := len(m.filteredEntries()); m.pickerSel < n-1 {
				m.pickerSel++
			}
		}
	}
	return m, nil
}

func (m *Model) startTask(prompt string) tea.Cmd {
	if m.running {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running = true
	m.status = task.StatusRunning
	mode := m.currentMode()
	rt := m.rt
	return func() tea.Msg {
		ss, err := rt.NewSession("", truncate(prompt, 60))
		if err != nil {
			return taskDoneMsg{Err: err}
		}
		tsk, err := rt.RunTask(ctx, ss.ID, prompt, runtime.RunOptions{Mode: mode})
		return taskDoneMsg{Task: tsk, Err: err}
	}
}

func (m *Model) cancelTask() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// applyCombo saves a choice that came from the picker. Its id is trusted: an
// account combo is whatever the gateway named it ("free-stack" has no slash
// and is still valid), while a hand-typed `/model` id is checked before it
// gets here.
func (m *Model) applyCombo(id string) tea.Cmd {
	if id == "" {
		return m.noteError(fmt.Errorf("empty model combo"))
	}
	m.cfg.Models.Default = id
	m.pickerSel = 0
	m.input.Placeholder = "describe a task…"
	m.chat(chatHarness, "model set: "+id+" — "+combo.Describe(id))
	if m.configPath != "" {
		// The same writer `stack set` uses, so the picker and the command
		// cannot save different files for the same choice.
		if err := config.SetDefaultModel(m.configPath, id); err != nil {
			return m.noteError(err)
		}
	}
	return nil
}

func (m *Model) applyKey(key string) tea.Cmd {
	m.keyInput = false
	m.input.SetValue("")
	m.input.Placeholder = "describe a task…"
	if key == "" {
		return m.noteError(fmt.Errorf("no API key provided"))
	}
	m.cfg.OmniRoute.APIKey = key
	if m.rt != nil && m.rt.Gateway != nil {
		m.rt.Gateway.SetAPIKey(key)
	}
	if m.configPath != "" {
		if err := m.cfg.Save(m.configPath); err != nil {
			return m.noteError(fmt.Errorf("saved key but failed to persist: %w", err))
		}
	}
	m.chat(chatHarness, "API key set (key_"+last4(key)+") — saved to config")
	return nil
}

func (m *Model) applyEndpoint(url string) tea.Cmd {
	m.endpointInput = false
	m.input.SetValue("")
	m.input.Placeholder = "describe a task…"
	if url == "" {
		return m.noteError(fmt.Errorf("no endpoint provided"))
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return m.noteError(fmt.Errorf("endpoint must start with http:// or https://"))
	}
	m.cfg.OmniRoute.Endpoint = strings.TrimSuffix(url, "/")
	if m.configPath != "" {
		if err := m.cfg.Save(m.configPath); err != nil {
			return m.noteError(fmt.Errorf("saved endpoint but failed to persist: %w", err))
		}
	}
	m.chat(chatHarness, "endpoint set: "+m.cfg.OmniRoute.Endpoint+" (saved)")
	if m.rt != nil && m.rt.Gateway != nil {
		m.rt.Gateway = gateway.New(m.cfg.OmniRoute.Endpoint, m.cfg.OmniRoute.Timeout, m.cfg.OmniRoute.APIKey)
	}
	return nil
}

func (m *Model) handleCommand(cmd string) tea.Cmd {
	args := strings.Fields(cmd)
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "/help":
		m.overlay = OverlayHelp
	case "/settings":
		m.chat(chatHarness, fmt.Sprintf("Endpoint: %s | Model: %s | Mode: %s | Budget: $%.2f", m.cfg.OmniRoute.Endpoint, m.cfg.Models.Default, m.currentMode(), m.cfg.Budgets.MaxCostUSD))
	case "/mode":
		if len(args) > 1 {
			if !m.setMode(args[1]) {
				return m.noteError(fmt.Errorf("unknown mode %q — choose plan, build, research or crazy", args[1]))
			}
			m.chat(chatHarness, "mode → "+string(m.currentMode()))
		} else {
			m.chat(chatHarness, fmt.Sprintf("mode: %s — %s (Ctrl+E cycles plan, build, research, crazy)", m.currentMode(), modeDescription(m.currentMode())))
		}
	case "/model":
		if len(args) > 1 {
			id := args[1]
			if !combo.IsAuto(id) && !strings.Contains(id, "/") {
				return m.noteError(fmt.Errorf("%s", combo.FormatError(id)))
			}
			return m.applyCombo(id)
		}
		return m.openPicker()
	case "/sessions":
		m.overlay = OverlaySessions
		m.refreshSessions()
	case "/usage":
		q := statusQuota(m.quotaLine)
		if q == "" {
			q = "the gateway did not report a quota"
		}
		if m.metrics.CostUSD > 0 {
			q += fmt.Sprintf(" · $%.4f spent", m.metrics.CostUSD)
		}
		m.chat(chatHarness, "usage: "+q)
	case "/clear":
		m.conversation = nil
		m.turnRouteIdx = -1
		m.previewText = ""
		m.previewModel = ""
	case "/quit":
		return tea.Quit
	case "/status":
		m.chat(chatHarness, fmt.Sprintf("Status: %s | Mode: %s | Agents: %d | Combo: %s", m.status, m.currentMode(), len(m.agents), m.cfg.Models.Default))
	case "/key":
		m.keyInput = true
		m.input.SetValue("")
		m.input.Placeholder = "paste your OmniRoute API key (sk-…)"
		m.inputFocused = true
		return m.input.Focus()
	case "/endpoint":
		m.endpointInput = true
		m.input.SetValue(m.cfg.OmniRoute.Endpoint)
		m.input.Placeholder = "OmniRoute endpoint URL (e.g. http://localhost:20128)"
		m.inputFocused = true
		return m.input.Focus()
	default:
		m.chat(chatError, "Unknown command: "+args[0])
	}
	return nil
}

func (m *Model) noteError(err error) tea.Cmd {
	m.conversation = append(m.conversation, chatLine{
		Kind: chatError,
		Text: err.Error(),
		Time: time.Now().Format("15:04:05"),
	})
	return nil
}

func (m *Model) refreshSessions() {
	ss, err := m.rt.ListSessions(20)
	if err == nil {
		m.sessions = ss
	}
}

func (m *Model) resumeSession() tea.Cmd {
	if m.running || m.selected >= len(m.sessions) {
		return nil
	}
	ss := m.sessions[m.selected]
	m.sessionID = ss.ID
	m.status = task.StatusRunning
	m.running = true
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	rt := m.rt
	return func() tea.Msg {
		tasks, err := rt.Store.TasksBySession(ss.ID)
		if err != nil || len(tasks) == 0 {
			return taskDoneMsg{Err: fmt.Errorf("no tasks in session")}
		}
		tsk, err := rt.RunTask(ctx, ss.ID, tasks[0].Spec.Prompt, runtime.RunOptions{TaskID: tasks[0].ID})
		return taskDoneMsg{Task: tsk, Err: err}
	}
}

func (m *Model) applyEvent(e event.Event) {
	if m.sessionID != "" && e.SessionID != m.sessionID {
		return
	}
	switch e.Type {
	case event.SessionStarted:
		m.sessionID = e.SessionID
	case event.TaskCreated:
		m.taskID = e.TaskID
		var d event.TaskCreatedData
		decode(e, &d)
		m.prompt = d.Prompt
		m.chat(chatUser, truncate(d.Prompt, 500))
		m.turnStart = time.Now()
		m.turnRouteIdx = -1
		m.turnAnswerIdx = 0
		m.turnTokensIn = 0
		m.turnTokensOut = 0
		m.work = pickWorkWord()
		m.liveProvider = ""
		m.liveWorking = true
		m.setTurnRoute(m.workingLine(), true)
	case event.StrategySelected:
		var d event.StrategySelectedData
		decode(e, &d)
		m.strategy = d.Strategy
		m.strategyReason = d.Reason
		m.steps = d.Steps
		m.internal("strategy: " + d.Strategy + " — " + d.Reason)
	case event.AgentCreated:
		var d event.AgentCreatedData
		decode(e, &d)
		m.agents = append(m.agents, agentRow{ID: shortID(e.AgentID), Role: d.Role, Model: d.Model, State: "created"})
		m.internal("agent ready · " + d.Role + " (" + d.Model + ")")
	case event.AgentUpdated, event.AgentCompleted, event.AgentFailed, event.AgentCancelled, event.AgentPaused:
		var d event.AgentStateData
		decode(e, &d)
		m.upsertAgent(e.AgentID, d)
	case event.ModelDelta:
		var d event.ModelDeltaData
		decode(e, &d)
		m.previewModel = d.Model
		m.previewText += d.Text
		if d.Model != "" {
			m.lastModel = d.Model
		}
		if d.Provider != "" {
			m.lastProvider = d.Provider
			m.liveProvider = d.Provider
		}
		m.liveWorking = true
		m.setTurnRoute(m.workingLine(), true)
	case event.ModelResponded:
		var d event.ModelRespondedData
		decode(e, &d)
		m.previewText = ""
		m.previewModel = ""
		m.turnTokensIn += d.TokensIn
		m.turnTokensOut += d.TokensOut
		if m.metrics.ModelCalls == 0 {
			m.metrics = telemetry.SessionMetrics{}
		}
		m.lastModel = d.Model
		m.lastProvider = d.Provider
		m.lastStrategy = d.Strategy
		m.lastAttempts = d.Attempts
		if d.Provider != "" {
			m.liveProvider = d.Provider
		}
		m.recordModelStat(d.Model, func(s *modelStat) {
			s.TokensIn += d.TokensIn
			s.TokensOut += d.TokensOut
			s.Cost += d.CostUSD
			s.LastState = "ok"
		})
		m.liveWorking = false
		m.setTurnRoute(m.summaryLine(), false)
		m.internal(replyLine(d))
	case event.RepairStarted:
		var d event.RepairData
		decode(e, &d)
		m.repairs++
		m.internal(fmt.Sprintf("repair #%d — %s", d.Attempt, d.Strategy))
	case event.TaskCompleted:
		var d event.TaskCompletedData
		decode(e, &d)
		m.status = task.StatusCompleted
		// The event summary is shortened for progress lines; Output carries
		// the whole answer. Show the longer one, never the shortened copy.
		text := d.Output
		if len(d.Summary) > len(text) {
			text = d.Summary
		}
		if text != "" {
			m.prompt = text
			m.addAnswer(text)
		}
		m.stopWorking()
	case event.TaskFailed:
		var d event.TaskFailedData
		decode(e, &d)
		m.status = task.StatusFailed
		m.stopWorking()
		m.chat(chatError, "task failed: "+truncate(d.Error, 300))
	case event.TaskCancelled:
		m.status = task.StatusCancelled
		m.stopWorking()
		m.chat(chatHarness, "task cancelled")
	case event.TaskStarted:
		var d event.TaskStateData
		decode(e, &d)
		m.status = d.Status
	case event.ModelRequested:
		var d event.ModelRequestedData
		decode(e, &d)
		m.lastModel = d.Model
		if d.Provider != "" {
			m.lastProvider = d.Provider
			m.liveProvider = d.Provider
		}
		m.recordModelStat(d.Model, func(s *modelStat) {
			s.Calls++
			s.LastState = "requested"
			if d.Reason != "" {
				s.Reason = d.Reason
			}
		})
		if d.Reason != "" {
			m.internal("model request " + d.Model + " (" + d.Reason + ")")
		} else {
			m.internal("model request " + d.Model)
		}
		m.liveWorking = true
		m.setTurnRoute(m.workingLine(), true)
	case event.ModelFailed:
		var d event.ModelFailedData
		decode(e, &d)
		m.lastModel = d.Model
		m.recordModelStat(d.Model, func(s *modelStat) {
			s.Failures++
			s.LastState = "failed"
		})
		m.stopWorking()
		m.chat(chatError, "model failed "+d.Model+": "+truncate(d.Error, 200))
	case event.ToolRequested:
		var d event.ToolRequestedData
		decode(e, &d)
		m.internal("tool " + d.Tool + " [" + d.Risk + "]")
		m.addToolRow(&toolRow{Tool: d.Tool, Label: toolCallLabel(d)})
	case event.ToolCompleted:
		var d event.ToolFinishedData
		decode(e, &d)
		m.finishTool(d.Tool, d.Status, d.Output, d.Error)
	case event.ToolFailed:
		var d event.ToolFailedData
		decode(e, &d)
		if !m.finishTool(d.Tool, "failed", d.Output, d.Error) {
			m.chat(chatError, "tool failed "+d.Tool+": "+truncate(d.Error, 160))
		}
	case event.EvaluationComplete:
		var d event.EvaluationCompletedData
		decode(e, &d)
		m.internal("verified: " + d.Evaluator + " -> " + d.Outcome)
	case event.ProviderLost:
		// A provider dying mid-run narrows what the agent can still do. It
		// does not fail the task, so nothing else stops to say so — which is
		// exactly why it has to be visible: the run carries on with fewer
		// tools and the reason would otherwise be invisible.
		var d event.ProviderLostData
		decode(e, &d)
		m.lostProviders = append(m.lostProviders, d.Provider)
		m.chat(chatError, fmt.Sprintf("provider %s is gone (%s) — %d tool(s) withdrawn",
			d.Provider, d.Reason, len(d.Tools)))
	}
	m.pushEvent(e)
}

func resultText(t *task.Task) string {
	if t == nil {
		return ""
	}
	if t.Result != nil {
		text := t.Result.Summary
		if len(t.Result.Output) > len(text) {
			text = t.Result.Output
		}
		if text != "" {
			return text
		}
	}
	return t.Error
}

func (m *Model) recordModelStat(id string, mutate func(*modelStat)) {
	if id == "" {
		return
	}
	idx, ok := m.modelStatID[id]
	if !ok {
		idx = len(m.modelStats)
		m.modelStatID[id] = idx
		m.modelStats = append(m.modelStats, modelStat{ID: id})
	}
	mutate(&m.modelStats[idx])
}

// internal adds a diagnostic line to the transcript only when verbose is on
// (--verbose or OMNIHARNESS_DEBUG=1). The default transcript stays the
// prompt, one route line and the answer.
func (m *Model) internal(text string) {
	if fault.Verbose() {
		m.chat(chatHarness, text)
	}
}

// addAnswer puts the answer in the transcript once. A turn can deliver the
// same text twice — the completion event and the finished task — and the
// completion event may carry a shortened summary; the longer text wins and
// the copy is replaced, never repeated.
func (m *Model) addAnswer(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if m.turnAnswerIdx > 0 && m.turnAnswerIdx-1 < len(m.conversation) {
		i := m.turnAnswerIdx - 1
		c := &m.conversation[i]
		if c.Kind == chatResult {
			old := strings.TrimSpace(c.Text)
			if old == text {
				return
			}
			// A completion event can arrive with a shortened summary that ends in
			// an ellipsis. The full task result must replace it, not be ignored.
			prefix := strings.TrimSuffix(old, "…")
			if len(text) >= len(old) && (strings.HasPrefix(text, old) || strings.HasPrefix(text, prefix)) {
				c.Text = text
			}
			return
		}
	}
	m.chat(chatResult, text)
	m.turnAnswerIdx = len(m.conversation)
}

// setTurnRoute keeps at most one route line for the current turn: it updates
// the line in place (and whether it is the live spinner or the past-tense
// summary), removes it when text is empty, and inserts it before an answer
// that is already present.
func (m *Model) setTurnRoute(text string, working bool) {
	has := m.turnRouteIdx >= 0 && m.turnRouteIdx < len(m.conversation) && m.conversation[m.turnRouteIdx].Kind == chatRoute
	if text == "" {
		if has {
			m.conversation = append(m.conversation[:m.turnRouteIdx], m.conversation[m.turnRouteIdx+1:]...)
			if m.turnAnswerIdx-1 > m.turnRouteIdx {
				m.turnAnswerIdx--
			}
			m.turnRouteIdx = -1
		}
		return
	}
	if has {
		m.conversation[m.turnRouteIdx].Text = text
		m.conversation[m.turnRouteIdx].Working = working
		return
	}
	at := len(m.conversation)
	if at > 0 && m.conversation[at-1].Kind == chatResult {
		at--
	}
	m.conversation = append(m.conversation, chatLine{})
	copy(m.conversation[at+1:], m.conversation[at:])
	m.conversation[at] = chatLine{Kind: chatRoute, Text: text, Working: working}
	if m.turnAnswerIdx-1 >= at {
		m.turnAnswerIdx++
	}
	m.turnRouteIdx = at
}

// workWord is one spinner word and its past-tense partner for the finished
// summary.
type workWord struct {
	Gerund string
	Past   string
}

// workWords is the spinner vocabulary: enough variety that a turn does not
// read like the last one. Every past-tense word is regular so the finished
// line stays grammatical.
var workWords = []workWord{
	{"Pondering", "Pondered"},
	{"Thinking", "Thought"},
	{"Noodling", "Noodled"},
	{"Scheming", "Schemed"},
	{"Brewing", "Brewed"},
	{"Cogitating", "Cogitated"},
	{"Mulling", "Mulled"},
	{"Churning", "Churned"},
	{"Tinkering", "Tinkered"},
	{"Ruminating", "Ruminated"},
	{"Marinating", "Marinated"},
	{"Crunching", "Crunched"},
	{"Weaving", "Weaved"},
	{"Conjuring", "Conjured"},
	{"Synthesizing", "Synthesized"},
	{"Distilling", "Distilled"},
	{"Reasoning", "Reasoned"},
	{"Perusing", "Perused"},
	{"Plotting", "Plotted"},
	{"Sculpting", "Sculpted"},
	{"Whirring", "Whirred"},
	{"Computing", "Computed"},
	{"Percolating", "Percolated"},
	{"Musing", "Mused"},
	{"Puzzling", "Puzzled"},
	{"Crafting", "Crafted"},
	{"Hatching", "Hatched"},
}

// pickWorkWord chooses the turn's word at random.
func pickWorkWord() workWord {
	if len(workWords) == 0 {
		return workWord{}
	}
	return workWords[rand.Intn(len(workWords))]
}

// workingLine is the one accent spinner row shown while the turn runs:
// a whimsical gerund and a dim detail with the clock, plus measured tokens
// once any call has reported them.
func (m *Model) workingLine() string {
	gerund := m.work.Gerund
	if gerund == "" {
		gerund = "Pondering"
	}
	head := m.spinner() + " " + gerund + "…"
	detail := "(esc to interrupt · " + formatWorkDuration(m.turnDuration(0))
	if total := m.turnTokensIn + m.turnTokensOut; total > 0 {
		detail += " · " + formatTokens(total) + " tokens"
	}
	detail += ")"
	return head + " " + detail
}

// summaryLine is the past-tense line that takes the spinner's place when the
// turn ends: elapsed time and the measured tokens.
func (m *Model) summaryLine() string {
	verb := m.work.Past
	if verb == "" {
		verb = "Worked"
	}
	line := "✻ " + verb + " for " + formatWorkDuration(m.turnDuration(0))
	model := m.lastModel
	if model == "" {
		model = m.cfg.Models.Default
	}
	if model != "" {
		line += " · " + model
	}
	if m.turnTokensIn > 0 || m.turnTokensOut > 0 {
		line += " · " + formatTokens(m.turnTokensIn) + " in · " + formatTokens(m.turnTokensOut) + " out"
	}
	return line
}

// turnDuration is the reply time: what the gateway measured, or the turn's
// own clock when it reported none.
func (m *Model) turnDuration(latency time.Duration) time.Duration {
	if latency > 0 {
		return latency
	}
	if !m.turnStart.IsZero() {
		return time.Since(m.turnStart)
	}
	return 0
}

// formatWorkDuration prints a turn duration in whole seconds: "38s", or
// "1m05s" past a minute.
func formatWorkDuration(d time.Duration) string {
	secs := int(d.Seconds())
	if secs < 0 {
		secs = 0
	}
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	if secs < 3600 {
		return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
	}
	return fmt.Sprintf("%dh%02dm", secs/3600, (secs%3600)/60)
}

// stopWorking ends the working marker. The spinner row becomes the past-tense
// summary in the same place, so the route line is printed once.
func (m *Model) stopWorking() {
	if m.liveWorking {
		m.liveWorking = false
		m.setTurnRoute(m.summaryLine(), false)
	}
}

// addToolRow appends one tool call to the transcript, keeping the same cap
// as chat lines.
func (m *Model) addToolRow(row *toolRow) {
	m.appendLine(chatLine{Kind: chatTool, Tool: row})
}

// finishTool attaches a result to the pending call with that tool name.
// It reports whether a pending row was found.
func (m *Model) finishTool(name, status, output, errText string) bool {
	if status == "" {
		status = "completed"
	}
	for i := len(m.conversation) - 1; i >= 0; i-- {
		c := &m.conversation[i]
		if c.Kind != chatTool || c.Tool == nil {
			continue
		}
		if c.Tool.Tool != name || c.Tool.Status != "" {
			continue
		}
		c.Tool.Status = status
		c.Tool.Output = output
		c.Tool.Err = errText
		return true
	}
	return false
}

// hasCollapsibleTools reports whether any tool result has extra lines folded
// behind the ctrl+o hint.
func (m *Model) hasCollapsibleTools() bool {
	for _, c := range m.conversation {
		if c.Kind != chatTool || c.Tool == nil {
			continue
		}
		if toolOutputLines(c.Tool) > 1 {
			return true
		}
	}
	return false
}

// replyLine is one reply as verbose mode shows it: the model, the route the
// gateway named, the token counts in readable form and a cost only when one
// was measured. A "$0.0000" for an unpriced reply reads as "this call was
// free".
// modelReplyLine describes one model reply. A cost of zero is left out: the
// store sums an unreported cost as zero, and "$0.0000" reads as "free".
func modelReplyLine(d event.ModelRespondedData) string {
	line := fmt.Sprintf("model reply %s (%d+%d tok", d.Model, d.TokensIn, d.TokensOut)
	if d.CostUSD > 0 {
		line += fmt.Sprintf(", $%.4f", d.CostUSD)
	}
	return line + ")"
}

func replyLine(d event.ModelRespondedData) string {
	line := "model reply " + d.Model
	if d.Provider != "" {
		line += " via " + d.Provider
	}
	if d.Strategy != "" {
		line += " · " + d.Strategy
	}
	if d.Attempts > 1 {
		line += fmt.Sprintf(" · fallback ×%d", d.Attempts)
	}
	line += " · " + formatTokens(d.TokensIn) + " in · " + formatTokens(d.TokensOut) + " out"
	if d.CostUSD > 0 {
		line += fmt.Sprintf(" · $%.4f", d.CostUSD)
	}
	return line
}

// formatTokens prints a token count the way a person reads it: 1600 is
// "1.6k", 79 is "79".
func formatTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1fM", float64(n)/1_000_000), ".0")
	case n >= 1_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1fk", float64(n)/1_000), ".0")
	default:
		return fmt.Sprintf("%d", n)
	}
}

func (m *Model) chat(k chatKind, text string) {
	if text == "" {
		return
	}
	m.appendLine(chatLine{Kind: k, Text: text, Time: time.Now().Format("15:04:05")})
}

// appendLine adds a transcript line and keeps the rolling cap, keeping the
// turn's route index pointing at its row.
func (m *Model) appendLine(l chatLine) {
	m.conversation = append(m.conversation, l)
	if len(m.conversation) > 400 {
		cut := len(m.conversation) - 400
		m.conversation = m.conversation[cut:]
		if m.turnRouteIdx >= 0 {
			m.turnRouteIdx -= cut
			if m.turnRouteIdx < 0 {
				m.turnRouteIdx = -1
			}
		}
		if m.turnAnswerIdx > 0 {
			m.turnAnswerIdx -= cut
			if m.turnAnswerIdx < 1 {
				m.turnAnswerIdx = 0
			}
		}
	}
}

func (m *Model) upsertAgent(id string, d event.AgentStateData) {
	for i := range m.agents {
		if m.agents[i].ID == shortID(id) {
			m.agents[i].State = string(d.Status)
			if d.Action != "" {
				m.agents[i].Action = d.Action
			}
			if d.Model != "" {
				m.agents[i].Model = d.Model
			}
			if d.Tokens > 0 {
				m.agents[i].Tokens = d.Tokens
			}
			if d.CostUSD > 0 {
				m.agents[i].Cost = d.CostUSD
			}
			return
		}
	}
}

func (m *Model) pushEvent(e event.Event) {
	m.events = append(m.events, eventLine{
		Time: e.Time.Local().Format("15:04:05.000"),
		Type: string(e.Type),
		Text: compactEvent(e),
	})
	if len(m.events) > 600 {
		m.events = m.events[len(m.events)-600:]
	}
}

func decode(e event.Event, out any) {
	if p, err := event.Decode(e); err == nil {
		if b, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(b, out)
		}
	}
}

type approvalApprover struct {
	model *Model
}

// approvalTimeout bounds how long a prompt waits for an answer. Reaching it
// is a denial, not a grant.
const approvalTimeout = 5 * time.Minute

func (a *approvalApprover) RequestApproval(ctx context.Context, r policy.Request, reason string) (bool, error) {
	req := &approvalReq{Tool: r.Tool, Risk: string(r.Risk), Reason: reason, Reply: make(chan bool, 1)}
	prog := a.model.program
	if prog == nil {
		// Nobody to ask — headless, or before the program starts. The answer
		// is no.
		return false, nil
	}
	prog.Send(approvalMsg{Req: req})
	return awaitApproval(ctx, req.Reply, approvalTimeout)
}

// awaitApproval blocks until the human answers, the run is cancelled, or the
// wait times out. Only an explicit grant is a grant.
//
// The cancellation case matters: this used to ignore the context, so ctrl-c
// with a prompt open appeared to hang for the full five minutes.
func awaitApproval(ctx context.Context, reply <-chan bool, timeout time.Duration) (bool, error) {
	select {
	case grant := <-reply:
		return grant, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(timeout):
		return false, nil
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// truncate shortens s to n characters for a single-line row. It counts runes,
// not bytes: these strings are user prompts, model errors and the session
// title that gets persisted, so slicing on a byte boundary would both cut a
// non-ASCII title to a third the length of an English one and leave a mangled
// rune behind.
func truncate(s string, n int) string { return text.Line(s, n) }
