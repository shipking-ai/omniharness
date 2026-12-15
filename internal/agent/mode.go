package agent

import (
	"omniharness/internal/task"
	"omniharness/internal/tools"
)

// modePrompt is the system-frame instruction for a working mode. An empty mode
// keeps the historical prompt so headless callers that never set a mode are
// unchanged.
func modePrompt(mode task.Mode) string {
	switch mode {
	case task.ModePlan:
		return "MODE: plan. Investigate the workspace, name risks and steps, and produce a concrete plan. " +
			"Do not edit files or run commands. Only read-only tools are available; approvals still follow the configured policy."
	case task.ModeBuild:
		return "MODE: build. Implement the request with minimal, correct changes. " +
			"Inspect before modifying, verify the result, and repair what fails."
	case task.ModeResearch:
		return "MODE: research. Investigate and answer with evidence from the workspace. " +
			"Do not modify files or run commands. Only read-only tools are available; approvals still follow the configured policy."
	case task.ModeCrazy:
		return "MODE: crazy. Work autonomously: decide the next steps yourself, keep going until the task is genuinely complete, " +
			"and verify your own work before finishing. Tool approvals still follow the configured policy."
	default:
		return ""
	}
}

// modeAllowsTool reports whether a working mode may offer a tool. Plan and
// research modes only offer tools that explicitly declare themselves read-only;
// every other mode leaves the role's tool set unchanged. This narrows reach
// only — policy still decides whether an allowed call runs.
func modeAllowsTool(mode task.Mode, spec tools.Spec) bool {
	if !mode.IsReadOnly() {
		return true
	}
	return spec.HasEffect(tools.EffectReadOnly)
}
