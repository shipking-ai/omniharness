// Package config loads, validates and supplies OmniHarness configuration.
// Configuration is TOML with sensible defaults. API keys may be supplied by
// environment or saved explicitly through the interactive TUI.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"omniharness/internal/fault"
)

// Config is the root configuration document.
type Config struct {
	OmniRoute   OmniRoute   `toml:"omniroute"`
	Models      Models      `toml:"models"`
	Budgets     Budgets     `toml:"budgets"`
	Policy      Policy      `toml:"policy"`
	Persistence Persistence `toml:"persistence"`
	Telemetry   Telemetry   `toml:"telemetry"`
	TUI         TUI         `toml:"tui"`
	Benchmark   Benchmark   `toml:"benchmark"`
	Arena       Arena       `toml:"arena"`
	Logging     Logging     `toml:"logging"`
	MCP         MCP         `toml:"mcp"`
	Commands    []Command   `toml:"commands"`
	Task        Task        `toml:"task"`
}

// Command exposes a local command-line program as a capability-bearing tool.
// MCP is one way to reach an external program; plenty of useful ones (ffmpeg,
// ImageMagick, yt-dlp) already have a stable interface and will never ship an
// MCP server. Nothing in the harness knows what any of them are — a command is
// entirely described here.
type Command struct {
	Name        string `toml:"name"`
	Description string `toml:"description"`
	Command     string `toml:"command"`
	// Args are fixed arguments placed before the caller's.
	Args []string `toml:"args,omitempty"`
	// ArgsParam names the tool argument holding the caller's argument list.
	// Empty means the tool takes none.
	ArgsParam string `toml:"args_param,omitempty"`
	// Capabilities and Effects work exactly as for an MCP server.
	Capabilities []string `toml:"capabilities,omitempty"`
	Effects      []string `toml:"effects,omitempty"`
	// Risk defaults to "high": an arbitrary local program can do anything.
	Risk string `toml:"risk,omitempty"`
	// Timeout bounds one run; zero uses the package default.
	Timeout time.Duration `toml:"timeout,omitempty"`
}

// MCP configures Model Context Protocol servers to load as tools.
type MCP struct {
	Servers []MCServer `toml:"servers"`
}

// MCServer is an MCP server process definition.
type MCServer struct {
	Name    string   `toml:"name"`
	Command string   `toml:"command"`
	Args    []string `toml:"args,omitempty"`
	Env     []string `toml:"env,omitempty"`
	// Capabilities declares what this server's tools provide, e.g.
	// ["create_3d_scene", "render_scene"]. MCP has no capability field of its
	// own, so this is the operator's declaration and cannot be discovered.
	// Omitted, the server's tools get the generic "external_tool" capability,
	// which is reachable by the acting roles but tells a planner nothing.
	Capabilities []string `toml:"capabilities,omitempty"`
	// ToolCapabilities declares capabilities per tool, keyed by the tool name
	// the server reports. Tools not named here fall back to Capabilities.
	// A server with many unrelated tools needs this: one server-level list
	// gives every tool every capability and flattens the discovery index.
	ToolCapabilities map[string][]string `toml:"tool_capabilities,omitempty"`
	// ToolEffects declares consequences per tool: destructive, financial,
	// credential, requires_confirmation, read_only, external. Gated ones force
	// a confirmation prompt whatever the risk table says.
	ToolEffects map[string][]string `toml:"tool_effects,omitempty"`
}

// OmniRoute configures the gateway connection.
type OmniRoute struct {
	// Endpoint is the base URL of the OmniRoute server, e.g.
	// http://localhost:20128
	Endpoint string `toml:"endpoint"`
	// Timeout bounds a single model request.
	Timeout time.Duration `toml:"timeout"`
	// APIKey is optional; most OmniRoute deployments authenticate implicitly.
	APIKey string `toml:"api_key,omitempty"`
}

// Models configures model selection intent.
type Models struct {
	// Default is the provider/model used when no capability is specified.
	Default string `toml:"default"`
	// Capabilities maps capability names ("reasoning", "fast", "cheap",
	// "long-context", "coding", "vision", "research", "review") to
	// provider/model strings. Empty values fall back to Default.
	Capabilities map[string]string `toml:"capabilities"`
	// Supports declares what each model can actually do, keyed by
	// provider/model reference: "vision", "tools", "structured_output",
	// "long_context", "local". It has to be declared — OmniRoute's catalog
	// reports id, name and provider with nothing about modality or context —
	// so the harness will not guess, and an undeclared model is treated as
	// supporting nothing.
	//
	// Note the direction. Capabilities above maps capability to model ("for
	// reasoning, use X"); this maps model to facts ("X can see"). Both are
	// needed: a run can be on a coding model and still need to know whether
	// that model accepts an image.
	Supports map[string][]string `toml:"supports,omitempty"`
}

