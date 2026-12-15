package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"

	"omniharness/internal/config"
	"omniharness/internal/gateway"
	"omniharness/internal/mcp"
	"omniharness/internal/memory"
	"omniharness/internal/telemetry"
	"omniharness/internal/tools"
	"omniharness/internal/version"
)

func newModelsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "models",
		Short: "List the providers and the models your gateway offers",
		Example: `  omniharness models

Prints the endpoint, each provider and its status, then the models of the
first provider that answers. Needs an OmniRoute key.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			rt, err := newRuntime(cmd.Context())
			if err != nil {
				return err
			}
			defer rt.Close()

			ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
			defer cancel()
			providers, err := rt.Gateway.ListProviders(ctx)
			if err != nil {
				var ge *gateway.Error
				if errors.As(err, &ge) && ge.Kind == gateway.KindAuth {
					return fmt.Errorf("list providers requires an OmniRoute API key; set OMNIROUTE_API_KEY (see `omniharness doctor`)")
				}
				return gatewayFault(err, "", cfg.OmniRoute.Endpoint)
			}
			fmt.Printf("OmniRoute endpoint: %s\n", cfg.OmniRoute.Endpoint)
			if len(providers) == 0 {
				fmt.Println("no providers reported")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "PROVIDER\tSTATUS")
			for _, p := range providers {
				fmt.Fprintf(w, "%s\t%s\n", p.Name, p.Status)
			}
			w.Flush()

			// Catalog models for the first provider that answers.
			for _, p := range providers {
				models, err := rt.Gateway.ListModels(ctx, p.ID)
				if err != nil {
					continue
				}
				if len(models) > 0 {
					fmt.Printf("\nModels for %s:\n", p.Name)
					w2 := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
					for _, m := range models {
						fmt.Fprintf(w2, "  %s\t%s\n", m.ID, m.Name)
					}
					w2.Flush()
				}
			}
			return nil
		},
	}
}

func newDoctorCmd() *cobra.Command {
	var jsonOut, fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the install and say what to fix",
		Long: `Checks the config, the data directory, the toolchain, the endpoint and the
key, then names the one command that fixes anything that failed.

