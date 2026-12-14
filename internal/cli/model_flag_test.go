package cli

import (
	"context"
	"omniharness/internal/model"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omniharness/internal/config"
	"omniharness/internal/testutil"
)

// --model wins for one run and never touches the file, so the next run is the
// combo that was saved.
func TestModelFlagWinsForOneRunOnly(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	fake.CatalogIDs = []string{"fake/m1", "fake/m2"}

	path := filepath.Join(t.TempDir(), "cfg.toml")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = fake.URL()
	cfg.Models.Default = "auto/cheap"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := applyModelOverride(context.Background(), loaded, "fake/m2")
	if err != nil {
		t.Fatalf("override: %v", err)
	}
	if got.Models.Default != "fake/m2" {
		t.Fatalf("run model = %q, want fake/m2", got.Models.Default)
	}

	onDisk, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Models.Default != "auto/cheap" {
		t.Fatalf("--model wrote %q to the config", onDisk.Models.Default)
	}
}

// An id the gateway does not list is one plain sentence, before any money is
// spent, and it names the command that lists what is on offer.
func TestModelFlagRejectsAnUnknownIDInOneSentence(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	fake.CatalogIDs = []string{"fake/m1"}

	cfg := config.Default()
	cfg.OmniRoute.Endpoint = fake.URL()

	_, err := applyModelOverride(context.Background(), cfg, "fake/nope")
	if err == nil {
		t.Fatal("an unknown model id was accepted")
	}
	msg := err.Error()
	if strings.Contains(msg, "\n") {
		t.Fatalf("the error is more than one line: %q", msg)
	}
	if !strings.Contains(msg, "fake/nope") || !strings.Contains(msg, "omniharness stack") {
		t.Fatalf("the error does not name the id and the fix: %q", msg)
	}
	if strings.Contains(msg, "omniroute bad_request") || strings.Contains(msg, "goroutine") {
		t.Fatalf("the error is a raw gateway error: %q", msg)
	}
}

// The gateway can be ahead of its own catalog for a combo that was just
// configured, so an auto/* id is always accepted.
func TestModelFlagAcceptsAnUnknownAutoCombo(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	fake.CatalogIDs = []string{"fake/m1"}

	cfg := config.Default()
	cfg.OmniRoute.Endpoint = fake.URL()

	got, err := applyModelOverride(context.Background(), cfg, "auto/brand-new")
	if err != nil {
		t.Fatalf("auto combo rejected: %v", err)
	}
	if got.Models.Default != "auto/brand-new" {
		t.Fatalf("run model = %q", got.Models.Default)
	}
}

// A down gateway cannot check the id, and must not block a run that would
// otherwise report the gateway itself.
func TestModelFlagAcceptsWhenTheGatewayIsDown(t *testing.T) {
	t.Setenv("OMNIROUTE_URL", "http://127.0.0.1:9")
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = "http://127.0.0.1:9"

	got, err := applyModelOverride(context.Background(), cfg, "nobody/here")
	if err != nil {
		t.Fatalf("a down gateway rejected the id: %v", err)
	}
	if got.Models.Default != "nobody/here" {
		t.Fatalf("run model = %q", got.Models.Default)
	}
}

// There is one writer for the saved combo: `stack set` and the picker must
// produce the same file, or the two drift apart.
func TestStackSetWritesTheSameFileAsTheSharedWriter(t *testing.T) {
	unreachableEndpoint(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.toml")
	if err := config.WriteDefault(path); err != nil {
		t.Fatal(err)
	}

	root := NewRootCmd()
	rootOpts.ConfigPath = path
	root.SetArgs([]string{"stack", "set", "auto/best-reasoning"})
	captureStdout(t, func() {
		if err := root.Execute(); err != nil {
			t.Fatalf("stack set: %v", err)
		}
	})

	want := filepath.Join(dir, "want.toml")
	if err := config.WriteDefault(want); err != nil {
		t.Fatal(err)
	}
	if err := config.SetDefaultModel(want, "auto/best-reasoning"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantBytes, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(wantBytes) {
		t.Fatalf("stack set and the shared writer disagree:\n--- stack set\n%s\n--- shared\n%s", got, wantBytes)
	}
}

// A capability entry beats the default. `--model auto/cheap` still asked for
// auto/best-coding, because the profile wanted "coding" and the capability map
// answered first — so one model for one run means the map goes too.
func TestModelFlagBeatsTheCapabilityMap(t *testing.T) {
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	fake.CatalogIDs = []string{"auto/best-coding", "auto/cheap", "fake/m1"}
	cfg := config.Default()
	cfg.OmniRoute.Endpoint = fake.URL()
	cfg.Models.Capabilities = map[string]string{"coding": "auto/best-coding", "fast": "auto/best-fast"}

	got, err := applyModelOverride(context.Background(), cfg, "auto/cheap")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Models.Capabilities) != 0 {
		t.Fatalf("the capability map survived the override: %v", got.Models.Capabilities)
	}
	sel := model.NewSelector(got.Models.Default, got.Models.Capabilities)
	ref, err := sel.Resolve(model.Intent{Capabilities: []string{"coding"}})
	if err != nil {
		t.Fatal(err)
	}
	if ref != "auto/cheap" {
		t.Fatalf("run model = %q, want auto/cheap", ref)
	}
}