// Budgets are task-level resource ceilings; zero means unlimited.
type Budgets struct {
	MaxTokens     int64         `toml:"max_tokens,omitempty"`
	MaxCostUSD    float64       `toml:"max_cost_usd,omitempty"`
	MaxDuration   time.Duration `toml:"max_duration,omitempty"`
	MaxAgents     int           `toml:"max_agents,omitempty"`
	MaxToolCalls  int           `toml:"max_tool_calls,omitempty"`
	MaxRepairCycl int           `toml:"max_repair_cycles,omitempty"`
}

// Policy configures the security engine.
type Policy struct {
	// RiskAction maps risk class (low|medium|high|critical) to
	// "allow" | "ask" | "block".
	RiskAction map[string]string `toml:"risk_action"`
	// AllowedTools restricts the tool set; empty means all registered tools.
	AllowedTools []string `toml:"allowed_tools,omitempty"`
	// BlockedTools always denies these tools regardless of risk action.
	BlockedTools []string `toml:"blocked_tools,omitempty"`
	// WorkspaceRoot confines filesystem tools to this directory tree.
	WorkspaceRoot string `toml:"workspace_root,omitempty"`
	// ShellAllowed enables the shell tool (off by default for safety).
	ShellAllowed bool `toml:"shell_allowed"`
	// GitPushRequiresApproval forces approval for git push even when risk
	// action says allow.
	GitPushRequiresApproval bool `toml:"git_push_requires_approval"`
	// SecretEnv names environment variables to strip from every subprocess,
	// on top of the harness credentials that are always stripped. Shell-style
	// wildcards are allowed and matching is case-insensitive, so "*_TOKEN"
	// and "AWS_*" both work. Nothing extra is stripped by default: an agent
	// running `gh` or `npm publish` needs those tools' own tokens.
	SecretEnv []string `toml:"secret_env,omitempty"`
}

// Persistence configures durable state.
type Persistence struct {
	// Dir is where the SQLite database and artifacts live.
	Dir string `toml:"dir,omitempty"`
}

// Telemetry configures metric recording.
type Telemetry struct {
	Enabled       bool `toml:"enabled"`
	RetentionDays int  `toml:"retention_days,omitempty"`
}

// TUI configures presentation preferences.
type TUI struct {
	// Color toggles lipgloss color output.
	Color bool `toml:"color"`
	// RefreshMS controls the event refresh cadence in milliseconds.
	RefreshMS int `toml:"refresh_ms,omitempty"`
}

// Benchmark configures the benchmark command defaults.
type Benchmark struct {
	Iterations int      `toml:"iterations,omitempty"`
	Models     []string `toml:"models,omitempty"`
	Tasks      []string `toml:"tasks,omitempty"`
}

// Arena configures the model arena defaults. Models are the contenders
// preselected in the arena UI; the user can still pick others from the
// gateway catalog. Every call goes through the OmniRoute gateway.
type Arena struct {
	Models      []string      `toml:"models,omitempty"`
	Timeout     time.Duration `toml:"timeout,omitempty"`
	MaxTokens   int           `toml:"max_tokens,omitempty"`
	Temperature float64       `toml:"temperature,omitempty"`
}

// Logging configures structured logging.
type Logging struct {
	Level  string `toml:"level,omitempty"`  // debug | info | warn | error
	Format string `toml:"format,omitempty"` // text | json
}

// Task configures optional task-analysis behavior.
type Task struct {
	// DeepAnalysis turns on an optional model call, made after the free
	// heuristic analysis and only for tasks its own signals already flag as
	// non-trivial (see task.DeepAnalyzer), that produces concrete acceptance
	// criteria grounded in the actual request. It spends real tokens on top
	// of the task's own work, so it defaults off: an existing install
	// upgrading to a version that has this feature sees no change in
	// behavior or spend until it turns this on.
	DeepAnalysis bool `toml:"deep_analysis"`
}

