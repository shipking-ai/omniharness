package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"omniharness/internal/runtime"
	"omniharness/internal/task"
	"omniharness/internal/telemetry"
)

func newResumeCmd() *cobra.Command {
	var (
		headless bool
		jsonOut  bool
		taskID   string
		model    string
	)
	cmd := &cobra.Command{
		Use:   "resume <session>",
		Short: "Pick a session up again at its last task",
		Example: `  omniharness resume ses_9f2c1d7a
  omniharness resume ses_9f2c1d7a --task tsk_44b1`,
		Long: `Resumes the most recent task of a session. The task's profile, strategy and
artifacts are reused; agents continue from the stored transcript.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			// Same as `run`: this run only, never the file.
			cfg, err = applyModelOverride(cmd.Context(), cfg, model)
			if err != nil {
				return err
			}
			rt, err := runtime.New(cfg, runtime.Options{})
			if err != nil {
				return err
			}
			defer rt.Close()
			installApprover(rt, rootOpts.Yes)
			if err := ensureAuth(cmd.Context(), rt, cfg, authPrompter{interactive: isTerminal(os.Stdin), stdin: os.Stdin}); err != nil {
				return err
			}

			ss, err := rt.Store.GetSession(args[0])
			if err != nil {
				return fmt.Errorf("session %q not found: %w — run `omniharness sessions` to list them", args[0], err)
			}
			tasks, err := rt.Store.TasksBySession(ss.ID)
			if err != nil {
				return err
			}
			if len(tasks) == 0 {
				return fmt.Errorf("session %q has no tasks to resume — start one with `omniharness run --session %s \"<prompt>\"`", ss.ID, ss.ID)
			}
			tsk := tasks[0]
			if taskID != "" {
				for _, t := range tasks {
					if t.ID == taskID {
						tsk = t
						break
					}
				}
			}

			prog := newProgress(os.Stderr, !headless && isTerminal(os.Stderr), false)
			sum := newRunSummary()
			stop := streamProgress(rt, ss.ID, prog, sum)
			defer stop()

			resumed, err := rt.RunTask(cmd.Context(), ss.ID, tsk.Spec.Prompt, runtime.RunOptions{
				TaskID:     tsk.ID,
				ApproveAll: rootOpts.Yes,
			})
			if err != nil {
				return gatewayFault(err, cfg.Models.Default, cfg.OmniRoute.Endpoint)
			}
			if jsonOut {
				return printTaskJSON(resumed)
			}
			printTaskResult(resumed)
			// A resumed run ends the same way a fresh one does. Leaving the
			// summary off made the second run of a session the only one with no
			// elapsed, files or resume line to work from.
			sum.quota = quotaNote(cmd.Context(), rt)
			sum.print(os.Stdout, ss.ID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&headless, "headless", false, "print progress to stderr instead of using the TUI")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the task result as JSON")
	cmd.Flags().StringVar(&taskID, "task", "", "resume a specific task id instead of the newest")
	cmd.Flags().StringVar(&model, "model", "", "route this run through <id> for this run only (not saved)")
	return cmd
}

func newSessionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sessions",
		Short: "List the sessions on this machine, newest first",
		Example: `  omniharness sessions
  omniharness sessions --json`,
		Long: `Shows each session with its tasks and what they cost, when the gateway priced
them. The id is the one resume and log take.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := newRuntime(cmd.Context())
			if err != nil {
				return err
			}
			defer rt.Close()
			sessions, err := rt.ListSessions(50)
			if err != nil {
				return err
			}
			if len(sessions) == 0 {
				fmt.Println("no sessions yet")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tSTATUS\tTITLE\tTASKS\tTOKENS\tCOST\tCREATED")
			for _, ss := range sessions {
				tasks, _ := rt.Store.TasksBySession(ss.ID)
				m, _ := telemetry.ForSession(rt.Store, ss.ID)
				fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t$%.4f\t%s\n",
					shortID(ss.ID), ss.Status, truncate(ss.Title, 40), len(tasks),
					m.TokensIn+m.TokensOut, m.CostUSD, ss.CreatedAt.Local().Format("2006-01-02 15:04"))
			}
			return w.Flush()
		},
	}
}

func newLogCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "log <session>",
		Short:   "Print everything one session did, in order",
		Example: `  omniharness log ses_9f2c1d7a`,
		Long: `Reads the saved event log for a session and prints it in order, one line per
event. This is the record a run leaves behind; nothing here is regenerated.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := newRuntime(cmd.Context())
			if err != nil {
				return err
			}
			defer rt.Close()
			evs, err := rt.SessionEvents(args[0], 5000)
			if err != nil {
				return fmt.Errorf("load events: %w", err)
			}
			if len(evs) == 0 {
				fmt.Println("no events for this session")
				return nil
			}
			for _, e := range evs {
				fmt.Printf("%s %-24s %s\n", e.Time.Local().Format("15:04:05.000"), e.Type, compactPayload(e.Data))
			}
			return nil
		},
	}
}

func compactPayload(data json.RawMessage) string {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return string(data)
	}
	b, _ := json.Marshal(m)
	if len(b) > 200 {
		return string(b[:200]) + "…"
	}
	return string(b)
}

var _ = task.StatusCompleted
var _ = time.Now
