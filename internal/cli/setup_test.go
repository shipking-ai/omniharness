package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omniharness/internal/config"
	"omniharness/internal/runtime"
)

// setupServer is a gateway that answers every route setup touches.
func setupServer(t *testing.T, modelsStatus int, requireKey string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"ok"}`)
	})
	models := func(w http.ResponseWriter, r *http.Request) {
		if requireKey != "" && r.Header.Get("Authorization") != "Bearer "+requireKey {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"Authentication required"}}`)
			return
		}
		if modelsStatus != http.StatusOK {
			w.WriteHeader(modelsStatus)
			fmt.Fprint(w, `{"error":{"message":"catalog rebuilding"}}`)
			return
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"auto/best-free"},{"id":"auto/cheap"},{"id":"fake/m1"}]}`)
	}
	mux.HandleFunc("/v1/models", models)
	mux.HandleFunc("/models", models)
	mux.HandleFunc("/v1/combos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[]}`)
	})
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-OmniRoute-Provider", "agnes")
		w.Header().Set("X-OmniRoute-Decision", "strategy=auto; provider=agnes; latency_ms=700")
		w.Header().Set("X-OmniRoute-Model", "agnes-3.0-flash")
		fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`)
	})
	mux.HandleFunc("/api/providers", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"connections":[{"id":"c1","name":"github"}]}`)
	})
	mux.HandleFunc("/api/usage/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"plan":"Copilot Free","quotas":{"chat":{"used":0,"total":200,"remainingPercentage":100}}}`)
	})
	return httptest.NewServer(mux)
}

// stubPicker replaces the terminal picker for the duration of one test.
func stubPicker(t *testing.T, id string) {
	t.Helper()
	old := pickModel
	pickModel = func(context.Context, config.Config, *runtime.Runtime, string) (string, error) {
		return id, nil
	}
	t.Cleanup(func() { pickModel = old })
}

// The whole first run: gateway found, model picked, one real call, config last.
func TestSetupWritesTheConfigAfterAProvingCall(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "")
	defer srv.Close()
	stubPicker(t, "auto/best-free")
	// No config file: the endpoint comes from the environment, as it does for
	// a fresh install that points at a gateway on another port.
	t.Setenv("OMNIROUTE_URL", srv.URL)

	path := filepath.Join(t.TempDir(), "cfg.toml")
	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader(""), &out, path, false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	text := out.String()
	for _, want := range []string{"model    auto/best-free via agnes · auto", "gateway  ", "Copilot Free", "config   ", "ready"} {
		if !strings.Contains(text, want) {
			t.Fatalf("setup output is missing %q:\n%s", want, text)
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Models.Default != "auto/best-free" {
		t.Fatalf("saved model = %q", cfg.Models.Default)
	}
}

// The preset MOTI picked in the live test: setup writes it, the real loader
// reads it back, and the runtime starts from it.
func TestSetupWritesTheChosenPresetThatLoads(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "")
	defer srv.Close()
	stubPicker(t, "auto/best-chat")
	t.Setenv("OMNIROUTE_URL", srv.URL)
	t.Setenv("OMNIHARNESS_DATA_DIR", t.TempDir())

	path := filepath.Join(t.TempDir(), "cfg.toml")
	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader(""), &out, path, false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("setup wrote a config its own loader rejects: %v\n%s", err, data)
	}
	if cfg.Models.Default != "auto/best-chat" {
		t.Fatalf("saved model = %q, want auto/best-chat\n%s", cfg.Models.Default, data)
	}
	text := out.String()
	for _, want := range []string{
		"model    auto/best-chat via agnes · auto",
		"gateway  " + srv.URL + " · Copilot Free · auto/best-chat",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("setup output is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "free-stack") {
		t.Errorf("setup reported an old choice instead of the picked preset:\n%s", text)
	}
	rt, err := runtime.New(cfg, runtime.Options{})
	if err != nil {
		t.Fatalf("the saved config could not start the runtime: %v", err)
	}
	defer rt.Close()
}

