package tui

import (
	"strings"
)

// slashCommand is one entry in the command menu that opens when the prompt
// starts with /.
type slashCommand struct {
	Name string
	Desc string
}

// slashCommands is the menu in display order: the common commands first,
// then the rest of the commands the prompt accepts.
var slashCommands = []slashCommand{
	{"/help", "keyboard shortcuts"},
	{"/model", "pick a model"},
	{"/mode", "switch working mode (plan, build, research, crazy)"},
	{"/sessions", "switch session"},
	{"/usage", "quota and spend"},
	{"/clear", "clear the transcript"},
	{"/quit", "quit omniharness"},
	{"/settings", "show settings"},
	{"/status", "show status"},
	{"/key", "set API key"},
	{"/endpoint", "change endpoint"},
}

// slashFilter is what is typed after the leading /, up to the first space.
func (m *Model) slashFilter() string {
	v := strings.TrimSpace(m.input.Value())
	if !strings.HasPrefix(v, "/") {
		return ""
	}
	f := strings.TrimPrefix(v, "/")
	if i := strings.IndexAny(f, " \t\n"); i >= 0 {
		f = f[:i]
	}
	return strings.ToLower(f)
}

// slashEntries is the filtered command menu.
func (m *Model) slashEntries() []slashCommand {
	filter := m.slashFilter()
	out := make([]slashCommand, 0, len(slashCommands))
	for _, c := range slashCommands {
		name := strings.TrimPrefix(c.Name, "/")
		if filter == "" || strings.Contains(strings.ToLower(name), filter) {
			out = append(out, c)
		}
	}
	return out
}

// syncSlash keeps the menu in step with what is in the prompt: it opens as
// soon as the prompt starts with / with no spaces, filters as the person
// types, and closes when the prompt no longer looks like a command.
func (m *Model) syncSlash() {
	val := m.input.Value()
	on := m.inputFocused && !m.keyInput && !m.endpointInput &&
		strings.HasPrefix(val, "/") && !strings.ContainsAny(val, " \t\n")
	if !on {
		m.closeSlash()
		return
	}
	m.slashOpen = true
	filter := m.slashFilter()
	if filter != m.slashFilterLast {
		m.slashSel = 0
		m.slashFilterLast = filter
	}
	entries := m.slashEntries()
	if len(entries) == 0 {
		m.slashSel = 0
	} else if m.slashSel >= len(entries) {
		m.slashSel = len(entries) - 1
	}
}

// closeSlash hides the menu and forgets its selection.
func (m *Model) closeSlash() {
	m.slashOpen = false
	m.slashSel = 0
	m.slashFilterLast = ""
}
