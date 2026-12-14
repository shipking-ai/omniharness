package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"omniharness/internal/gateway"
	"omniharness/internal/runtime"
)

// usageLine is the one short line the summary shows, from the shared scan.
func usageLine(rows []gateway.Row, limits *gateway.KeyLimits) string {
	return gateway.HeadroomAcross(rows, limits)
}

// trimNumber prints a measured number without a needless fraction.
func trimNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// quotaNote reads the quota once, for the summary. A gateway that does not
// answer yields "", and the summary prints no quota line at all.
func quotaNote(ctx context.Context, rt *runtime.Runtime) string {
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	providers, err := rt.Gateway.ListProviders(cctx)
	if err != nil || len(providers) == 0 {
		return ""
	}
	rows := gateway.ScanUsage(cctx, rt.Gateway, providers, 2*time.Second, 16)
	limits, _ := rt.Gateway.KeyLimits(cctx)
	return usageLine(rows, limits)
}

// newUsageCmd builds `omniharness usage`: what each connection has left.
func newUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "usage",
		Short:   "Show what each connection has left",
		Example: `  omniharness usage`,
		Long: `Reads OmniRoute's own usage endpoint for every connection and prints the plan,
the chat and completion quota, the credit balance when it is a real number, and
the reset date. This gateway reports quota, not money: there is no spend figure
here, and none is invented.`,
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
			ctx, cancel := context.WithTimeout(cmd.Context(), 60*time.Second)
			defer cancel()
			providers, err := rt.Gateway.ListProviders(ctx)
			if err != nil {
				return gatewayFault(err, "", cfg.OmniRoute.Endpoint)
			}
			if len(providers) == 0 {
				fmt.Println("no connections on this gateway")
				return nil
			}
			fmt.Println("usage")
			rows := gateway.ScanUsage(ctx, rt.Gateway, providers, 8*time.Second, 12)
			read := 0
			for _, r := range rows {
				if r.Usage == nil {
					reason := "no usage reported"
					if r.Err != nil {
						reason = shortReason(r.Err)
					}
					fmt.Printf("%-14s %s\n", r.Provider, "not readable: "+reason)
					continue
				}
				read++
				fmt.Printf("%-14s %s\n", r.Provider, describeUsage(r.Usage))
			}
			if limits, err := rt.Gateway.KeyLimits(ctx); err == nil {
				if money := limits.Money(); money != "" {
					fmt.Printf("\nkey limit: %s\n", money)
				}
			}
			if read == 0 {
				fmt.Println("\nno connection reported usage — this gateway may not offer /api/usage")
			}
			return nil
		},
	}
}

// describeUsage is one connection on one line: plan, the two quotas, credits
// when they are a real number, and when the plan resets.
func describeUsage(u *gateway.ConnectionUsage) string {
	var parts []string
	if u.Plan != "" {
		parts = append(parts, u.Plan)
	}
	for _, name := range u.QuotaNames() {
		q := u.Quotas[name]
		switch {
		case q.Unlimited:
			parts = append(parts, name+" unlimited")
		case q.Total != nil:
			used := 0.0
			if q.Used != nil {
				used = *q.Used
			}
			parts = append(parts, fmt.Sprintf("%s %s/%s", name, trimNumber(used), trimNumber(*q.Total)))
		}
	}
	if u.ResetDate != "" {
		parts = append(parts, "resets "+u.ResetDate)
	}
	if len(parts) == 0 {
		return "no quota reported"
	}
	return strings.Join(parts, "  ")
}

// shortReason turns a gateway error into a few words for one line. A raw
// "Get http://127.0.0.1:20128/api/usage/9f4b…" is noise in a list of 66 rows.
func shortReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	var ge *gateway.Error
	if errors.As(err, &ge) {
		switch ge.Kind {
		case gateway.KindNetwork, gateway.KindTimeout:
			return "timed out"
		case gateway.KindBadRequest:
			return "no usage route"
		}
		return fmt.Sprintf("%s (http %d)", ge.Kind, ge.Status)
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return truncate(msg, 70)
}
