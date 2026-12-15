package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/combo"
)

// The model picker. One list, one order: the routing presets OmniRoute
// provides, then the combos on the account, then the models the gateway
// catalog lists. Typing filters all three at once.
//
// The presets are local, so the picker works with no gateway at all. What the
// gateway did not answer contributes nothing — an offline picker must never
// offer, and so never save, an id only the gateway knew.

const (
	pickerGroupPresets = "presets"
	pickerGroupCombos  = "your combos"
	pickerGroupCatalog = "catalog models"
)

// pickerEntry is one selectable line.
type pickerEntry struct {
	ID    string
	Label string // plain words: "auto/best-coding" reads "best coding"
	Desc  string
	Group string
	// Current is the entry the next run uses.
	Current bool
}

const (
	// A live gateway catalog here lists ten thousand models. Showing all of
	// them does not make a pick easier — the list is searched by typing. Before
	// anything is typed the group shows a few and says how many more there are.
	pickerCatalogIdle = 8
	pickerCatalogMax  = 60
)

// pickerEntries builds the whole list from the three sources, filtered by what
// is typed, and capped so the catalog group stays readable.
func (m *Model) pickerEntries() []pickerEntry {
	filter := strings.ToLower(strings.TrimSpace(m.pickerFilter))
	match := func(e pickerEntry) bool {
		return filter == "" || strings.Contains(strings.ToLower(e.ID+" "+e.Label+" "+e.Desc), filter)
	}
	seen := make(map[string]bool, 32)
	out := make([]pickerEntry, 0, 32)
	add := func(id, label, desc, group string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, pickerEntry{
			ID: id, Label: label, Desc: desc, Group: group,
			Current: id == m.cfg.Models.Default,
		})
	}
	for _, o := range combo.Presets() {
		e := pickerEntry{ID: o.ID, Label: combo.Label(o.ID), Desc: o.Description, Group: pickerGroupPresets}
		if match(e) {
			add(o.ID, e.Label, e.Desc, pickerGroupPresets)
		}
	}
	if !m.combosErr {
		for _, c := range m.accountCombos {
			e := pickerEntry{ID: c.Name, Label: c.Name, Desc: comboDesc(c), Group: pickerGroupCombos}
			if match(e) {
				add(e.ID, e.Label, e.Desc, pickerGroupCombos)
			}
		}
	}
	m.catalogMatches, m.catalogShown = 0, 0
	if !m.catalogErr {
		limit := pickerCatalogMax
		if filter == "" {
			limit = pickerCatalogIdle
		}
		for _, o := range combo.Models(m.catalog) {
			e := pickerEntry{ID: o.ID, Label: o.ID, Desc: o.Description, Group: pickerGroupCatalog}
			if !match(e) {
				continue
			}
			m.catalogMatches++
			if m.catalogShown < limit {
				add(o.ID, e.Label, e.Desc, pickerGroupCatalog)
				m.catalogShown++
			}
		}
	}
	return out
}

// comboDesc is an account combo's one-line description. A real combo here
// lists 1392 models; printing all of them makes a line the panel can never
// show, so the first few stand for the rest.
func comboDesc(c accountCombo) string {
	desc := c.Strategy
	if len(c.Models) == 0 {
		return desc
	}
	shown := c.Models
	if len(shown) > 3 {
		shown = shown[:3]
	}
	models := strings.Join(shown, " · ")
	if extra := len(c.Models) - len(shown); extra > 0 {
		models += fmt.Sprintf(" +%d more", extra)
	}
	if desc != "" {
		desc += " · "
	}
	return desc + models
}

// filteredEntries is the list after the typed filter. The filter is a
// case-insensitive substring of the id, the plain name or the description, so
// "kimi" and "auto/kimi" find the same entry. pickerEntries applies it.
func (m *Model) filteredEntries() []pickerEntry {
	return m.pickerEntries()
}

// openPicker opens the picker on the entry in use, so Enter without a
// keystroke changes nothing. It asks the gateway again: a server that came up
// after boot should fill the two gateway groups.
func (m *Model) openPicker() tea.Cmd {
	m.overlay = OverlayModelPicker
	m.pickerFilter = ""
	m.pickerSel = 0
	m.pickedID = ""
	for i, e := range m.filteredEntries() {
		if e.Current {
			m.pickerSel = i
			break
		}
	}
	return m.loadAccountCombos()
}

