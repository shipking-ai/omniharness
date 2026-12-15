package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"omniharness/internal/config"
	"omniharness/internal/gateway"
)

// doctorStub is a gateway whose every route can be told what to do: answer,
// refuse, 404, 503 or hang. It records every path it was asked for, which is
// how a test proves doctor never called a model.
type doctorStub struct {
	health, models, combos, routing, usage, keys, providers int
	delay                                                   time.Duration

	mu       sync.Mutex
	requests []string
}

func (s *doctorStub) hit(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, path)
}

func (s *doctorStub) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func (s *doctorStub) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	route := func(path string, status int, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			s.hit(r.URL.Path)
			if s.delay > 0 && path == "/v1/models" {
				select {
				case <-time.After(s.delay):
				case <-r.Context().Done():
					return
				}
			}
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		})
	}
	route("/api/health", s.health, `{"status":"ok"}`)
	route("/v1/models", s.models, `{"data":[{"id":"auto/best-free"},{"id":"auto/cheap"},{"id":"fake/m1"}]}`)
	route("/v1/combos", s.combos, `{"data":[{"name":"auto/best-free"},{"name":"auto/cheap"}]}`)
	route("/v1/explain/routing", s.routing, `{"quality":[{"model":"fake/m1","classification":"healthy","ttftMs":812.5,"itlMs":12.25}]}`)
	route("/api/usage/c1", s.usage, `{"plan":"Copilot Free","quotas":{"chat":{"used":0,"total":200,"remainingPercentage":100}}}`)
	route("/api/keys", s.keys, `{"keys":[{"key":"sk-test-1234","usageLimitEnabled":true,"dailyUsageLimitUsd":5,"weeklyUsageLimitUsd":null}]}`)
	route("/api/providers", s.providers, `{"connections":[{"id":"c1","provider":"github","isActive":true}]}`)
	return httptest.NewServer(mux)
}

// runGatewayChecks runs the gateway block against the stub and returns the lines as
// "level name detail".
func runGatewayChecks(t *testing.T, srv *httptest.Server, key string) []string {
	t.Helper()
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = srv.URL
	cfg.OmniRoute.APIKey = key
	gw := gateway.New(srv.URL, 5*time.Second, key)
	var lines []string
	check := func(name string, ok bool, detail string) {
		level := "ok"
		if !ok {
			level = "FAIL"
		}
		lines = append(lines, level+" "+name+" "+detail)
	}
	warn := func(name string, ok bool, okDetail, warnDetail string) {
		if ok {
			lines = append(lines, "ok "+name+" "+okDetail)
			return
		}
		lines = append(lines, "warn "+name+" "+warnDetail)
	}
	gatewayChecks(context.Background(), cfg, gw, check, warn)
	return lines
}

func findLine(t *testing.T, lines []string, name string) string {
	t.Helper()
	for _, l := range lines {
		if strings.Contains(l, " "+name+" ") {
			return l
		}
	}
	t.Fatalf("no %q line in:\n%s", name, strings.Join(lines, "\n"))
	return ""
}

func assertNoModelCall(t *testing.T, asked []string) {
	t.Helper()
	for _, p := range asked {
		if strings.Contains(p, "chat/completions") || strings.Contains(p, "/v1/chat") {
			t.Fatalf("doctor called a model: %s", p)
		}
	}
}

// A healthy gateway: every line answers, and no model is called.
func TestDoctorGatewayHealthy(t *testing.T) {
	stub := &doctorStub{health: 200, models: 200, combos: 200, routing: 200, usage: 200, keys: 200, providers: 200}
	srv := stub.server(t)
	defer srv.Close()

	lines := runGatewayChecks(t, srv, "sk-test-1234")
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"ok omniroute endpoint " + srv.URL + " HTTP 200 in",
		"ok omniroute auth authenticated [key_1234]",
		"ok catalog 3 models, 2 auto routes, 2 combos",
		"ok omniroute routing quality 1 model tracked, none degraded, fractional timings decoded",
		"ok usage endpoint 1 connections, github (Copilot Free):",
		"ok key limits daily $5.00, weekly none set",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
	assertNoModelCall(t, stub.asked())
}

