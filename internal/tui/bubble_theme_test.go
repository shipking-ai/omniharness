package tui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestBubbleThemeColors(t *testing.T) {
	dark := themePalette(false, true)
	if dark.userBg != "#1F3A5F" || dark.userFg != "#EAF2FF" {
		t.Errorf("dark user bubble = %q on %q, want #EAF2FF on #1F3A5F", dark.userFg, dark.userBg)
	}
	if dark.assistantBg != "#262626" || dark.assistantFg != "#E6E6E6" {
		t.Errorf("dark assistant bubble = %q on %q, want #E6E6E6 on #262626", dark.assistantFg, dark.assistantBg)
	}
	light := themePalette(true, true)
	if light.userBg == dark.userBg || light.assistantBg == dark.assistantBg {
		t.Errorf("light bubbles use the dark tints: %+v", light)
	}
	for _, v := range []string{light.userBg, light.userFg, light.assistantBg, light.assistantFg} {
		if !strings.HasPrefix(v, "#") || len(v) != 7 {
			t.Errorf("light bubble value %q is not a truecolor hex", v)
		}
	}

	fallback := themePalette(false, false)
	for name, v := range map[string]string{
		"userBg": fallback.userBg, "userFg": fallback.userFg,
		"assistantBg": fallback.assistantBg, "assistantFg": fallback.assistantFg,
	} {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 15 {
			t.Errorf("fallback %s = %q, want an ANSI 16-colour index", name, v)
		}
	}

	styles := makeStylesFor(false, true, true)
	if styles.userBubble.GetBackground() != lipgloss.Color(dark.userBg) {
		t.Errorf("user bubble background = %v, want %v", styles.userBubble.GetBackground(), dark.userBg)
	}
	if styles.assistantBubble.GetBackground() != lipgloss.Color(dark.assistantBg) {
		t.Errorf("assistant bubble background = %v, want %v", styles.assistantBubble.GetBackground(), dark.assistantBg)
	}
	if styles.userBubble.GetForeground() != lipgloss.Color(dark.userFg) {
		t.Errorf("user bubble foreground = %v, want %v", styles.userBubble.GetForeground(), dark.userFg)
	}
	if styles.assistantBubble.GetForeground() != lipgloss.Color(dark.assistantFg) {
		t.Errorf("assistant bubble foreground = %v, want %v", styles.assistantBubble.GetForeground(), dark.assistantFg)
	}
}

func TestWorkWordsAreVariedAndPastTense(t *testing.T) {
	if len(workWords) < 15 {
		t.Fatalf("workWords has %d entries, want at least 15", len(workWords))
	}
	seen := map[string]bool{}
	for _, w := range workWords {
		if w.Gerund == "" || w.Past == "" {
			t.Errorf("work word %+v has an empty half", w)
			continue
		}
		if seen[w.Gerund] {
			t.Errorf("work word %q is listed twice", w.Gerund)
		}
		seen[w.Gerund] = true
		if w.Past == w.Gerund {
			t.Errorf("work word %q has no past-tense form", w.Gerund)
		}
	}
	got := pickWorkWord()
	found := false
	for _, w := range workWords {
		if w == got {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("pickWorkWord returned %+v, which is not in workWords", got)
	}
}
