package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"omniharness/internal/config"
	"omniharness/internal/runtime"
)

// PickModel runs the model picker on its own, for first-run setup: the same
// three groups, the same filter, the same keys. It returns the chosen id, or ""
// when the person pressed esc.
func PickModel(ctx context.Context, cfg config.Config, rt *runtime.Runtime, configPath string) (string, error) {
	m := New(cfg, rt, configPath)
	m.width, m.height = 100, 40
	m.bootDone = true
	m.overlay = OverlayModelPicker
	m.inputFocused = false
	// The two gateway groups are loaded before the screen opens, so the first
	// frame is the real list rather than an empty one that fills in later.
	if msg := m.loadAccountCombos()(); msg != nil {
		m.Update(msg)
	}
	app := &pickerApp{m: m}
	if _, err := tea.NewProgram(app).Run(); err != nil {
		return "", err
	}
	return app.chosen, nil
}

// pickerApp is the picker as a program of its own: it draws the picker and
// stops when the picker closes.
type pickerApp struct {
	m      *Model
	chosen string
}

func (a *pickerApp) Init() tea.Cmd { return nil }

func (a *pickerApp) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.m.width, a.m.height = msg.Width, msg.Height
		return a, nil
	case tea.KeyMsg:
		before := a.m.cfg.Models.Default
		updated, cmd := a.m.handleModelPickerKey(msg)
		a.m = updated.(*Model)
		if a.m.overlay == OverlayNone {
			// Esc closes without changing the model; Enter saves the choice.
			if msg.String() == "esc" || a.m.cfg.Models.Default == before && msg.String() != "enter" {
				a.chosen = ""
			} else {
				a.chosen = a.m.cfg.Models.Default
			}
			return a, tea.Quit
		}
		return a, cmd
	}
	return a, nil
}

func (a *pickerApp) View() string { return a.m.renderModelPicker() }
