package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"omniharness/internal/combo"
	"omniharness/internal/config"
)

// fixAction is one change `doctor --fix` can make, with the words that say what
// it does. The label is what the person reads before saying yes, so it names a
// path or a combo, never a category of change.
type fixAction struct {
	label string
	apply func() error
}

// planDoctorFix decides what is worth changing and touches nothing. Two rules
// shape it: nothing here spends money or starts a run, and nothing changes the
// routing when the catalog could not be read — a gateway that is down is not
// evidence that the configured combo is wrong.
func planDoctorFix(ctx context.Context, cfg config.Config, path string) []fixAction {
	var actions []fixAction

	if _, err := os.Stat(path); err != nil {
		actions = append(actions, fixAction{
			label: fmt.Sprintf("write a default config to %s", path),
			apply: func() error { return config.WriteDefault(path) },
		})
	}

	if _, err := os.Stat(cfg.Persistence.Dir); err != nil {
		dir := cfg.Persistence.Dir
		actions = append(actions, fixAction{
			label: fmt.Sprintf("create the data directory %s", dir),
			apply: func() error { return os.MkdirAll(dir, 0o755) },
		})
	}

	if pick, ok := comboToFix(ctx, cfg); ok {
		actions = append(actions, fixAction{
			label: fmt.Sprintf("set the model combo from %q to %q, which the catalog offers", cfg.Models.Default, pick),
			apply: func() error { return setDefaultCombo(path, pick) },
		})
	}

	return actions
}

// persistenceDirCheck reports the data directory without touching it. It is a
// separate function so the read-only promise can be tested: `doctor` once
// created this directory on its way through the report.
func persistenceDirCheck(dir string) diagResult {
	if _, err := os.Stat(dir); err != nil {
		return diagResult{Name: "persistence dir", Level: "FAIL",
			Detail: dir + " does not exist — run `omniharness doctor --fix`"}
	}
	return diagResult{Name: "persistence dir", Level: "ok", Detail: dir}
}

// comboToFix reports a combo the catalog offers when the configured one is not
// in it. It asks the live list only: the built-in fallback list cannot say
// whether the configured id works on this account.
func comboToFix(ctx context.Context, cfg config.Config) (string, bool) {
	opts, live, err := comboCatalog(ctx, cfg)
	if err != nil || !live || len(opts) == 0 {
		return "", false
	}
	for _, o := range opts {
		if o.ID == cfg.Models.Default {
			return "", false
		}
	}
	// An auto/* combo resolves to whatever is provisioned, so it is the
	// choice least likely to be wrong again on the next run.
	for _, o := range opts {
		if combo.IsAuto(o.ID) {
			return o.ID, true
		}
	}
	return opts[0].ID, true
}

// setDefaultCombo writes one combo into the config file, leaving every other
// line as it was.
func setDefaultCombo(path, id string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	cfg.Models.Default = id
	return cfg.Save(path)
}

// runDoctorFix prints the plan, asks, and only then writes. A person reading it
// sees every change before any of it happens.
func runDoctorFix(ctx context.Context, cfg config.Config, path string, in io.Reader, out io.Writer, assumeYes bool) error {
	actions := planDoctorFix(ctx, cfg, path)
	if len(actions) == 0 {
		fmt.Fprintln(out, "doctor --fix")
		fmt.Fprintln(out, "nothing to fix — the config, the data directory and the model combo all look right")
		fmt.Fprintln(out, "\nnext:  omniharness start")
		return nil
	}

	// The heading states the size of the plan, so the count is read before the
	// list rather than added up from it. "would change" is deliberate: nothing
	// has happened yet at this point.
	fmt.Fprintf(out, "doctor --fix · would change %s\n", count(len(actions), "thing"))
	for i, a := range actions {
		fmt.Fprintf(out, "  %d. %s\n", i+1, a.label)
	}
	fmt.Fprintln(out, "\nNo run starts, and no model call is made.")

	if !assumeYes {
		fmt.Fprint(out, "\nApply these changes? [y/N] ")
		if !confirm(in) {
			fmt.Fprintln(out, "\nnothing was changed")
			return nil
		}
	}

	fmt.Fprintln(out)
	for _, a := range actions {
		if err := a.apply(); err != nil {
			return fmt.Errorf("%s: %w", a.label, err)
		}
		fmt.Fprintf(out, "done   %s\n", a.label)
	}
	fmt.Fprintln(out, "\nnext:  omniharness start")
	return nil
}

// confirm reads one answer. Anything but y is a no: this prompt is the last
// thing between a person and a changed config file, so silence is a no.
func confirm(in io.Reader) bool {
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
