package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Quota is one counter from GET /api/usage/{connectionId}. Every number is a
// pointer to a float: the live gateway sends integers for chat and completions
// and fractions for credits and speed, and reading them as int64 is exactly how
// the routing log broke. Absent stays nil so the UI can print nothing.
type Quota struct {
	Used             *float64 `json:"used"`
	Total            *float64 `json:"total"`
	Remaining        *float64 `json:"remaining"`
	RemainingPercent *float64 `json:"remainingPercentage"`
	ResetAt          string   `json:"resetAt"`
	Unlimited        bool     `json:"unlimited"`
	DisplayName      string   `json:"displayName"`
	CreditsUsed      *float64 `json:"creditsUsed"`
	FractionReported bool     `json:"fractionReported"`
}

// Speed is what the gateway measured for this connection. Optional.
type Speed struct {
	AvgTps    float64 `json:"avgTps"`
	LastTps   float64 `json:"lastTps"`
	MedianTps float64 `json:"medianTps"`
	AvgTtftMs float64 `json:"avgTtftMs"`
	Samples   int     `json:"samples"`
}

// Usage is one connection's plan and remaining quota.
type ConnectionUsage struct {
	Plan              string           `json:"plan"`
	ResetDate         string           `json:"resetDate"`
	TokenBasedBilling bool             `json:"tokenBasedBilling"`
	Quotas            map[string]Quota `json:"quotas"`
	Speed             Speed            `json:"speed"`
}

// KeyLimits is what the gateway allows this key per day and per week. These are
// money limits, and they are off unless an operator set them.
type KeyLimits struct {
	Found             bool
	UsageLimitEnabled bool
	DailyLimitUSD     *float64
	WeeklyLimitUSD    *float64
}

// Usage reads one connection's plan and quota. A 404 is "this gateway has no
// usage endpoint for that connection", not an error: nil, nil.
func (c *Client) Usage(ctx context.Context, connectionID string) (*ConnectionUsage, error) {
	if strings.TrimSpace(connectionID) == "" {
		return nil, nil
	}
	url := c.endpoint + "/api/usage/" + connectionID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "read usage: %v", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "usage %s", connectionID)
	}
	var out ConnectionUsage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, c.errf(KindBadRequest, 0, "decode usage: %v", err)
	}
	return &out, nil
}

