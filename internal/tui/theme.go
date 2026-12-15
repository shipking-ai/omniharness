package tui

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// palette is the resolved set of colours for one terminal theme. The values
// are lipgloss colour strings: #rrggbb for truecolor, or an ANSI 16-colour
// index when the terminal does not advertise truecolor.
type palette struct {
	accent  string
	dim     string
	subtle  string
	success string
	err     string
	warning string
	rule    string
	// Chat bubbles: a subtle tint behind the user's and the assistant's
	// messages, with a foreground that stays readable on that tint.
	userBg      string
	userFg      string
	assistantBg string
	assistantFg string
}

// darkPalette carries the reference values. The accent stays omniharness blue
// rather than borrowing another product's brand colour.
var darkPalette = palette{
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

// lightPalette is the same roles tuned for a light terminal background, with
// enough contrast to stay readable on white.
var lightPalette = palette{
	accent:      "#1F6FD6",
	dim:         "#6B6B6B",
	subtle:      "#A8A8A8",
	success:     "#248A43",
	err:         "#C9384D",
	warning:     "#9A6A00",
	rule:        "#8A8A8A",
	userBg:      "#DCEBFF",
	userFg:      "#10233B",
	assistantBg: "#F0F0F0",
	assistantFg: "#1A1A1A",
}

// ansi16Palette maps every role to its nearest ANSI 16-colour index for
// terminals that do not advertise truecolor.
var ansi16Palette = palette{
	accent:      "12", // bright blue
	dim:         "8",  // bright black (grey)
	subtle:      "8",
	success:     "10", // bright green
	err:         "9",  // bright red
	warning:     "11", // bright yellow
	rule:        "8",
	userBg:      "4",  // blue
	userFg:      "15", // bright white
	assistantBg: "8",  // bright black (grey)
	assistantFg: "15", // bright white
}

// themePalette picks the colours for the terminal: truecolor light or dark, or
// the 16-colour fallback when truecolor is not advertised.
func themePalette(light, truecolor bool) palette {
	if !truecolor {
		return ansi16Palette
	}
	if light {
		return lightPalette
	}
	return darkPalette
}

// envTruecolor reports whether the environment advertises 24-bit colour.
// Windows consoles (Windows 10 build 14931 and later) advertise truecolor even
// without COLORTERM, and lipgloss/termenv select the same profile there; a
// non-Windows terminal without COLORTERM or a direct terminfo capability gets
// the 16-colour fallback.
func envTruecolor(env func(string) string, goos string) bool {
	ct := strings.ToLower(strings.TrimSpace(env("COLORTERM")))
	if ct == "truecolor" || ct == "24bit" {
		return true
	}
	term := strings.ToLower(strings.TrimSpace(env("TERM")))
	if strings.Contains(term, "truecolor") || strings.Contains(term, "direct") || strings.Contains(term, "kitty") {
		return true
	}
	if goos == "windows" {
		return true
	}
	return false
}

// envLightTheme reads the terminal background from COLORFGBG ("fg;bg").
// Background 7 (white) or 15 (bright white) means a light terminal.
func envLightTheme(env func(string) string) bool {
	v := strings.TrimSpace(env("COLORFGBG"))
	if v == "" {
		return false
	}
	parts := strings.Split(v, ";")
	bg, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return false
	}
	return bg == 7 || bg == 15
}

func detectTruecolor() bool {
	return envTruecolor(os.Getenv, runtime.GOOS)
}

func detectLightTheme() bool {
	return envLightTheme(os.Getenv)
}

// detectTerminalTheme reports the theme for this terminal.
func detectTerminalTheme() (light, truecolor bool) {
	return detectLightTheme(), detectTruecolor()
}
