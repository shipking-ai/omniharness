package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"omniharness/internal/config"
	"omniharness/internal/gateway"
)

// doctorProbeTimeout is how long one gateway check may take. A slow gateway
// must not hold the screen: the check says "timed out" and the next one runs.
const doctorProbeTimeout = 6 * time.Second

// gatewayChecks is every gateway line in `doctor`. It reads routes that cost
// nothing — health, catalog, combos, routing log, usage counters, key limits —
// and never calls a model, so a run is instant and free.
func gatewayChecks(ctx context.Context, cfg config.Config, gw *gateway.Client, check func(string, bool, string), warn func(string, bool, string, string)) {
	endpoint := strings.TrimRight(cfg.OmniRoute.Endpoint, "/")

	// 1. Is the gateway there? A dial error means it is not running; an answer
	// with a bad status means it is running and unhappy. Those are different
	// problems with different fixes.
	status, _, dur, err := probeGET(ctx, endpoint+"/api/health", "")
	switch {
	case err != nil:
		check("omniroute endpoint", false, fmt.Sprintf("%s not running (%s) — start OmniRoute, then re-run `omniharness doctor`", endpoint, shortReason(err)))
	case status == http.StatusOK:
		check("omniroute endpoint", true, fmt.Sprintf("%s HTTP 200 in %dms", endpoint, dur.Milliseconds()))
	case status == http.StatusNotFound:
		// An older gateway has no health route. It answered, so it is up.
		check("omniroute endpoint", true, fmt.Sprintf("%s answering in %dms (no /api/health route)", endpoint, dur.Milliseconds()))
	default:
		check("omniroute endpoint", false, fmt.Sprintf("%s answers with HTTP %d in %dms — check the gateway in the OmniRoute dashboard, then re-run `omniharness doctor`", endpoint, status, dur.Milliseconds()))
	}

	// 2 and 3 read one catalog call: the key verdict and the model count come
	// from the same answer, so they cannot disagree.
	keyMask := "not set"
	if cfg.OmniRoute.APIKey != "" {
		keyMask = "key_" + last4(cfg.OmniRoute.APIKey)
	}
	status, body, dur, err := probeGET(ctx, endpoint+"/v1/models", cfg.OmniRoute.APIKey)
	ids := []string{}
	switch {
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		// The gateway answered health but not the catalog in time. That is a
		// slow gateway, not a broken install, so it is a warning.
		warn("omniroute auth", false, "", fmt.Sprintf("could not ask (timed out after %s) — the catalog is slow; try again in a minute", doctorProbeTimeout))
		warn("catalog", false, "", "not read (timed out) — the catalog is slow; try again in a minute")
	case err != nil:
		check("omniroute auth", false, fmt.Sprintf("could not ask (%s) — start OmniRoute, then re-run `omniharness doctor`", shortReason(err)))
		check("catalog", false, fmt.Sprintf("not read (%s) — start OmniRoute, then re-run `omniharness doctor`", shortReason(err)))
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		if cfg.OmniRoute.APIKey == "" {
			check("omniroute auth", false, "key missing — run `omniharness setup` to paste one, or set OMNIROUTE_API_KEY")
		} else {
			check("omniroute auth", false, fmt.Sprintf("key rejected [%s] — compare OMNIROUTE_API_KEY with the key OmniRoute was started with, then re-run `omniharness doctor`", keyMask))
		}
		check("catalog", false, "not read (the gateway rejected the key) — fix the key line above, then re-run `omniharness doctor`")
	case status != http.StatusOK:
		check("omniroute auth", false, fmt.Sprintf("could not tell (HTTP %d) — check the gateway in the OmniRoute dashboard, then re-run `omniharness doctor`", status))
		check("catalog", false, fmt.Sprintf("HTTP %d in %dms — the gateway is rebuilding its catalog; try again in a minute", status, dur.Milliseconds()))
	default:
		ids = modelIDs(body)
		if cfg.OmniRoute.APIKey == "" {
			check("omniroute auth", true, "not required (no key set)")
		} else {
			check("omniroute auth", true, fmt.Sprintf("authenticated [%s] in %dms", keyMask, dur.Milliseconds()))
		}
		auto := 0
		for _, id := range ids {
			if strings.HasPrefix(id, "auto/") {
				auto++
			}
		}
		combos, cerr := gw.ListCombos(withProbeTimeout(ctx))
		switch {
		case cerr != nil:
			check("catalog", true, fmt.Sprintf("%d models, %d auto routes, combos unreadable", len(ids), auto))
		default:
			check("catalog", true, fmt.Sprintf("%d models, %d auto routes, %s", len(ids), auto, count(len(combos), "combo")))
		}
	}

	// 4. The routing log: the gateway's own record of what it routed and how it
	// went. Fractional timings decode here, which is the bug this check exists
	// to catch — a log that will not decode reads as "no routing log".
	if explain, err := gw.ExplainRouting(withProbeTimeout(ctx), 100); err != nil {
		warn("omniroute routing quality", false, "", fmt.Sprintf("routing log unreadable (%s) — this gateway may not offer /v1/explain/routing", shortReason(err)))
	} else if explain != nil {
		degraded, cold := 0, 0
		for _, q := range explain.Quality {
			switch q.Classification {
			case gateway.QualityDegraded:
				degraded++
			case gateway.QualityCold:
				cold++
			}
		}
		okDetail := fmt.Sprintf("%s tracked, none degraded, fractional timings decoded", count(len(explain.Quality), "model"))
		warnDetail := fmt.Sprintf("%s tracked, %s degraded, %s untested", count(len(explain.Quality), "model"), count(degraded, "model"), count(cold, "model"))
		warn("omniroute routing quality", degraded == 0, okDetail, warnDetail)
	}

	// 5. Usage: a counter per connection, with the plan name when it answers.
	conns, cerr := gw.ListProviders(withProbeTimeout(ctx))
	switch {
	case cerr != nil:
		warn("usage endpoint", false, "", fmt.Sprintf("could not list connections (%s) — check the key with `omniharness doctor --fix`", shortReason(cerr)))
	case len(conns) == 0:
		warn("usage endpoint", false, "", "no connections to read — add one in OmniRoute, then re-run `omniharness doctor`")
	default:
		u, uerr := gw.Usage(withProbeTimeout(ctx), conns[0].ID)
		switch {
		case uerr != nil:
			warn("usage endpoint", false, "", fmt.Sprintf("%s refused (%s) — this gateway may not offer /api/usage; `omniharness usage` will print nothing", conns[0].Name, shortReason(uerr)))
		case u == nil:
			warn("usage endpoint", false, "", fmt.Sprintf("%s has no usage route — this gateway does not offer /api/usage", conns[0].Name))
		default:
			detail := u.Headroom()
			if detail == "" {
				detail = "no quota reported"
			}
			name := conns[0].Name
			if u.Plan != "" {
				name += " (" + u.Plan + ")"
			}
			check("usage endpoint", true, fmt.Sprintf("%d connections, %s: %s", len(conns), name, detail))
		}
	}

	// 6. Key limits: money ceilings on this key. This gateway ships with none,
	// by design, so "none set" is a fact, not a warning.
	limits, lerr := gw.KeyLimits(withProbeTimeout(ctx))
	switch {
	case lerr != nil:
		warn("key limits", false, "", fmt.Sprintf("could not read (%s) — this gateway may not offer /api/keys", shortReason(lerr)))
	case limits == nil || !limits.UsageLimitEnabled:
		check("key limits", true, "none set (this gateway has no ceiling by design)")
	default:
		check("key limits", true, fmt.Sprintf("daily %s, weekly %s", moneyOrNone(limits.DailyLimitUSD), moneyOrNone(limits.WeeklyLimitUSD)))
	}
}

// withProbeTimeout gives one check its own short budget.
func withProbeTimeout(ctx context.Context) context.Context {
	c, cancel := context.WithTimeout(ctx, doctorProbeTimeout)
	// The caller runs one check at a time and returns at once, so the timer is
	// left to expire with the check rather than held for the whole report.
	_ = cancel
	return c
}

// probeGET asks one route and reports the status, the body and how long it
// took. A timeout is an error, so the caller can say "timed out" and move on.
func probeGET(ctx context.Context, url, key string) (int, []byte, time.Duration, error) {
	cctx, cancel := context.WithTimeout(ctx, doctorProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, 0, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, time.Since(start), err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, body, time.Since(start), nil
}

// modelIDs reads the ids out of a catalog answer. A body that will not decode
// counts as no models rather than an error: the status already said it answered.
func modelIDs(body []byte) []string {
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil
	}
	ids := make([]string, 0, len(out.Data))
	for _, d := range out.Data {
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	return ids
}

// moneyOrNone prints a money limit, or says there is none.
func moneyOrNone(v *float64) string {
	if v == nil {
		return "none set"
	}
	return fmt.Sprintf("$%.2f", *v)
}
