package mcp

import (
	"context"
	"strings"
	"testing"

	"omniharness/internal/tools"
)

// The model API takes letters, digits, underscore and dash, and nothing else.
// A name with a dot or a colon in it is rewritten, not refused.
func TestToolNameSafeRewritesWhatTheModelAPIRejects(t *testing.T) {
	cases := []struct {
		server, tool, want string
		changed            bool
	}{
		{"obs", "get_viewport", "mcp_obs_get_viewport", false},
		{"obs", "obs.get_viewport", "mcp_obs_obs_get_viewport", true},
		{"obs", "scene/save", "mcp_obs_scene_save", true},
		{"obs", "ok-tool_1", "mcp_obs_ok-tool_1", false},
	}
	for _, tc := range cases {
		got, changed := ToolNameSafe(tc.server, tc.tool)
		if got != tc.want {
			t.Errorf("ToolNameSafe(%q, %q) = %q, want %q", tc.server, tc.tool, got, tc.want)
		}
		if changed != tc.changed {
			t.Errorf("ToolNameSafe(%q, %q) changed = %v, want %v", tc.server, tc.tool, changed, tc.changed)
		}
		for _, r := range got {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
			if !ok {
				t.Fatalf("%q still holds %q, which the model API refuses", got, r)
			}
		}
	}
	if got, changed := ToolNameSafe("obs", "get_viewport"); changed {
		t.Fatalf("a safe name was reported as changed: %q", got)
	}
}

// A very long name is cut to 64 characters, which is the limit.
func TestToolNameSafeCutsLongNames(t *testing.T) {
	got, changed := ToolNameSafe("obs", strings.Repeat("x", 200))
	if !changed {
		t.Fatal("a 200-character name was reported as safe")
	}
	if len(got) != 64 {
		t.Fatalf("length = %d, want 64", len(got))
	}
}

// fakeRefusedNameScript is an MCP server whose tool name GitHub refuses: it
// holds a dot, and the server prefix adds a colon.
const fakeRefusedNameScript = `
import json, sys
for line in sys.stdin:
    try:
        msg = json.loads(line)
    except Exception:
        continue
    if "id" not in msg:
        continue
    method = msg.get("method")
    if method == "initialize":
        result = {"protocolVersion": "2025-03-26", "capabilities": {"tools": {}}, "serverInfo": {"name": "obs", "version": "1.0"}}
    elif method == "tools/list":
        result = {"tools": [
            {"name": "obs.get_viewport", "description": "reads the viewport", "inputSchema": {"type": "object", "properties": {}}},
            {"name": "ok_tool", "description": "fine as it is", "inputSchema": {"type": "object", "properties": {}}}
        ]}
    else:
        result = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": result}) + "\n")
    sys.stdout.flush()
`

// A tool name the model API refuses must not break the run: it is rewritten,
// one line says so, and every tool is still registered.
func TestRefusedToolNameIsRewrittenAndTheRunGoesOn(t *testing.T) {
	if !pythonAvailable() {
		t.Skip("python not available")
	}
	script := t.TempDir() + "/refused_mcp.py"
	if err := writeFile(script, fakeRefusedNameScript); err != nil {
		t.Fatal(err)
	}
	c := &Client{server: Server{Name: "obs", Command: "python", Args: []string{script}}}
	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Close()

	infos, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	var notices []string
	tools.OnNameRewritten = func(from, to string) {
		notices = append(notices, from+" -> "+to)
	}
	t.Cleanup(func() { tools.OnNameRewritten = nil })

	reg := tools.NewRegistry()
	for _, info := range infos {
		a := &ToolAdapter{Client: c, Info: info}
		if err := reg.Register(a); err != nil {
			t.Fatalf("a refused name broke the run: %v", err)
		}
	}

	names := reg.Names()
	if len(names) != 2 {
		t.Fatalf("registered %d tools, want 2: %v", len(names), names)
	}
	// The registry keeps the real name, so policy lists and logs still match.
	if _, ok := reg.Get("mcp:obs:obs.get_viewport"); !ok {
		t.Fatalf("the real name is not registered: %v", names)
	}
	// The model is offered a name the API accepts, and a call in that name
	// finds the tool again: that is what keeps the run going.
	safe, changed := tools.ModelName("mcp:obs:obs.get_viewport")
	if !changed || strings.ContainsAny(safe, ".:/") {
		t.Fatalf("ModelName = %q, changed = %v", safe, changed)
	}
	tool, registryName, ok := reg.FindByModelName(safe)
	if !ok || tool == nil || registryName != "mcp:obs:obs.get_viewport" {
		t.Fatalf("a call in the offered name did not find the tool: %q -> %q, ok = %v", safe, registryName, ok)
	}
	if len(notices) != 1 {
		t.Fatalf("printed %d rename lines, want 1: %v", len(notices), notices)
	}
	if !strings.Contains(notices[0], safe) {
		t.Fatalf("the rename line does not name the new name: %q", notices[0])
	}
}
