// Package cli implements the OmniHarness command line interface. The CLI is
// fully usable headless — the TUI is a separate consumer of the same runtime.
package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"omniharness/internal/config"
	"omniharness/internal/fault"
	"omniharness/internal/mcp"
	"omniharness/internal/policy"
	"omniharness/internal/runtime"
	"omniharness/internal/text"
	"omniharness/internal/tui"
	"omniharness/internal/version"
)

// RootOptions carry global flags.
type RootOptions struct {
	ConfigPath string
	DataDir    string
	Endpoint   string
	LogLevel   string
	Workspace  string
	Yes        bool // approve-all for the run commands
	Verbose    bool // print the full error behind a failure
}

var rootOpts RootOptions

// NewRootCmd builds the root command.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "omniharness",
		Short: "Plan a task, run it with agents, and show what happened",
		Example: `  omniharness
  omniharness run "fix the failing test in ./internal/task"
  omniharness doctor --fix`,
		Long: `OmniHarness plans a task, picks a strategy, runs it with agents and sends
every model call through OmniRoute. It runs on this machine and keeps its own
records.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.Short(), // cobra prefixes the program name itself
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Bare `omniharness` opens the TUI when attached to a terminal,
			// otherwise shows help. A first run with no config gets the one
			// setup screen instead: a cockpit with no model is a dead end.
			if isTerminal(os.Stdout) {
				if _, err := os.Stat(configPath()); os.IsNotExist(err) {
					return runSetup(cmd.Context(), os.Stdin, os.Stdout, configPath(), false)
				}
				return runTUI(cmd.Context(), rootOpts)
			}
			return cmd.Help()
		},
	}
	root.PersistentFlags().StringVar(&rootOpts.ConfigPath, "config", "", "path to config file (default ~/.omniharness.toml)")
	root.PersistentFlags().StringVar(&rootOpts.DataDir, "data-dir", "", "override persistence directory")
	root.PersistentFlags().StringVar(&rootOpts.Endpoint, "endpoint", "", "override OmniRoute endpoint")
	root.PersistentFlags().StringVar(&rootOpts.LogLevel, "log-level", "", "override log level (debug|info|warn|error)")
	root.PersistentFlags().StringVar(&rootOpts.Workspace, "workspace", "", "directory the agent may touch (default: current directory)")
	root.PersistentFlags().BoolVar(&rootOpts.Yes, "yes", false, "auto-approve high-risk actions (use with care)")
	root.PersistentFlags().BoolVar(&rootOpts.Verbose, "verbose", false, "print the full error behind a failure (also OMNIHARNESS_DEBUG=1)")
	// The flag has to be read before any command runs, because the failure it
	// explains can happen in the first one.
	root.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		fault.SetVerbose(rootOpts.Verbose)
	}

	root.AddCommand(
		newRunCmd(),
		newResumeCmd(),
		newSessionsCmd(),
		newStatsCmd(),
		newModelsCmd(),
		newDoctorCmd(),
		newConfigCmd(),
		newPluginsCmd(),
		newServeCmd(),
		newDesktopCmd(),
		newBenchmarkCmd(),
		newArenaCmd(),
		newStartCmd(),
		newTUISubCmd(),
		newLogCmd(),
		newDiagnoseCmd(),
		newUpdateCmd(),
		newStackCmd(),
		newUsageCmd(),
		newSetupCmd(),
	)
	return root
}

// newStartCmd is the single explicit command to launch the harness: it runs
// the interactive auth pre-flight (prompting for a pasted API key when none is
// configured) and opens the TUI cockpit. Bare `omniharness` does the same when
// attached to a terminal.
func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "start",
		Short:   "Open the Go terminal UI in this terminal",
		Example: `  omniharness start`,
		Long: "Open the Go terminal UI (Bubble Tea cockpit) in this terminal.\n\n" +
			"Cycle working modes with Ctrl+E or set one with /mode <name>; the mode\n" +
			"shows on the home mode dial, the bottom hint row and the composer prompt.\n" +
			"The npm package omniharness-cli is a separate terminal UI on the same\n" +
			"version line with its own engine and permission-mode axis.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUI(cmd.Context(), rootOpts)
		},
	}
}

func newTUISubCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "tui",
		Short:   "Open the Go terminal UI in this terminal",
		Example: `  omniharness tui`,
		Long: "Open the Go terminal UI (Bubble Tea cockpit).\n\n" +
			"Cycle working modes with Ctrl+E or set one with /mode <name>; the mode\n" +
			"shows on the home mode dial, the bottom hint row and the composer prompt.\n" +
			"The npm package omniharness-cli is a separate terminal UI on the same\n" +
			"version line with its own engine and permission-mode axis.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUI(cmd.Context(), rootOpts)
		},
	}
}

// configPath is where the config file is read from: --config, then
// OMNIHARNESS_CONFIG, then ~/.omniharness.toml.
//
// The environment variable exists so a test or a wrapper can point at a config
// of its own. Without it the CLI test suite read the developer's home config,
// which holds an MCP server list — so `go test ./...` started whatever servers
// that file named.
func configPath() string {
	if rootOpts.ConfigPath != "" {
		return rootOpts.ConfigPath
	}
	if v := os.Getenv("OMNIHARNESS_CONFIG"); v != "" {
		return v
	}
	return config.DefaultPath()
}

// loadConfig resolves the effective configuration from flags + file + env.
func loadConfig() (config.Config, error) {
	cfg, err := config.Load(configPath())
	if err != nil {
		return cfg, configFault(err, configPath())
	}
	if rootOpts.DataDir != "" {
		cfg.Persistence.Dir = rootOpts.DataDir
	}
	if rootOpts.Endpoint != "" {
		cfg.OmniRoute.Endpoint = rootOpts.Endpoint
	}
	if rootOpts.LogLevel != "" {
		cfg.Logging.Level = rootOpts.LogLevel
	}
	if rootOpts.Workspace != "" {
		abs, err := filepath.Abs(rootOpts.Workspace)
		if err != nil {
			return cfg, fmt.Errorf("--workspace %s: %w", rootOpts.Workspace, err)
		}
		cfg.Policy.WorkspaceRoot = abs
	}
	return cfg, nil
}

// newRuntime builds a wired runtime from flags + config.
func newRuntime(ctx context.Context) (*runtime.Runtime, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	return runtime.New(cfg, runtime.Options{})
}

// installApprover wires human approval handling into the runtime.
func installApprover(rt *runtime.Runtime, approveAll bool) {
	rt.SetApprover(policy.ApproverFunc(func(ctx context.Context, r policy.Request, reason string) (bool, error) {
		if approveAll {
			return true, nil
		}
		// An empty Tool means the orchestrator is asking about the task as a
		// whole (see orchestrator.requestTaskApproval) rather than one
		// specific action; "tool """ would read as a bug, not a task.
		subject := fmt.Sprintf("tool %q", r.Tool)
		if r.Tool == "" {
			subject = "this task"
		}
		if !isTerminal(os.Stdin) {
			fmt.Fprintf(os.Stderr, "denied: %s (%s risk) needs approval and stdin is not a terminal\n   reason: %s\n   re-run with --yes to auto-approve\n",
				subject, r.Risk, reason)
			return false, nil
		}
		fmt.Fprintf(os.Stderr, "\napproval required: %s (%s risk)\n   reason: %s\n   approve? [y/N] ", subject, r.Risk, reason)
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		line = strings.ToLower(strings.TrimSpace(line))
		return line == "y" || line == "yes", nil
	}))
}

// runTUI launches the Bubble Tea cockpit. It pre-flights authentication
// (prompting for a pasted API key when none is configured), then hands the
// runtime to the TUI.
func runTUI(ctx context.Context, opts RootOptions) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	rt, err := runtime.New(cfg, runtime.Options{})
	if err != nil {
		return fault.Wrap(err, "the harness could not start", "run `omniharness doctor` for the detail")
	}
	defer rt.Close()
	// Before asking for anything, answer the question a first run hits: can
	// this machine reach its gateway, and is the rest of the setup sane? A
	// failure here names one next step instead of a stack of errors.
	report := preflight(ctx, cfg, rt)
	report.Print(os.Stderr)
	if !report.OK {
		return fmt.Errorf("%s", report.Summary)
	}
	if err := ensureAuth(ctx, rt, cfg, authPrompter{interactive: isTerminal(os.Stdin), stdin: os.Stdin}); err != nil {
		return err
	}
	return tui.Run(cfg, rt, configPath())
}

// isTerminal reports whether f is attached to an interactive terminal.
// go-isatty uses the platform-native check (GetConsoleMode on Windows), which
// is reliable where ModeCharDevice misdetects MSYS pipes and /dev/null.
func isTerminal(f *os.File) bool {
	return isatty.IsTerminal(f.Fd())
}

// loadMCPServersFromConfig starts MCP servers configured in the config file.
func loadMCPServersFromConfig(ctx context.Context, rt *runtime.Runtime, cfg config.Config) {
	if len(cfg.MCP.Servers) == 0 {
		return
	}
	servers := make([]mcp.Server, 0, len(cfg.MCP.Servers))
	for _, s := range cfg.MCP.Servers {
		servers = append(servers, mcp.Server{Name: s.Name, Command: s.Command, Args: s.Args, Env: s.Env, Capabilities: s.Capabilities, ToolCapabilities: s.ToolCapabilities, ToolEffects: s.ToolEffects})
	}
	if err := rt.LoadMCPServers(ctx, servers); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
}

// formatDuration renders durations compactly.
func formatDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// truncate shortens long strings for tables.
func truncate(s string, n int) string { return text.Line(s, n) }

var _ = filepath.Join
