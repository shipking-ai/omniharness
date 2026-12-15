package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/combo"
	"omniharness/internal/config"
)

// pickerModel is a TUI with all three sources of the picker populated. None of
// it reaches a network: the account combos and the catalog are state.
func pickerModel(t *testing.T) *Model {
	t.Helper()
	m, _ := newTestModel(t)
	m.width, m.height = 100, 48
	m.accountCombos = []accountCombo{
		{Name: "free-stack", Strategy: "intelligent-auto", Models: []string{"nw/deepseek-v4"}},
		{Name: "kimi-coding", Strategy: "priority"},
	}
	m.catalog = []string{"nw/deepseek-v4", "moonshot/kimi-k3"}
	m.overlay = OverlayModelPicker
	return m
}

// typeFilter sends one printable rune per character, the way a terminal does.
func typeFilter(t *testing.T, m *Model, text string) *Model {
	t.Helper()
	for _, r := range text {
		m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

// The picker has one list in one order — presets, account combos, catalog
// models — and it fits the panel at every width anyone runs a terminal at.
func TestPickerShowsThreeGroupsAtEveryWidth(t *testing.T) {
	for _, w := range []int{80, 100, 140} {
		m := pickerModel(t)
		m.width = w
		frame := m.renderModelPicker()
		for _, want := range []string{"presets", "your combos", "catalog models", "cheap", "free-stack", "kimi-k3"} {
			if !strings.Contains(frame, want) {
				t.Fatalf("width %d: picker does not show %q:\n%s", w, want, frame)
			}
		}
		limit := m.overlayWidth() - 2
		for _, line := range strings.Split(frame, "\n") {
			if got := lipgloss.Width(line); got > limit {
				t.Fatalf("width %d: line is %d columns, limit %d: %q", w, got, limit, line)
			}
		}
	}
}

// The picker shows the real selectable id, and descriptions stay whole at
// 80 and 100 columns instead of ending mid-word.
func TestPickerShowsRealIDsAndFullDescriptions(t *testing.T) {
	for _, w := range []int{80, 100} {
		m := pickerModel(t)
		m.width = w
		frame := m.renderModelPicker()
		for _, want := range []string{
			"auto/best-chat", "auto/best-coding", "auto/best-coding-fast",
			"best general chat model", "best provisioned model for coding work",
			"best provisioned model for deep reasoning",
		} {
			if !strings.Contains(frame, want) {
				t.Errorf("width %d: picker is missing %q:\n%s", w, want, frame)
			}
		}
		for _, bad := range []string{"coding wo…", "deep reas…"} {
			if strings.Contains(frame, bad) {
				t.Errorf("width %d: description cut mid-word %q:\n%s", w, bad, frame)
			}
		}
	}
}

func TestShortenWordsCutsAtWordBoundary(t *testing.T) {
	if got := shortenWords("alpha beta gamma", 12); got != "alpha beta…" {
		t.Fatalf("shortenWords = %q, want alpha beta…", got)
	}
	if got := shortenWords("short enough", 20); got != "short enough" {
		t.Fatalf("shortenWords changed a string that fits: %q", got)
	}
}

// Enter returns the id under the cursor, not the old current value. Setup
// must save what the person highlighted.
func TestPickerEnterReturnsHighlightedID(t *testing.T) {
	m := pickerModel(t)
	m.cfg.Models.Default = "free-stack"
	m.configPath = ""
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pickedID != "auto/best-chat" {
		t.Fatalf("pickedID = %q, want auto/best-chat", m.pickedID)
	}
	if m.cfg.Models.Default != "auto/best-chat" {
		t.Fatalf("model = %q, want auto/best-chat", m.cfg.Models.Default)
	}
}

// A typed filter searches all three groups at once, and a group with no match
// takes its heading with it.
func TestPickerFiltersAcrossGroups(t *testing.T) {
	m := pickerModel(t)
	m = typeFilter(t, m, "kimi")
	frame := m.renderModelPicker()
	if !strings.Contains(frame, "kimi-k3") {
		t.Fatalf("filter `kimi` lost the catalog model:\n%s", frame)
	}
	if strings.Contains(frame, "free-stack") {
		t.Fatalf("filter `kimi` kept an account combo that does not match:\n%s", frame)
	}

	m = pickerModel(t)
	m = typeFilter(t, m, "cheap")
	frame = m.renderModelPicker()
	if !strings.Contains(frame, "cheap") || !strings.Contains(frame, "presets") {
		t.Fatalf("filter `cheap` lost the preset:\n%s", frame)
	}
	if strings.Contains(frame, "catalog models") {
		t.Fatalf("filter `cheap` kept a group with no match:\n%s", frame)
	}

	// Backspace widens the list again: with four characters removed the
	// filter is empty and every group is back.
	back := pickerModel(t)
	back = typeFilter(t, back, "kimi")
	for i := 0; i < 4; i++ {
		back, _ = update(t, back, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	frame = back.renderModelPicker()
	for _, want := range []string{"presets", "your combos", "catalog models"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("backspace did not restore %q:\n%s", want, frame)
		}
	}
}

// Enter saves the highlighted entry to the same config `stack set` writes.
func TestPickerSavesTheChoice(t *testing.T) {
	m := pickerModel(t)
	m.configPath = filepath.Join(t.TempDir(), "cfg.toml")

	m = typeFilter(t, m, "moonshot")
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.overlay != OverlayNone {
		t.Fatalf("overlay = %v, want closed after select", m.overlay)
	}
	cfg, err := config.Load(m.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Models.Default != "moonshot/kimi-k3" {
		t.Fatalf("saved combo = %q, want moonshot/kimi-k3", cfg.Models.Default)
	}
}

// Esc leaves the file and the run's model exactly as they were.
func TestPickerEscChangesNothing(t *testing.T) {
	m := pickerModel(t)
	path := filepath.Join(t.TempDir(), "cfg.toml")
	m.configPath = path
	before := m.cfg.Models.Default
	m = typeFilter(t, m, "kimi")
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	if m.overlay != OverlayNone {
		t.Fatalf("overlay = %v, want closed", m.overlay)
	}
	if m.cfg.Models.Default != before {
		t.Fatalf("model changed to %q on cancel", m.cfg.Models.Default)
	}
	if _, err := config.Load(path); err == nil {
		if cfg, _ := config.Load(path); cfg.Models.Default != before {
			t.Fatalf("cancel wrote %q to the config", cfg.Models.Default)
		}
	}
}

// With the gateway down the picker still works: presets only, one plain line
// saying so, and nothing that came from the gateway.
func TestPickerOfflineShowsPresetsAndSaysSo(t *testing.T) {
	m := pickerModel(t)
	m.accountCombos = nil
	m.catalog = nil
	m.catalogErr = true
	m.combosErr = true

	frame := m.renderModelPicker()
	if !strings.Contains(frame, "the gateway did not answer") {
		t.Fatalf("offline picker does not say the gateway did not answer:\n%s", frame)
	}
	if !strings.Contains(frame, "cheap") || !strings.Contains(frame, "presets") {
		t.Fatalf("offline picker lost the presets:\n%s", frame)
	}
	if strings.Contains(frame, "free-stack") || strings.Contains(frame, "kimi-k3") {
		t.Fatalf("offline picker offers what the gateway gave:\n%s", frame)
	}
	for _, e := range m.pickerEntries() {
		if !combo.IsAuto(e.ID) {
			t.Fatalf("offline picker offers %q, which is not a built-in preset", e.ID)
		}
	}
}

// The entry in use is marked, and only one entry is marked.
func TestPickerMarksTheCurrentCombo(t *testing.T) {
	m := pickerModel(t)
	m.cfg.Models.Default = "auto/cheap"

	current := 0
	for _, e := range m.pickerEntries() {
		if e.Current {
			current++
			if e.ID != "auto/cheap" {
				t.Fatalf("marked %q as current, want auto/cheap", e.ID)
			}
		}
	}
	if current != 1 {
		t.Fatalf("%d entries marked current, want 1", current)
	}
	if !strings.Contains(m.renderModelPicker(), "current") {
		t.Fatalf("the frame does not mark the current entry:\n%s", m.renderModelPicker())
	}
}

// A long list scrolls: the highlighted entry stays on screen.
func TestPickerScrollsToTheSelectedRow(t *testing.T) {
	m := pickerModel(t)
	m.width, m.height = 100, 20
	m.overlay = OverlayModelPicker
	entries := m.pickerEntries()

	for i := 0; i < len(entries)-1; i++ {
		m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	last := entries[len(entries)-1]
	if m.pickerSel != len(entries)-1 {
		t.Fatalf("pickerSel = %d, want %d", m.pickerSel, len(entries)-1)
	}
	frame := m.renderModelPicker()
	if !strings.Contains(frame, last.ID) {
		t.Fatalf("the selected last entry %q is off screen:\n%s", last.ID, frame)
	}
}

// The live catalog here lists 10,550 models. The group shows a few and says
// how many more there are; a filter still reaches all of them.
func TestPickerCapsTheCatalogUntilFiltered(t *testing.T) {
	m := pickerModel(t)
	m.catalog = m.catalog[:0]
	for i := 0; i < 200; i++ {
		m.catalog = append(m.catalog, fmt.Sprintf("nw/model-%03d", i))
	}

	frame := m.renderModelPicker()
	if !strings.Contains(frame, "more — type to search") {
		t.Fatalf("the capped catalog does not say how many are left:\n%s", frame)
	}
	if n := len(m.filteredEntries()); n > len(combo.Presets())+2+pickerCatalogIdle {
		t.Fatalf("%d entries with nothing typed, want at most presets + combos + %d", n, pickerCatalogIdle)
	}

	m = typeFilter(t, m, "model-199")
	entries := m.filteredEntries()
	if len(entries) != 1 || entries[0].ID != "nw/model-199" {
		t.Fatalf("filter `model-199` = %v, want the last catalog model", entries)
	}
}

// A real account combo lists 1392 models. The picker shows a few and counts
// the rest instead of one line no panel can show.
func TestPickerComboDescriptionStopsAtThreeModels(t *testing.T) {
	m := pickerModel(t)
	m.accountCombos = []accountCombo{{
		Name: "free-stack", Strategy: "auto",
		Models: []string{"if/kimi-k2-thinking", "if/qwen3-coder-plus", "if/deepseek-v3.2", "nvidia/llama-3.3-70b-instruct", "xao/grok-4.5"},
	}}
	var desc string
	for _, e := range m.filteredEntries() {
		if e.ID == "free-stack" {
			desc = e.Desc
		}
	}
	if !strings.Contains(desc, "+2 more") {
		t.Fatalf("combo description = %q, want the count of the rest", desc)
	}
	if strings.Contains(desc, "xao/grok-4.5") {
		t.Fatalf("combo description lists every model: %q", desc)
	}
}

// The footer shows the gateway's headroom line when it reported one, and
// nothing when it did not: an absent line says "not reported". It shows the
// clean words: chat 0/200 · credits unlimited.
func TestFooterShowsTheQuotaLine(t *testing.T) {
	m, _ := newTestModel(t)
	m.width, m.height = 120, 30
	if strings.Contains(m.renderFooter(), "chat 0/200") || strings.Contains(m.renderFooter(), "credits") {
		t.Fatalf("the footer invented a quota:\n%s", m.renderFooter())
	}

	m2, _ := update(t, m, usageMsg{Line: "quota chat 0/200 · ai_credits unlimited"})
	footer := m2.renderFooter()
	if !strings.Contains(footer, "chat 0/200") || !strings.Contains(footer, "credits unlimited") {
		t.Fatalf("the footer does not show the quota line in readable words:\n%s", footer)
	}
	if strings.Contains(footer, "ai_credits") || strings.Contains(footer, "quota chat") {
		t.Fatalf("the footer still uses the gateway's raw quota words:\n%s", footer)
	}
}
