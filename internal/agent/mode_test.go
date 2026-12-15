package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omniharness/internal/gateway"
	"omniharness/internal/task"
	"omniharness/internal/testutil"
	"omniharness/internal/tools"
)

// Read-only modes offer only tools that declare themselves read-only; build
// and crazy keep the role's full tool set.
func TestModeToolReach(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		mode     task.Mode
		readOnly bool
	}{
		{task.ModePlan, true},
		{task.ModeResearch, true},
		{task.ModeBuild, false},
		{task.ModeCrazy, false},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
			deps := testDeps(t, fake, dir)
			ag := New(deps, "sess1", "task1", RoleImplementer, "", task.Spec{Prompt: "x", Mode: tc.mode}, task.Profile{})
			names := map[string]bool{}
			for _, spec := range ag.toolSpecs(deps.Roles[RoleImplementer]) {
				names[spec.Function.Name] = true
			}
			for _, want := range []string{"read_file", "list_dir", "find_files", "search"} {
				if !names[want] {
					t.Errorf("mode %s does not offer %s", tc.mode, want)
				}
			}
			for _, forbidden := range []string{"write_file", "edit_file", "shell", "git"} {
				if tc.readOnly && names[forbidden] {
					t.Errorf("read-only mode %s offers %s", tc.mode, forbidden)
				}
				if !tc.readOnly && !names[forbidden] {
					t.Errorf("mode %s lost %s from the full tool set", tc.mode, forbidden)
				}
			}
			if tc.readOnly && names["process_kill"] {
				t.Errorf("read-only mode %s offers process_kill", tc.mode)
			}
			if tc.readOnly && names["remember"] {
				t.Errorf("read-only mode %s offers remember (writes project memory)", tc.mode)
			}
			if !modeAllowsTool(tc.mode, tools.Spec{Name: "external_read", Effects: []tools.Effect{tools.EffectReadOnly}}) {
				t.Errorf("mode %s should offer an external tool that declares read_only", tc.mode)
			}
			if modeAllowsTool(tc.mode, tools.Spec{Name: "external_write"}) && tc.readOnly {
				t.Errorf("read-only mode %s offered a tool with no read_only effect", tc.mode)
			}
		})
	}
}

// In plan mode the system prompt carries the plan frame, and a model that
// names write_file is refused even though the role normally allows it.
func TestPlanModePromptAndRefusal(t *testing.T) {
	dir := t.TempDir()
	fake := testutil.NewFakeOmniRoute(t,
		testutil.FakeStep{ToolCalls: []gateway.ToolCall{
			testutil.ToolCall("c1", "write_file", `{"path":"should-not-exist.txt","content":"no"}`),
		}},
		testutil.FakeStep{Content: "Here is the plan."},
	)
	fake.ActAndAnswer = false
	deps := testDeps(t, fake, dir)
	spec := task.Spec{Prompt: "plan the change", Mode: task.ModePlan}
	ag, err := runAgent(t, deps, spec, RoleImplementer)
	if err != nil {
		t.Fatalf("plan-mode run failed: %v", err)
	}
	if ag.Status != task.StatusCompleted {
		t.Fatalf("status = %s, want completed", ag.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "should-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatalf("plan mode wrote a file: stat err = %v", err)
	}
	req := fake.LastRequest()
	if req == nil {
		t.Fatal("fake gateway recorded no request")
	}
	if len(req.Messages) == 0 || req.Messages[0].Role != "system" || !strings.Contains(req.Messages[0].Content, "MODE: plan") {
		t.Fatalf("system prompt missing the plan frame: %+v", req.Messages)
	}
	for _, spec := range req.Tools {
		if spec.Function.Name == "write_file" || spec.Function.Name == "shell" {
			t.Fatalf("plan mode offered %s to the model", spec.Function.Name)
		}
	}
	foundRefusal := false
	for _, m := range req.Messages {
		if strings.Contains(m.Content, "not available in plan mode") {
			foundRefusal = true
		}
	}
	if !foundRefusal {
		t.Fatalf("refused write_file observation did not reach the model: %+v", req.Messages)
	}
}

func TestModePrompts(t *testing.T) {
	for mode, want := range map[task.Mode]string{
		task.ModePlan:     "MODE: plan",
		task.ModeBuild:    "MODE: build",
		task.ModeResearch: "MODE: research",
		task.ModeCrazy:    "MODE: crazy",
	} {
		if got := modePrompt(mode); !strings.Contains(got, want) {
			t.Errorf("modePrompt(%s) = %q, want %q", mode, got, want)
		}
	}
	if modePrompt("") != "" {
		t.Errorf("empty mode changed the prompt: %q", modePrompt(""))
	}
}

var _ = context.Background
