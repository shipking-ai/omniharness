package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"omniharness/internal/combo"
	"omniharness/internal/config"
	"omniharness/internal/gateway"
)

// applyModelOverride returns cfg with `--model` applied for one run. The file
// is never written, so the saved combo is what the next run uses.
//
// An id the gateway does not list is refused here, before the run spends
// anything, in one plain sentence. The alternative was a repair loop and a
// failed task whose reason was an HTTP status. An auto/* id is always
// accepted: the catalog can lag a combo that was just configured. A gateway
// that does not answer proves nothing about the id, so the run goes ahead and
// reports the gateway itself.
func applyModelOverride(ctx context.Context, cfg config.Config, id string) (config.Config, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return cfg, nil
	}
	if !combo.IsAuto(id) && !strings.Contains(id, "/") {
		return cfg, fmt.Errorf("%q is not a model id — use provider/model (for example openai/gpt-5) or an auto/* combo (for example auto/cheap)", id)
	}
	if !combo.IsAuto(id) {
		gw := gateway.New(cfg.OmniRoute.Endpoint, cfg.OmniRoute.Timeout, cfg.OmniRoute.APIKey)
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if ids, err := gw.ListCatalog(cctx); err == nil {
			found := false
			for _, have := range ids {
				if have == id {
					found = true
					break
				}
			}
			if !found {
				return cfg, fmt.Errorf("the gateway does not list model %q — run `omniharness stack` to see what it offers", id)
			}
		}
	}
	cfg.Models.Default = id
	// A capability entry beats the default, so the profile that asks for
	// "coding" kept sending the run to the configured coding model: with
	// `--model auto/cheap` the agent still asked auto/best-coding. One model
	// for one run means every profile uses it.
	cfg.Models.Capabilities = nil
	return cfg, nil
}