Without --fix it changes nothing. With --fix it prints every change it would
make, asks, and writes only after you say yes. It never starts a run and never
spends money.`,
		Args: cobra.NoArgs,
		Example: `  omniharness doctor
  omniharness doctor --fix
  omniharness doctor --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if fix {
				// --fix is its own command, not a mode of the report: it decides,
				// asks, writes and stops. Everything below it only reads.
				return runDoctorFix(cmd.Context(), cfg, configPath(), os.Stdin, os.Stdout, rootOpts.Yes)
			}
			// The same shape every other block in this product has: a plain
			// heading, then one row per check with the word first in a fixed
			// column. No rule, no frame, no colour — this output is read in a
			// terminal, a pipe and a log file alike.
			fmt.Println("doctor")
			results := []diagResult{}
			record := func(name, level, detail string) {
				results = append(results, diagResult{Name: name, OK: level != "FAIL", Level: level, Detail: detail})
				fmt.Printf("%-5s %-28s %s\n", level, name, detail)
			}
			check := func(name string, ok bool, detail string) {
				level := "ok"
				if !ok {
					level = "FAIL"
				}
				record(name, level, detail)
			}
			// warn reports something worth knowing that is not a fault. It
			// does not count against the exit code, so a clean install of a
			// prebuilt binary still exits 0.
			warn := func(name string, ok bool, okDetail, warnDetail string) {
				if ok {
					record(name, "ok", okDetail)
					return
				}
				record(name, "warn", warnDetail)
			}

			check("config", err == nil, "default config valid")
			if err := cfg.Validate(); err != nil {
				check("config validation", false, err.Error())
			} else {
				check("config validation", true, "valid")
			}
			// A report that creates a directory is not a report. This used to
			// mkdir here, which meant `doctor` wrote to disk on what every
			// caller reads as a read-only check, and on a machine where the
			// directory could not be made it reported an install fault nobody
			// asked it to repair.
			d := persistenceDirCheck(cfg.Persistence.Dir)
			record(d.Name, d.Level, d.Detail)

			// Releases ship prebuilt binaries, so Go is not a requirement for
			// running or updating one — only for building from a checkout.
			// Reporting its absence as a failure told everyone who installed
			// the normal way that their install was broken.
			_, goErr := exec.LookPath("go")
			warn("go toolchain", goErr == nil, "found",
				"not on PATH (only needed to build from a checkout)")

			// git is different: the git tool and the diff-check evaluator
			// shell out to it, so without it real work fails.
			_, gitErr := exec.LookPath("git")
			warn("git", gitErr == nil, "found",
				"not on PATH (the git tool and diff verification need it)")

			rt, err := newRuntime(cmd.Context())
			if err != nil {
				check("runtime", false, err.Error())
			} else {
				check("runtime", true, "wired")
				defer rt.Close()
			}

			// Every gateway line lives in one place, so the CLI and the tests read
			// the same checks. None of them calls a model.
			gatewayChecks(cmd.Context(), cfg, rt.Gateway, check, warn)

			g, err := telemetry.Global(rt.Store)
			if err == nil {
				check("store", true, fmt.Sprintf("%d sessions, %d tasks, %d model calls", g.Sessions, g.Tasks, g.ModelCalls))
			} else {
				check("store", false, err.Error())
			}

			check("version", true, version.String())

			failures, warnings := 0, 0
			for _, r := range results {
				switch r.Level {
				case "FAIL":
					failures++
				case "warn":
					warnings++
				}
			}
			// Warnings are named in the summary rather than folded into the
			// pass count, so making them non-fatal does not make them
			// invisible.
			fmt.Printf("\n%d of %d checks passed", len(results)-failures-warnings, len(results))
			if warnings > 0 {
				fmt.Printf(", %s", count(warnings, "warning"))
			}
			fmt.Println()
			if jsonOut {
				b, _ := jsonMarshalIndent(results)
				fmt.Println(string(b))
			}
			if failures > 0 {
				return fmt.Errorf("%d checks failed; each FAIL line above names the fix", failures)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print results as JSON")
	cmd.Flags().BoolVar(&fix, "fix", false, "offer to write the config, create the data directory and pick a combo that works")
	return cmd
}

type diagResult struct {
	Name string `json:"name"`
	// OK stays false only for a real fault, so existing consumers keep
	// working; Level distinguishes a warning from a pass.
	OK     bool   `json:"ok"`
	Level  string `json:"level"` // ok | warn | FAIL
	Detail string `json:"detail"`
}

func jsonMarshalIndent(v any) ([]byte, error) {
	return json.MarshalIndent(v, "", "  ")
}

// last4 returns the final 4 characters of s (used to mask credentials).
func last4(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[len(s)-4:]
}

// authLabel renders a human-readable label for an auth state. It never
// includes credential material.
func authLabel(s gateway.AuthState) string {
	switch s {
	case gateway.AuthOK:
		return "authenticated"
	case gateway.AuthNotRequired:
		return "auth not required"
	case gateway.AuthNotConfigured:
		return "auth required, key missing"
	case gateway.AuthRejected:
		return "key rejected"
	case gateway.AuthUnreachable:
		return "unreachable"
	case gateway.AuthMisconfigured:
		return "misconfigured"
	}
	return string(s)
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read or write the configuration file",
		Example: `  omniharness config show
  omniharness config init`,
		Long: `Show the settings this install will actually use, or write a starting file
that you can edit by hand. The key is never printed.`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:     "show",
			Short:   "Print the settings this run would use, with the key hidden",
			Example: `  omniharness config show`,
			Args:    cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := loadConfig()
				if err != nil {
					return err
				}
				// Never print secrets.
				cfg.OmniRoute.APIKey = "***"
				enc := toml.NewEncoder(os.Stdout)
				return enc.Encode(cfg)
			},
		},
		&cobra.Command{
			Use:     "init",
			Short:   "Write a starting config file you can edit",
			Example: `  omniharness config init`,
			Long: `Writes a default file to ~/.omniharness.toml, or to --config when that is
set. An existing file is not replaced.`,
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				path := configPath()
				if err := config.WriteDefault(path); err != nil {
					return err
				}
				fmt.Printf("wrote default config to %s\n", path)
				return nil
			},
		},
	)
	return cmd
}

func newPluginsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "plugins",
		Short:   "List the tools and MCP servers this machine loaded",
		Example: `  omniharness plugins`,
		Long: `Starts the configured MCP servers, then prints every tool the run can reach.
Use it to check that a server you added actually loaded.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			rt, err := newRuntime(cmd.Context())
			if err != nil {
				return err
			}
			defer rt.Close()

			// Start the configured servers before listing. Without this the
			// command printed the server list and then only the native tools,
			// so the one surface for answering "did my MCP server load, and
			// what does it give me?" could not answer it.
			loadMCPServersFromConfig(cmd.Context(), rt, cfg)

			fmt.Println("configured MCP servers:")
			if len(cfg.MCP.Servers) == 0 {
				fmt.Println("  (none — add [[mcp.servers]] entries to your config)")
			}
			// Status comes from the live client, not from the config: "it is
			// in the file" and "it started and is answering" are different
			// claims, and only the second one is worth printing.
			live := map[string]*mcp.Client{}
			for _, c := range rt.MCPClients {
				live[c.Name()] = c
			}
			for _, s := range cfg.MCP.Servers {
				status := "did not start"
				count := 0
				if c, ok := live[s.Name]; ok {
					count = len(rt.Tools.WithProvider(mcp.ProviderName(s.Name)))
					if c.Alive() {
						status = fmt.Sprintf("running, %d tool(s)", count)
					} else {
						status = "started, then exited"
					}
				}
				fmt.Printf("  %-14s %-24s %s\n", s.Name, status, s.Command+" "+strings.Join(s.Args, " "))
				if len(s.Capabilities) > 0 {
					fmt.Printf("  %-14s   declares: %s\n", "", strings.Join(s.Capabilities, ", "))
				}
			}

			fmt.Println("\nregistered tools:")
			// A tool's track record in this workspace, from recorded calls.
			// Reliability is not discoverable from a tool definition; it is only
			// knowable by having run the thing.
			record := map[string]memory.ToolStat{}
			if stats, err := memory.ToolStats(rt.Store); err == nil {
				for _, st := range stats {
					record[st.Tool] = st
				}
			}
			for _, spec := range rt.Tools.List() {
				fmt.Printf("  %-16s [%s] %s\n", spec.Name, spec.Risk, oneLine(spec.Description, 90))
				if st, ok := record[spec.Name]; ok {
					fmt.Printf("  %-16s   record: %s\n", "", st.Summary())
				}
				if len(spec.Capabilities) > 0 {
					fmt.Printf("  %-16s   provides: %s\n", "", strings.Join(capNames(spec.Capabilities), ", "))
				}
			}

			// The capability index is what a role matches a tool against, so
			// print it separately: it answers "can anything here do X?" without
			// the reader having to scan every tool.
			fmt.Println("\navailable capabilities:")
			for _, c := range rt.Tools.Capabilities() {
				var providers []string
				for _, p := range rt.Tools.WithCapability(c) {
					providers = append(providers, p.Name)
				}
				// A server with many tools would otherwise print one
				// unreadable line per capability.
				shown := providers
				suffix := ""
				if len(shown) > 6 {
					suffix = fmt.Sprintf(" (+%d more)", len(shown)-6)
					shown = shown[:6]
				}
				fmt.Printf("  %-18s %d: %s%s\n", string(c), len(providers), strings.Join(shown, ", "), suffix)
			}
			return nil
		},
	}
}

// capNames renders capabilities for display.
func capNames(in []tools.Capability) []string {
	out := make([]string, len(in))
	for i, c := range in {
		out[i] = string(c)
	}
	return out
}

// oneLine flattens a tool description for a single-line listing. Descriptions
// from an MCP server are the tool function's docstring: they routinely start
// with a newline and run to several paragraphs, which printed straight into a
// %s made every external tool look as though it had no description at all.
// Only the listing is flattened; the model still receives the full text.
func oneLine(s string, max int) string {
	flat := strings.Join(strings.Fields(s), " ")
	if max > 0 && len([]rune(flat)) > max {
		flat = string([]rune(flat)[:max-1]) + "…"
	}
	return flat
}