// Default returns the default configuration.
func Default() Config {
	home, _ := os.UserHomeDir()
	return Config{
		OmniRoute: OmniRoute{
			Endpoint: "http://localhost:20128",
			Timeout:  120 * time.Second,
		},
		Models: Models{
			// OmniRoute's auto/* combos route to whatever provider is actually
			// provisioned, so they work out of the box on any instance. Explicit
			// provider-pinned ids (e.g. cursor/claude-…) only work when that
			// provider is configured and funded.
			Default: "auto/best-coding",
			Capabilities: map[string]string{
				"reasoning":    "auto/best-reasoning",
				"fast":         "auto/best-fast",
				"cheap":        "",
				"long-context": "",
				"coding":       "auto/best-coding",
				"vision":       "",
				"research":     "",
				"review":       "",
			},
		},
		Budgets: Budgets{
			MaxTokens: 0,
			// A ceiling by default. This harness spends real money without
			// asking between turns, and an unlimited default means the first
			// runaway loop is discovered on the bill rather than in the
			// terminal. $5 is far above a normal task and far below a bill
			// worth arguing about; hitting it stops the run and says so, and
			// raising it is one line of config.
			MaxCostUSD:    5.00,
			MaxDuration:   0,
			MaxAgents:     4,
			MaxToolCalls:  0,
			MaxRepairCycl: 3,
		},
		Policy: Policy{
			RiskAction: map[string]string{
				"low":      "allow",
				"medium":   "allow",
				"high":     "ask",
				"critical": "block",
			},
			ShellAllowed:            false,
			GitPushRequiresApproval: true,
		},
		Persistence: Persistence{
			Dir: filepath.Join(home, ".omniharness"),
		},
		Telemetry: Telemetry{
			Enabled:       true,
			RetentionDays: 90,
		},
		TUI: TUI{
			Color:     true,
			RefreshMS: 120,
		},
		Benchmark: Benchmark{
			Iterations: 3,
		},
		Arena: Arena{
			// auto/* combos route to whatever provider is provisioned, so the
			// arena works out of the box on any OmniRoute instance. The UI
			// lists the live catalog alongside these defaults.
			Models:  []string{"auto/best-coding", "auto/best-reasoning", "auto/best-fast"},
			Timeout: 120 * time.Second,
		},
		Logging: Logging{
			Level:  "info",
			Format: "text",
		}, MCP: MCP{},
		Task: Task{DeepAnalysis: false},
	}
}

// Load reads a TOML file over the defaults, then applies environment
// overrides. A missing file is not an error; defaults are used.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return cfg, fmt.Errorf("read config %s: %w", path, err)
			}
		}
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return cfg, fault.Wrap(err, fmt.Sprintf("the config at %s is not valid TOML", path),
				"fix the file or delete it, then run `omniharness setup`")
		}
		if err := cfg.Validate(); err != nil {
			return cfg, fault.Wrap(err, fmt.Sprintf("the config at %s has a value this build cannot use", path),
				"fix the file or delete it, then run `omniharness setup`")
		}
	}
	cfg.applyEnv()
	cfg.expandPaths()
	return cfg, nil
}

// expandPaths resolves a leading ~ in path settings.
//
// Writing "~/.omniharness" in a config file is the obvious thing to do, and
// config/omniharness.example.toml — the file people are told to copy — shipped
// exactly that. Nothing expanded it, so the shell was the only thing that ever
// had: on Windows there is no shell involved at all, and the harness created a
// literal directory named "~" wherever it happened to be started, with the
// session database inside it. One turned up in this repository's own root.
//
// Only a leading "~/" or "~\" is expanded. A bare "~" is left alone, because a
// path that is exactly "~" is more likely a mistake than a request for the home
// directory, and paths like "~backup" belong to other users on Unix.
func (c *Config) expandPaths() {
	c.Persistence.Dir = expandHome(c.Persistence.Dir)
	c.Policy.WorkspaceRoot = expandHome(c.Policy.WorkspaceRoot)
}

func expandHome(p string) string {
	if len(p) < 2 || p[0] != '~' || (p[1] != '/' && p[1] != '\\') {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		// Better a literal "~" than a path silently rooted at the working
		// directory, which is how a stray "~" directory gets created in the
		// first place.
		return p
	}
	return filepath.Join(home, p[2:])
}