// An account combo can have no slash in its name. The picker offers it and
// setup writes it; the loader must read that config back.
func TestSetupWritesAnAccountComboConfigThatLoads(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "")
	defer srv.Close()
	stubPicker(t, "free-stack")
	t.Setenv("OMNIROUTE_URL", srv.URL)
	t.Setenv("OMNIHARNESS_DATA_DIR", t.TempDir())

	path := filepath.Join(t.TempDir(), "cfg.toml")
	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader(""), &out, path, false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("the account combo config cannot be loaded: %v\n%s", err, data)
	}
	if cfg.Models.Default != "free-stack" {
		t.Fatalf("saved model = %q, want free-stack\n%s", cfg.Models.Default, data)
	}
	if !strings.Contains(out.String(), "free-stack via agnes · auto") {
		t.Fatalf("setup did not report the chosen combo:\n%s", out.String())
	}
}

// Setup must not let the picker write the config before the proving call. The
// picker gets no config path; setup writes the file once, after the call.
func TestSetupDoesNotLetThePickerWriteBeforeProving(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "")
	defer srv.Close()
	t.Setenv("OMNIROUTE_URL", srv.URL)
	t.Setenv("OMNIHARNESS_DATA_DIR", t.TempDir())

	path := filepath.Join(t.TempDir(), "cfg.toml")
	old := pickModel
	t.Cleanup(func() { pickModel = old })
	pickModel = func(ctx context.Context, cfg config.Config, rt *runtime.Runtime, p string) (string, error) {
		if p != "" {
			t.Errorf("setup passed config path %q to the picker; it could write before the proving call", p)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("the config exists before the proving call: %v", err)
		}
		return "auto/best-chat", nil
	}
	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader(""), &out, path, false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("setup did not write the config after proving: %v", err)
	}
}

// A gateway that is not there is one sentence and one action.
func TestSetupSaysOneLineWhenTheGatewayIsDown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = "http://127.0.0.1:9"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runSetup(context.Background(), strings.NewReader(""), &out, path, true)
	if err == nil {
		t.Fatal("a down gateway was accepted")
	}
	msg := err.Error()
	if !strings.Contains(msg, "not answering") || !strings.Contains(msg, "start it") {
		t.Fatalf("error = %q, want one sentence and one action", msg)
	}
	if strings.Contains(msg, "\n") || strings.Contains(msg, "goroutine") {
		t.Fatalf("error is more than one sentence: %q", msg)
	}
}

// A refused key is asked for once, masked, and never printed back.
func TestSetupAsksForAKeyWhenTheGatewayRefuses(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "sk-good")
	defer srv.Close()
	stubPicker(t, "auto/best-free")

	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = srv.URL
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader("sk-good\n"), &out, path, true); err != nil {
		t.Fatalf("setup with a key: %v", err)
	}
	if !strings.Contains(out.String(), "not echoed") {
		t.Fatalf("the prompt does not say the key is hidden:\n%s", out.String())
	}
	if strings.Contains(out.String(), "sk-good") {
		t.Fatalf("the key was printed back:\n%s", out.String())
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.OmniRoute.APIKey != "sk-good" {
		t.Fatal("the key was not saved")
	}
}

// An empty key says where the key comes from, in one line.
func TestSetupEmptyKeySaysWhereToGetOne(t *testing.T) {
	srv := setupServer(t, http.StatusOK, "sk-good")
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = srv.URL
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runSetup(context.Background(), strings.NewReader("\n"), &out, path, true)
	if err == nil {
		t.Fatal("an empty key was accepted")
	}
	if !strings.Contains(err.Error(), "no key given") || !strings.Contains(err.Error(), "Keys") {
		t.Fatalf("error does not say where the key comes from: %q", err)
	}
}

// A catalog that is rebuilding is one sentence, not a stack trace.
func TestSetupSaysOneLineWhenTheCatalogIs503(t *testing.T) {
	srv := setupServer(t, http.StatusServiceUnavailable, "")
	defer srv.Close()
	stubPicker(t, "auto/best-free")

	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = srv.URL
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runSetup(context.Background(), strings.NewReader(""), &out, path, true)
	if err == nil {
		t.Fatal("a 503 catalog was accepted")
	}
	msg := err.Error()
	if !strings.Contains(msg, "model list") || strings.Contains(msg, "\n") {
		t.Fatalf("error = %q, want one sentence about the model list", msg)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("the config disappeared")
	}
}

// An existing config is the person's own work: a no leaves it byte for byte.
func TestSetupLeavesAnExistingConfigAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.Models.Default = "auto/cheap"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runSetup(context.Background(), strings.NewReader("n\n"), &out, path, false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if !strings.Contains(out.String(), "kept your config") {
		t.Fatalf("setup did not say it kept the config:\n%s", out.String())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("an existing config was changed")
	}
}
