package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"omniharness/internal/task"
)

// Ctrl+E cycles the working mode and must never open the endpoint field
// (the endpoint has its own /endpoint command).
func TestCtrlECyclesWorkingMode(t *testing.T) {
	m := homeModel(t, 100, 30)
	if m.currentMode() != task.ModeBuild {
		t.Fatalf("default mode = %q, want build", m.currentMode())
	}
	for _, want := range []task.Mode{task.ModeResearch, task.ModeCrazy, task.ModePlan, task.ModeBuild} {
		m2, _ := update(t, m, tea.KeyMsg{Type: tea.KeyCtrlE})
		m = m2
		if m.endpointInput {
			t.Fatal("ctrl+e opened endpoint input; it must cycle the working mode")
		}
		if got := m.currentMode(); got != want {
			t.Fatalf("mode after ctrl+e = %q, want %q", got, want)
		}
		frame := plain(m.View())
		if !strings.Contains(frame, "▸ "+string(want)) {
			t.Errorf("home mode dial does not mark %q as active:\n%s", want, frame)
		}
		if !strings.Contains(frame, "mode "+string(want)) {
			t.Errorf("hint row does not show mode %q:\n%s", want, frame)
		}
	}
}

// The home screen shows a mode dial under the banner with the four modes.
func TestHomeShowsModeDial(t *testing.T) {
	m := homeModel(t, 100, 30)
	frame := plain(m.View())
	for _, want := range []string{"mode  ", "▸ build", "plan", "research", "crazy", "Ctrl+E"} {
		if !strings.Contains(frame, want) {
			t.Errorf("home frame missing %q:\n%s", want, frame)
		}
	}
}

// /mode <name> switches the mode; /mode with no argument reports it.
func TestModeCommand(t *testing.T) {
	m := homeModel(t, 100, 30)
	m.handleCommand("/mode plan")
	if m.currentMode() != task.ModePlan {
		t.Fatalf("mode after /mode plan = %q, want plan", m.currentMode())
	}
	if frame := plain(m.View()); !strings.Contains(frame, "mode plan") {
		t.Errorf("frame does not show mode plan:\n%s", frame)
	}

	m.handleCommand("/mode nonsense")
	last := m.conversation[len(m.conversation)-1]
	if last.Kind != chatError || !strings.Contains(last.Text, "nonsense") {
		t.Fatalf("invalid mode produced %+v, want an error naming the value", last)
	}

	m.mode = task.ModeBuild
	m.handleCommand("/mode")
	last = m.conversation[len(m.conversation)-1]
	if last.Kind == chatError || !strings.Contains(last.Text, "mode: build") {
		t.Fatalf("/mode reported %+v, want the current mode", last)
	}
}

// Help names Ctrl+E for modes and keeps the endpoint on /endpoint.
func TestHelpListsModeShortcut(t *testing.T) {
	m := homeModel(t, 100, 30)
	m.handleCommand("/help")
	frame := plain(m.View())
	if !strings.Contains(frame, "Ctrl+E") || !strings.Contains(frame, "mode") {
		t.Errorf("help does not list the mode shortcut:\n%s", frame)
	}
	if strings.Contains(frame, "Ctrl+E") && strings.Contains(frame, "change endpoint") {
		t.Errorf("help still binds Ctrl+E to the endpoint:\n%s", frame)
	}
}

// A task started in plan mode carries that mode into the runtime spec.
func TestStartTaskPassesMode(t *testing.T) {
	m, _ := newTestModel(t)
	m.width, m.height = 100, 30
	m.handleCommand("/mode plan")
	cmd := m.startTask("plan the change")
	if cmd == nil {
		t.Fatal("startTask returned no command")
	}
	msg := cmd()
	done, ok := msg.(taskDoneMsg)
	if !ok {
		t.Fatalf("startTask returned %T, want taskDoneMsg", msg)
	}
	if done.Err != nil {
		t.Fatalf("task failed: %v", done.Err)
	}
	if done.Task == nil || done.Task.Spec.Mode != task.ModePlan {
		t.Fatalf("task spec mode = %+v, want plan", done.Task)
	}
}
