package tui

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestThemeTruecolorPaletteMatchesReference(t *testing.T) {
	dark := themePalette(false, true)
	want := palette{
		accent:      "#5EA5FF",
		dim:         "#999999",
		subtle:      "#505050",
		success:     "#4EBA65",
		err:         "#FF6B80",
		warning:     "#FFC107",
		rule:        "#888888",
		userBg:      "#1F3A5F",
		userFg:      "#EAF2FF",
		assistantBg: "#262626",
		assistantFg: "#E6E6E6",
	}
	if dark != want {
		t.Fatalf("dark truecolor palette = %+v, want %+v", dark, want)
	}
	light := themePalette(true, true)
	if light == dark {
		t.Fatalf("light theme uses the same palette as dark: %+v", light)
	}
	for _, field := range []string{
		light.accent, light.dim, light.subtle, light.success, light.err, light.warning, light.rule,
		light.userBg, light.userFg, light.assistantBg, light.assistantFg,
	} {
		if !strings.HasPrefix(field, "#") || len(field) != 7 {
			t.Errorf("light palette value %q is not a truecolor hex value", field)
		}
	}
}

func TestThemeFallsBackToNearestANSIColor(t *testing.T) {
	p := themePalette(false, false)
	if p != ansi16Palette {
		t.Fatalf("fallback palette = %+v, want the ANSI 16 mapping %+v", p, ansi16Palette)
	}
	for name, value := range map[string]string{
		"accent": p.accent, "dim": p.dim, "subtle": p.subtle, "success": p.success,
		"err": p.err, "warning": p.warning, "rule": p.rule,
		"userBg": p.userBg, "userFg": p.userFg, "assistantBg": p.assistantBg, "assistantFg": p.assistantFg,
	} {
		if strings.HasPrefix(value, "#") {
			t.Errorf("fallback %s value %q is still a truecolor hex", name, value)
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 15 {
			t.Errorf("fallback %s value %q is not an ANSI 16-colour index", name, value)
		}
	}
}

func TestThemeDetectionFromEnvironment(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	// Truecolor advertisement.
	for _, tc := range []struct {
		env  map[string]string
		goos string
		want bool
	}{
		{map[string]string{"COLORTERM": "truecolor"}, "linux", true},
		{map[string]string{"COLORTERM": "24bit"}, "linux", true},
		{map[string]string{"TERM": "xterm-direct"}, "linux", true},
		{map[string]string{"TERM": "xterm-256color"}, "linux", false},
		{map[string]string{"COLORTERM": "truecolor"}, "windows", true},
		// Modern Windows consoles advertise 24-bit colour.
		{map[string]string{}, "windows", true},
	} {
		if got := envTruecolor(env(tc.env), tc.goos); got != tc.want {
			t.Errorf("envTruecolor(%v, %s) = %v, want %v", tc.env, tc.goos, got, tc.want)
		}
	}

	// Light/dark from COLORFGBG.
	for _, tc := range []struct {
		fgbg string
		want bool
	}{
		{"", false},
		{"15;0", false},
		{"0;0", false},
		{"0;15", true},
		{"0;7", true},
		{"0;8", false},
	} {
		if got := envLightTheme(env(map[string]string{"COLORFGBG": tc.fgbg})); got != tc.want {
			t.Errorf("envLightTheme(%q) = %v, want %v", tc.fgbg, got, tc.want)
		}
	}

	// The live detection on this machine: Windows 10+ consoles get truecolor.
	if runtime.GOOS == "windows" && !detectTruecolor() {
		t.Errorf("Windows terminal detection did not advertise truecolor")
	}
}

func TestMakeStylesUsesChosenPalette(t *testing.T) {
	if got := makeStylesFor(false, true, true).palette; got != darkPalette {
		t.Errorf("dark styles palette = %+v, want dark", got)
	}
	if got := makeStylesFor(true, true, true).palette; got != lightPalette {
		t.Errorf("light styles palette = %+v, want light", got)
	}
	if got := makeStylesFor(false, false, true).palette; got != ansi16Palette {
		t.Errorf("16-colour styles palette = %+v, want ANSI 16", got)
	}
}

func TestComposerUsesPromptRuleColour(t *testing.T) {
	styles := makeStylesFor(false, true, true)
	if styles.rule.GetForeground() != lipgloss.Color("#888888") {
		t.Fatalf("composer rule colour = %v, want #888888", styles.rule.GetForeground())
	}
	if styles.muted.GetForeground() != lipgloss.Color("#999999") {
		t.Fatalf("dim colour = %v, want #999999", styles.muted.GetForeground())
	}
	if styles.subtle.GetForeground() != lipgloss.Color("#505050") {
		t.Fatalf("subtle colour = %v, want #505050", styles.subtle.GetForeground())
	}
	ok := styles.ok.GetForeground()
	if ok != lipgloss.Color("#4EBA65") {
		t.Fatalf("success colour = %v, want #4EBA65", ok)
	}
}
