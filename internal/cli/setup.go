package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"omniharness/internal/combo"
	"omniharness/internal/config"
	"omniharness/internal/gateway"
	"omniharness/internal/runtime"
	"omniharness/internal/tui"
)

// pickModel is the picker, replaceable in tests: a picker needs a terminal, and
// the rest of setup does not.
var pickModel = tui.PickModel

// newSetupCmd builds `omniharness setup`: one screen from a fresh install to a
// working model, with one real call to prove it.
func newSetupCmd() *cobra.Command {
	var overwrite bool
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Set up this machine in one screen",
		Example: `  omniharness setup
  omniharness setup --overwrite`,
		Long: `Finds OmniRoute, asks for a key only when the gateway refuses one, lets you pick
a model, proves the choice with one cheap call, and writes the config last. An
existing config is never replaced without a yes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSetup(cmd.Context(), os.Stdin, os.Stdout, configPath(), overwrite)
		},
	}
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "replace an existing config without asking")
	return cmd
}

// runSetup is the whole first run: gateway, key, model, one proving call, then
// the config. Every failure is one sentence and one action.
func runSetup(ctx context.Context, in io.Reader, out io.Writer, path string, overwrite bool) error {
	reader := bufio.NewReader(in)
	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("the config at %s cannot be read — fix it or delete it, then run `omniharness setup` again", path)
	}

	// An existing config is the person's own work. Ask before touching it.
	if _, statErr := os.Stat(path); statErr == nil && !overwrite {
		fmt.Fprintf(out, "a config already exists at %s\n", path)
		fmt.Fprint(out, "replace it? [y/N] ")
		answer, _ := reader.ReadString('\n')
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "y") {
			fmt.Fprintln(out, "kept your config — nothing changed")
			return nil
		}
	}

	endpoint := cfg.OmniRoute.Endpoint
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128"
		cfg.OmniRoute.Endpoint = endpoint
	}

	// 1. Is the gateway there? /api/health is the route this gateway answers.
	if err := gatewayHealth(ctx, endpoint); err != nil {
		return fmt.Errorf("OmniRoute is not answering at %s — start it, then run `omniharness setup` again", endpoint)
	}

	// 2. A key only when the gateway refuses one.
	key := cfg.OmniRoute.APIKey
	gw := gateway.New(endpoint, cfg.OmniRoute.Timeout, key)
	// Ask only when the gateway refuses. A gateway with REQUIRE_API_KEY off
	// answers the catalog without a key, and a person with no key yet should
	// not be sent looking for one they do not need.
	refused, probeErr := catalogRefused(ctx, endpoint, key)
	if probeErr != nil {
		return fmt.Errorf("OmniRoute did not answer its model list (%s) — check the gateway in the OmniRoute dashboard, then run `omniharness setup` again", shortReason(probeErr))
	}
	if refused {
		fmt.Fprintf(out, "OmniRoute at %s needs an API key\n", endpoint)
		fmt.Fprint(out, "paste it (it is not echoed): ")
		typed, readErr := readSecret(in)
		fmt.Fprintln(out)
		if readErr != nil {
			return fmt.Errorf("could not read the key — run `omniharness setup` again in a terminal")
		}
		typed = strings.TrimSpace(typed)
		if typed == "" {
			return fmt.Errorf("no key given — copy one from the OmniRoute dashboard under Keys, then run `omniharness setup` again")
		}
		key = typed
		cfg.OmniRoute.APIKey = key
		gw = gateway.New(endpoint, cfg.OmniRoute.Timeout, key)
		if still, err := catalogRefused(ctx, endpoint, key); err != nil || still {
			return fmt.Errorf("OmniRoute refused that key — copy the key again from the OmniRoute dashboard under Keys")
		}
	}

	// 3. The catalog must answer before a model can be chosen.
	if _, err := gw.ListCatalog(ctx); err != nil {
		return fmt.Errorf("OmniRoute did not return its model list (%s) — check the gateway in the OmniRoute dashboard, then run `omniharness setup` again", shortReason(err))
	}

	// 4. One step: the picker, with the default highlighted. The picker gets
	// an empty config path so it only returns the choice: the config is
	// written once, after the proving call below succeeds.
	rt, err := runtime.New(cfg, runtime.Options{Gateway: gw})
	if err != nil {
		return fmt.Errorf("could not start the harness (%s) — run `omniharness doctor` for the detail", shortReason(err))
	}
	defer rt.Close()
	// The picker reads keys from the terminal. In a pipe it would wait for a
	// key that never comes, so say so instead of hanging.
	if in == os.Stdin && !isTerminal(os.Stdin) {
		return fmt.Errorf("the model picker needs a terminal — run `omniharness setup` in a terminal")
	}
	fmt.Fprintln(out, "pick a model — enter accepts the highlighted one, esc cancels")
	chosen, err := pickModel(ctx, cfg, rt, "")
	if err != nil {
		return fmt.Errorf("the picker could not open (%s) — run `omniharness setup` again in a terminal", shortReason(err))
	}
	if chosen == "" {
		return fmt.Errorf("no model chosen — run `omniharness setup` again when you are ready")
	}

	// 5. Prove it with one real, cheap call. Nothing is written before this.
	proveCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	resp, err := gw.Chat(proveCtx, gateway.ChatRequest{
		Model:     chosen,
		Messages:  []gateway.Message{{Role: "user", Content: "Say pong"}},
		MaxTokens: 8,
	})
	if err != nil {
		return fmt.Errorf("%s did not answer (%s) — pick another model with `omniharness setup`", chosen, shortReason(err))
	}
	route := chosen
	if resp.Provider != "" {
		route += " via " + resp.Provider
	}
	if resp.Strategy != "" {
		route += " · " + resp.Strategy
	}
	fmt.Fprintf(out, "model    %s\n", route)

	// 6. Write the config last, and only now.
	cfg.Models.Default = chosen
	cfg.Models.Capabilities = nil
	if err := cfg.Save(path); err != nil {
		return fmt.Errorf("the model works but the config could not be written to %s — check the folder is writable", path)
	}
	plan := ""
	if u, uerr := gw.Usage(ctx, firstConnection(ctx, gw)); uerr == nil && u != nil {
		plan = u.Plan
	}
	summary := endpoint
	if plan != "" {
		summary += " · " + plan
	}
	summary += " · " + chosen
	fmt.Fprintf(out, "gateway  %s\n", summary)
	fmt.Fprintf(out, "config   %s\n", path)
	fmt.Fprintln(out, "ready — run `omniharness run \"your first task\"`")
	return nil
}

// catalogRefused asks the catalog with the key at hand and says whether the
// gateway refused it. It goes over plain HTTP because the client will not call
// without a key, and the point here is to find out whether one is needed.
func catalogRefused(ctx context.Context, endpoint, key string) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/v1/models", nil)
	if err != nil {
		return false, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return true, nil
	}
	return false, nil
}

// gatewayHealth asks the one route this gateway answers for liveness.
func gatewayHealth(ctx context.Context, endpoint string) error {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health %d", resp.StatusCode)
	}
	return nil
}

// firstConnection names the connection whose plan is shown, or "" when the
// gateway lists none.
func firstConnection(ctx context.Context, gw *gateway.Client) string {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	providers, err := gw.ListProviders(cctx)
	if err != nil || len(providers) == 0 {
		return ""
	}
	return providers[0].ID
}

// describeChoice is the one line setup ends with.
func describeChoice(endpoint, plan, model string) string {
	parts := []string{endpoint}
	if plan != "" {
		parts = append(parts, plan)
	}
	return strings.Join(append(parts, model), " · ")
}

var _ = combo.IsAuto
