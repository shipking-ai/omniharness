package task

import "strings"

// Mode is the working mode of a session: what the harness should do with the
// next task. It is separate from permission policy — a read-only mode narrows
// the tools offered; it never widens approval.
type Mode string

const (
	// ModePlan investigates and produces a plan. Read-only.
	ModePlan Mode = "plan"
	// ModeBuild implements and verifies changes. Full tools.
	ModeBuild Mode = "build"
	// ModeResearch answers with evidence from the workspace. Read-only.
	ModeResearch Mode = "research"
	// ModeCrazy works autonomously until the task is done. Full tools; the
	// policy gate and approvals still apply.
	ModeCrazy Mode = "crazy"
)

// Modes is the cycle order shared by the terminal UI and the docs.
var Modes = []Mode{ModePlan, ModeBuild, ModeResearch, ModeCrazy}

// ParseMode parses one of the four working modes. Matching is case-insensitive
// and ignores surrounding space.
func ParseMode(s string) (Mode, bool) {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case ModePlan:
		return ModePlan, true
	case ModeBuild:
		return ModeBuild, true
	case ModeResearch:
		return ModeResearch, true
	case ModeCrazy:
		return ModeCrazy, true
	default:
		return "", false
	}
}

// NormalizeMode returns the parsed mode or build when the value is empty or
// unknown.
func NormalizeMode(s string) Mode {
	if m, ok := ParseMode(s); ok {
		return m
	}
	return ModeBuild
}

// IsReadOnly reports whether the mode may only observe the workspace.
func (m Mode) IsReadOnly() bool {
	return m == ModePlan || m == ModeResearch
}