// KeyLimits reads the money limits on this key. The keys endpoint lists every
// key, so the one this client holds is found by value, then by prefix; with no
// match nothing is reported rather than somebody else's limit.
func (c *Client) KeyLimits(ctx context.Context) (*KeyLimits, error) {
	if c.apiKey == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/keys", nil)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "%v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, c.errf(KindNetwork, 0, "read keys: %v", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.errf(Classify(resp.StatusCode), resp.StatusCode, "keys")
	}
	var doc struct {
		Keys []struct {
			Key               string   `json:"key"`
			KeyPrefix         string   `json:"keyPrefix"`
			UsageLimitEnabled bool     `json:"usageLimitEnabled"`
			DailyLimitUSD     *float64 `json:"dailyUsageLimitUsd"`
			WeeklyLimitUSD    *float64 `json:"weeklyUsageLimitUsd"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, c.errf(KindBadRequest, 0, "decode keys: %v", err)
	}
	prefix := c.apiKey
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	for _, k := range doc.Keys {
		if k.Key == c.apiKey || (k.KeyPrefix != "" && strings.HasPrefix(c.apiKey, k.KeyPrefix)) ||
			(k.KeyPrefix == "" && strings.HasPrefix(k.Key, prefix)) {
			return &KeyLimits{
				Found:             true,
				UsageLimitEnabled: k.UsageLimitEnabled,
				DailyLimitUSD:     k.DailyLimitUSD,
				WeeklyLimitUSD:    k.WeeklyLimitUSD,
			}, nil
		}
	}
	return &KeyLimits{}, nil
}

// QuotaNames lists the quota names the UI knows, in a stable order.
func (u *ConnectionUsage) QuotaNames() []string {
	names := make([]string, 0, len(u.Quotas))
	for name := range u.Quotas {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return quotaRank(names[i]) < quotaRank(names[j]) || (quotaRank(names[i]) == quotaRank(names[j]) && names[i] < names[j])
	})
	return names
}

func quotaRank(name string) int {
	switch name {
	case "chat":
		return 0
	case "completions":
		return 1
	case "ai_credits":
		return 2
	}
	return 3
}

// Tightest returns the quota closest to running out: the smallest remaining
// percentage among quotas that report a real total. A quota that is unlimited
// is never tight, and a quota with no total proves nothing, so neither wins.
func (u *ConnectionUsage) Tightest() (string, Quota, bool) {
	best := ""
	var bestQ Quota
	bestPct := 0.0
	for name, q := range u.Quotas {
		if q.Unlimited || q.Total == nil || q.RemainingPercent == nil {
			continue
		}
		if best == "" || *q.RemainingPercent < bestPct {
			best, bestQ, bestPct = name, q, *q.RemainingPercent
		}
	}
	return best, bestQ, best != ""
}

// Headroom is the one short line the footer and the summary show: the quota
// closest to running out, plus the credit balance when it is a real number.
// It returns "" when this gateway measured nothing — an absent line says "not
// reported", where "$0.000" would read as a measured zero.
func (u *ConnectionUsage) Headroom() string {
	if u == nil {
		return ""
	}
	var parts []string
	if name, q, ok := u.Tightest(); ok {
		used, total := "?", "?"
		if q.Used != nil {
			used = trimFloat(*q.Used)
		}
		if q.Total != nil {
			total = trimFloat(*q.Total)
		}
		parts = append(parts, fmt.Sprintf("quota %s %s/%s", name, used, total))
	}
	if credits, ok := u.Quotas["ai_credits"]; ok {
		if credits.Unlimited {
			parts = append(parts, "ai_credits unlimited")
		} else if credits.Total != nil {
			used := 0.0
			if credits.Used != nil {
				used = *credits.Used
			}
			parts = append(parts, fmt.Sprintf("ai_credits %s/%s", trimFloat(used), trimFloat(*credits.Total)))
		}
	}
	return strings.Join(parts, " · ")
}

// Money is the key's daily and weekly limit as money. Empty when the gateway
// set neither, so the caller prints nothing rather than a limit of zero.
func (l *KeyLimits) Money() string {
	if l == nil || !l.Found || !l.UsageLimitEnabled {
		return ""
	}
	var parts []string
	if l.DailyLimitUSD != nil {
		parts = append(parts, fmt.Sprintf("daily $%.2f", *l.DailyLimitUSD))
	}
	if l.WeeklyLimitUSD != nil {
		parts = append(parts, fmt.Sprintf("weekly $%.2f", *l.WeeklyLimitUSD))
	}
	return strings.Join(parts, " · ")
}

// trimFloat prints a measured number without a needless fraction: 200 stays
// 200, 12.5 stays 12.5.
func trimFloat(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// Row is one connection's quota, or why it could not be read.
type Row struct {
	Provider string
	Usage    *ConnectionUsage
	Err      error
}

// ScanUsage reads the quota of every connection, a few at a time. A connection
// that refuses is one row with its reason: this gateway has 66 connections and
// most are not configured, which is not a failure of the command.
func ScanUsage(ctx context.Context, c *Client, providers []Provider, timeout time.Duration, workers int) []Row {
	if workers < 1 {
		workers = 1
	}
	rows := make([]Row, len(providers))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(i int, p Provider) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			u, err := c.Usage(cctx, p.ID)
			rows[i] = Row{Provider: p.Name, Usage: u, Err: err}
		}(i, p)
	}
	wg.Wait()
	return rows
}

// HeadroomAcross is the one short line the summary and the footer show: the
// quota closest to running out across the connections that answered, the credit
// balance when it is a real number, and the key's money limit when one is set.
// Empty when the gateway measured nothing.
func HeadroomAcross(rows []Row, limits *KeyLimits) string {
	best := ""
	var bestPct float64
	for _, r := range rows {
		if r.Usage == nil {
			continue
		}
		name, q, ok := r.Usage.Tightest()
		if !ok {
			continue
		}
		if best == "" || *q.RemainingPercent < bestPct {
			bestPct = *q.RemainingPercent
			used, total := "?", "?"
			if q.Used != nil {
				used = trimFloat(*q.Used)
			}
			if q.Total != nil {
				total = trimFloat(*q.Total)
			}
			best = fmt.Sprintf("quota %s %s/%s", name, used, total)
		}
	}
	var parts []string
	if best != "" {
		parts = append(parts, best)
	}
	for _, r := range rows {
		if r.Usage == nil {
			continue
		}
		if c, ok := r.Usage.Quotas["ai_credits"]; ok {
			if c.Unlimited {
				parts = append(parts, "ai_credits unlimited")
			} else if c.Total != nil {
				used := 0.0
				if c.Used != nil {
					used = *c.Used
				}
				parts = append(parts, fmt.Sprintf("ai_credits %s/%s", trimFloat(used), trimFloat(*c.Total)))
			}
			break
		}
	}
	if money := limits.Money(); money != "" {
		parts = append(parts, money)
	}
	return strings.Join(parts, " · ")
}