// Validate checks configuration invariants.
func (c *Config) Validate() error {
	if c.OmniRoute.Endpoint == "" {
		return fmt.Errorf("omniroute.endpoint must be set")
	}
	if !strings.HasPrefix(c.OmniRoute.Endpoint, "http://") && !strings.HasPrefix(c.OmniRoute.Endpoint, "https://") {
		return fmt.Errorf("omniroute.endpoint must be an http(s) URL, got %q", c.OmniRoute.Endpoint)
	}
	if c.OmniRoute.Timeout <= 0 {
		return fmt.Errorf("omniroute.timeout must be positive")
	}
	for cap, m := range c.Models.Capabilities {
		if !validCapability(cap) {
			return fmt.Errorf("unknown model capability %q", cap)
		}
		if m != "" && !validModelRef(m) {
			return fmt.Errorf("invalid provider/model reference %q for capability %q", m, cap)
		}
	}
	if c.Models.Default != "" && !validModelRef(c.Models.Default) {
		return fmt.Errorf("invalid default model reference %q (want provider/model)", c.Models.Default)
	}
	for m := range c.Models.Supports {
		if !validModelRef(m) {
			return fmt.Errorf("invalid provider/model reference %q in models.supports", m)
		}
	}
	for risk, action := range c.Policy.RiskAction {
		switch risk {
		case "low", "medium", "high", "critical":
		default:
			return fmt.Errorf("unknown risk class %q", risk)
		}
		switch action {
		case "allow", "ask", "block":
		default:
			return fmt.Errorf("risk_action for %q must be allow|ask|block, got %q", risk, action)
		}
	}
	if c.Persistence.Dir == "" {
		return fmt.Errorf("persistence.dir must be set")
	}
	if c.TUI.RefreshMS <= 0 {
		return fmt.Errorf("tui.refresh_ms must be positive")
	}
	if c.Telemetry.RetentionDays <= 0 {
		return fmt.Errorf("telemetry.retention_days must be positive")
	}
	switch c.Logging.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("logging.level must be debug|info|warn|error")
	}
	return nil
}

// validModelRef accepts a provider/model id, an auto/* routing combo, or a
// bare account combo name such as "free-stack". OmniRoute lets a user name a
// combo without a slash, and the picker offers those names as real choices;
// rejecting them here made setup write a config its own loader refused.
func validModelRef(m string) bool {
	if m == "" || strings.ContainsAny(m, " \t\r\n") {
		return false
	}
	return !strings.HasPrefix(m, "/") && !strings.HasSuffix(m, "/") && !strings.Contains(m, "//")
}

func validCapability(c string) bool {
	switch c {
	case "reasoning", "fast", "cheap", "long-context", "coding", "vision", "research", "review":
		return true
	}
	return false
}

// applyEnv applies environment overrides. The OMNIROUTE_* names are primary
// (they match OmniRoute's own server conventions); OMNIHARNESS_* remain as
// legacy aliases. Environment values take precedence over the config file.
func (c *Config) applyEnv() {
	if v := os.Getenv("OMNIROUTE_URL"); v != "" {
		c.OmniRoute.Endpoint = v
	} else if v := os.Getenv("OMNIHARNESS_ENDPOINT"); v != "" {
		c.OmniRoute.Endpoint = v
	}
	if v := os.Getenv("OMNIROUTE_API_KEY"); v != "" {
		c.OmniRoute.APIKey = v
	} else if v := os.Getenv("OMNIHARNESS_API_KEY"); v != "" {
		c.OmniRoute.APIKey = v
	}
	if v := os.Getenv("OMNIHARNESS_DATA_DIR"); v != "" {
		c.Persistence.Dir = v
	}
	if v := os.Getenv("OMNIHARNESS_LOG_LEVEL"); v != "" {
		c.Logging.Level = v
	}
	if v := os.Getenv("OMNIHARNESS_WORKSPACE"); v != "" {
		c.Policy.WorkspaceRoot = v
	}
}

// DefaultPath returns the conventional config file location.
// SetDefaultModel sets [models] default in the file at path and saves it.
//
// It is the one writer the TUI picker and `stack set` share: two writers with
// their own copy of "load, set, save" is how a choice saved from one place
// fails to be the choice the other shows.
func SetDefaultModel(path, id string) error {
	cfg, err := Load(path)
	if err != nil {
		return err
	}
	cfg.Models.Default = id
	return cfg.Save(path)
}

func DefaultPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".omniharness.toml")
}

// Save writes the configuration back to path as TOML. Used by `stack set` and
// the TUI settings so endpoint, API key, and model choices persist across
// launches.
func (c *Config) Save(path string) error {
	if path == "" {
		return fmt.Errorf("no config path")
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	defer f.Close()
	if err := toml.NewEncoder(f).Encode(c); err != nil {
		return fmt.Errorf("encode config %s: %w", path, err)
	}
	return nil
}

// WriteDefault writes the default config to path if it does not exist.
func WriteDefault(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	cfg := Default()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return toml.NewEncoder(f).Encode(cfg)
}