// handleModelPickerKey is the picker's whole keyboard: type to filter, up and
// down to move, enter to save, esc to change nothing.
func (m *Model) handleModelPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	entries := m.filteredEntries()
	switch key := msg.String(); key {
	case "esc":
		m.overlay = OverlayNone
		m.pickerFilter = ""
		m.pickerSel = 0
		return m, nil
	case "up", "ctrl+p":
		if m.pickerSel > 0 {
			m.pickerSel--
		}
		return m, nil
	case "down", "ctrl+n":
		if m.pickerSel < len(entries)-1 {
			m.pickerSel++
		}
		return m, nil
	case "enter":
		if len(entries) == 0 || m.pickerSel >= len(entries) {
			return m, nil
		}
		id := entries[m.pickerSel].ID
		m.pickedID = id
		m.overlay = OverlayNone
		m.pickerFilter = ""
		m.pickerSel = 0
		return m, m.applyCombo(id)
	case "backspace":
		if r := []rune(m.pickerFilter); len(r) > 0 {
			m.pickerFilter = string(r[:len(r)-1])
			m.pickerSel = 0
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes {
		m.pickerFilter += string(msg.Runes)
		m.pickerSel = 0
	}
	return m, nil
}

// renderModelPicker draws the picker at the panel's width. A row is one line:
// the plain name, then what it means. A long list scrolls with the selection.
func (m *Model) renderModelPicker() string {
	w := m.overlayWidth() - 4
	if w < 20 {
		w = 20
	}
	const hint = "type to filter  up/down  enter save  esc cancel"
	var b strings.Builder
	b.WriteString(m.styles.title.Render(truncate("pick a model", w)) + "\n")
	if m.pickerFilter == "" {
		b.WriteString(m.styles.muted.Render("filter: (type a name)") + "\n")
	} else {
		b.WriteString(m.styles.muted.Render(truncate("filter: "+m.pickerFilter+"_", w)) + "\n")
	}
	if m.combosErr || m.catalogErr {
		b.WriteString(m.styles.muted.Render(truncate("the gateway did not answer — showing built-in presets", w)) + "\n")
	}
	b.WriteString("\n")
	idW := pickerIDWidth(w, "")
	descW := w - 2 - idW - 1
	if descW < 1 {
		descW = 1
	}
	b.WriteString("  " + m.styles.muted.Render(padRight("id", idW)) + " " + m.styles.muted.Render(shortenWords("description", descW)) + "\n")

	entries := m.filteredEntries()
	if len(entries) == 0 {
		b.WriteString(m.styles.muted.Render(truncate("nothing matches "+strconv.Quote(m.pickerFilter), w)) + "\n")
		b.WriteString("\n" + m.styles.muted.Render(truncate("current: "+m.cfg.Models.Default, w)) + "\n")
		b.WriteString(m.styles.muted.Render(truncate(hint, w)))
		return b.String()
	}
	if m.pickerSel >= len(entries) {
		m.pickerSel = len(entries) - 1
	}
	if m.pickerSel < 0 {
		m.pickerSel = 0
	}

	type row struct {
		heading string
		entry   *pickerEntry
		sel     bool
	}
	rows := make([]row, 0, len(entries)+3)
	group := ""
	for i := range entries {
		if entries[i].Group != group {
			group = entries[i].Group
			rows = append(rows, row{heading: group})
			if group == pickerGroupCatalog && m.catalogMatches > m.catalogShown {
				rows = append(rows, row{heading: fmt.Sprintf("  … %d more — type to search", m.catalogMatches-m.catalogShown)})
			}
		}
		rows = append(rows, row{entry: &entries[i], sel: i == m.pickerSel})
	}

	// The window follows the selection, so the highlighted entry is always on
	// screen and the headings scroll with their group.
	maxRows := m.overlayHeight() - 7
	if maxRows < 3 {
		maxRows = 3
	}
	selRow := 0
	for i, r := range rows {
		if r.sel {
			selRow = i
			break
		}
	}
	top := 0
	if selRow >= maxRows {
		top = selRow - maxRows + 1
	}
	if top+maxRows > len(rows) {
		top = len(rows) - maxRows
	}
	if top < 0 {
		top = 0
	}
	end := top + maxRows
	if end > len(rows) {
		end = len(rows)
	}
	for _, r := range rows[top:end] {
		if r.entry == nil {
			b.WriteString(m.styles.muted.Render(truncate(r.heading, w)) + "\n")
			continue
		}
		b.WriteString(m.pickerLine(*r.entry, r.sel, w) + "\n")
	}
	b.WriteString("\n" + m.styles.muted.Render(truncate("current: "+m.cfg.Models.Default, w)) + "\n")
	b.WriteString(m.styles.muted.Render(truncate(hint, w)))
	return b.String()
}

// pickerIDWidth picks the id column width. Presets such as
// auto/best-coding-fast fit whole on an 80-column terminal; a longer catalog
// id gets more room when the description still has space.
func pickerIDWidth(w int, id string) int {
	idW := 21
	if w < 60 {
		idW = w / 3
		if idW < 8 {
			idW = 8
		}
	}
	if len(id) > idW {
		if room := w - 2 - len(id) - 2 - 12; room >= 0 {
			idW = len(id)
		}
	}
	if idW > 28 {
		idW = 28
	}
	if max := w - 4; idW > max {
		idW = max
	}
	if idW < 1 {
		idW = 1
	}
	return idW
}

// shortenWords shortens s at a word boundary with an ellipsis. It never cuts
// a word in half unless one word alone is wider than max.
func shortenWords(s string, max int) string {
	if max < 1 {
		return ""
	}
	if lipgloss.Width(s) <= max {
		return s
	}
	words := strings.Fields(s)
	out := ""
	for _, word := range words {
		candidate := word
		if out != "" {
			candidate = out + " " + word
		}
		if lipgloss.Width(candidate)+1 > max {
			break
		}
		out = candidate
	}
	if out == "" {
		return clipLine(words[0], max)
	}
	return out + "…"
}

// pickerLine is one entry: the real selectable id in a fixed column, then
// what it means. The id is what gets saved, so the picker shows it directly.
func (m *Model) pickerLine(e pickerEntry, selected bool, w int) string {
	idW := pickerIDWidth(w, e.ID)
	id := padRight(clipLine(e.ID, idW), idW)
	descW := w - 2 - idW - 1
	if descW < 1 {
		descW = 1
	}
	desc := e.Desc
	if e.Current {
		if desc != "" {
			desc += " "
		}
		desc += "current"
	}
	desc = shortenWords(desc, descW)
	if selected {
		return m.styles.accent.Render("> "+id+" ") + m.styles.accent.Render(desc)
	}
	return "  " + id + " " + m.styles.muted.Render(desc)
}

// padRight pads s to n columns with spaces.
func padRight(s string, n int) string {
	if w := lipgloss.Width(s); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}