// A gateway that is not there: one line says it is not running, and the rest
// say they could not ask. Nothing hangs, nothing calls a model.
func TestDoctorGatewayDead(t *testing.T) {
	stub := &doctorStub{health: 200, models: 200}
	srv := stub.server(t)
	url := srv.URL
	srv.Close()

	cfg := config.Default()
	cfg.OmniRoute.Endpoint = url
	gw := gateway.New(url, 2*time.Second, "")
	var lines []string
	check := func(name string, ok bool, detail string) {
		level := "ok"
		if !ok {
			level = "FAIL"
		}
		lines = append(lines, level+" "+name+" "+detail)
	}
	warn := func(name string, ok bool, okDetail, warnDetail string) {
		if ok {
			lines = append(lines, "ok "+name+" "+okDetail)
			return
		}
		lines = append(lines, "warn "+name+" "+warnDetail)
	}
	gatewayChecks(context.Background(), cfg, gw, check, warn)

	endpoint := findLine(t, lines, "omniroute endpoint")
	if !strings.Contains(endpoint, "not running") || !strings.Contains(endpoint, "start OmniRoute") {
		t.Fatalf("endpoint line = %q", endpoint)
	}
	if !strings.HasPrefix(endpoint, "FAIL ") {
		t.Fatalf("a dead gateway is not a failure: %q", endpoint)
	}
	auth := findLine(t, lines, "omniroute auth")
	if !strings.Contains(auth, "could not ask") {
		t.Fatalf("auth line = %q", auth)
	}
	assertNoModelCall(t, stub.asked())
}

// A key the gateway refuses, and no key at all, are different sentences.
func TestDoctorGatewayKeyRefusedAndMissing(t *testing.T) {
	stub := &doctorStub{health: 200, models: 401, combos: 200, routing: 200, usage: 200, keys: 200, providers: 200}
	srv := stub.server(t)
	defer srv.Close()

	refused := findLine(t, runGatewayChecks(t, srv, "sk-test-1234"), "omniroute auth")
	if !strings.HasPrefix(refused, "FAIL ") || !strings.Contains(refused, "key rejected") {
		t.Fatalf("refused key line = %q", refused)
	}
	missing := findLine(t, runGatewayChecks(t, srv, ""), "omniroute auth")
	if !strings.Contains(missing, "key missing") || !strings.Contains(missing, "setup") {
		t.Fatalf("missing key line = %q", missing)
	}
	catalog := findLine(t, runGatewayChecks(t, srv, "sk-test-1234"), "catalog")
	if !strings.Contains(catalog, "rejected the key") {
		t.Fatalf("catalog line = %q", catalog)
	}
}

// A catalog that is rebuilding is one line, not a failed install.
func TestDoctorGatewayCatalog503(t *testing.T) {
	stub := &doctorStub{health: 200, models: 503, combos: 200, routing: 200, usage: 200, keys: 200, providers: 200}
	srv := stub.server(t)
	defer srv.Close()

	lines := runGatewayChecks(t, srv, "sk-test-1234")
	catalog := findLine(t, lines, "catalog")
	if !strings.Contains(catalog, "HTTP 503") || !strings.Contains(catalog, "rebuilding") {
		t.Fatalf("catalog line = %q", catalog)
	}
	// The endpoint still answered, so it is not a failure.
	if endpoint := findLine(t, lines, "omniroute endpoint"); !strings.HasPrefix(endpoint, "ok ") {
		t.Fatalf("endpoint line = %q", endpoint)
	}
}

// A gateway that hangs says "timed out" and the next check still runs.
func TestDoctorGatewayTimesOut(t *testing.T) {
	stub := &doctorStub{health: 200, models: 200, combos: 200, routing: 200, usage: 200, keys: 200, providers: 200, delay: doctorProbeTimeout + 2*time.Second}
	srv := stub.server(t)
	defer srv.Close()

	start := time.Now()
	lines := runGatewayChecks(t, srv, "sk-test-1234")
	if took := time.Since(start); took > 2*doctorProbeTimeout {
		t.Fatalf("a hanging gateway held the checks for %s", took)
	}
	auth := findLine(t, lines, "omniroute auth")
	if !strings.Contains(auth, "timed out") {
		t.Fatalf("auth line = %q", auth)
	}
}

// An older gateway with none of these routes: every line says so plainly and
// none of them is a failure of the install.
func TestDoctorGatewayWithoutTheRoutes(t *testing.T) {
	stub := &doctorStub{health: 404, models: 404, combos: 404, routing: 404, usage: 404, keys: 404, providers: 404}
	srv := stub.server(t)
	defer srv.Close()

	lines := runGatewayChecks(t, srv, "sk-test-1234")
	if endpoint := findLine(t, lines, "omniroute endpoint"); !strings.Contains(endpoint, "no /api/health route") {
		t.Fatalf("endpoint line = %q", endpoint)
	}
	if catalog := findLine(t, lines, "catalog"); !strings.Contains(catalog, "HTTP 404") {
		t.Fatalf("catalog line = %q", catalog)
	}
	if limits := findLine(t, lines, "key limits"); !strings.Contains(limits, "none set") {
		t.Fatalf("key limits line = %q", limits)
	}
}
