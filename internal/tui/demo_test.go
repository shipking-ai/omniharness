package tui

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"omniharness/internal/config"
	"omniharness/internal/event"
	"omniharness/internal/runtime"
	"omniharness/internal/task"
	"omniharness/internal/testutil"
)

const (
	demoCols = 100
	demoRows = 30
)

const demoPrompt = "fix the provider fallback race in the streaming pipeline"

const demoAnswer = "Root cause: the provider lookup read the shared client without holding the lock while failover swapped it.\n\n" +
	"- **Fix:** hold the read lock across the lookup in `internal/gateway/fallback.go`, and add a race regression test.\n" +
	"- **Verified:** `go test -race ./internal/gateway` passed."

type demoFrame struct {
	Name string
	Raw  string
}

// demoModel is a real TUI model at a fixed terminal size with realistic
// values: a workspace folder, model, endpoint, masked key, route and quota.
func demoModel(t *testing.T) *Model {
	t.Helper()
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "ok"})
	cfg := config.Default()
	cfg.Persistence.Dir = t.TempDir()
	cfg.Policy.WorkspaceRoot = "~/omniharness"
	cfg.Models.Default = "auto/best-coding"
	cfg.OmniRoute.Endpoint = "http://127.0.0.1:20128"
	cfg.OmniRoute.APIKey = "sk-demo-0000c2b2"
	rt, err := runtime.New(cfg, runtime.Options{Gateway: fake.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	m := New(cfg, rt, "")
	m.styles = makeStylesFor(false, true, true)
	m.width, m.height = demoCols, demoRows
	m.bootDone = true
	m.overlay = OverlayNone
	m.inputFocused = true
	m.lastProvider = "anthropic"
	m.quotaLine = "quota chat 0/200 · ai_credits unlimited"
	m.frame = 0
	return m
}

func applyDemoEvent(m *Model, payload event.Payload) {
	e := event.New(payload)
	e.SessionID = "demo-session"
	e.TaskID = "demo-task"
	m.sessionID = "demo-session"
	m.applyEvent(e)
}

// buildDemoFrames renders the real Model.View() at fixed size with real
// colours, labels, spinner and model footer. Every frame is captured from the
// TUI itself; nothing is drawn by hand.
func buildDemoFrames(t *testing.T) []demoFrame {
	t.Helper()
	oldProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(oldProfile)

	m := demoModel(t)
	frames := []demoFrame{{Name: "home-build", Raw: m.View()}}

	// Real Ctrl+E key through Update: build -> research on the home screen.
	upd, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlE})
	m = upd.(*Model)
	frames = append(frames, demoFrame{Name: "home-research", Raw: m.View()})

	// research -> crazy -> plan -> build, so the task below runs in build mode.
	for i := 0; i < 3; i++ {
		upd, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlE})
		m = upd.(*Model)
	}
	if m.currentMode() != task.ModeBuild {
		t.Fatalf("demo mode = %q, want build", m.currentMode())
	}

	m.sessionID = "demo-session"
	applyDemoEvent(m, &event.TaskCreatedData{Prompt: demoPrompt})
	m.work = workWord{Gerund: "Pondering", Past: "Pondered"}
	m.frame = 0
	m.turnStart = time.Now().Add(-100 * time.Millisecond)
	m.setTurnRoute(m.workingLine(), true)
	applyDemoEvent(m, &event.ModelRequestedData{Provider: "anthropic", Model: "auto/best-coding", Stream: true})
	applyDemoEvent(m, &event.ToolRequestedData{Tool: "read_file", Path: "internal/gateway/fallback.go", Risk: "low"})
	applyDemoEvent(m, &event.ToolFinishedData{Tool: "read_file", Status: "completed", Output: "Read 214 lines from internal/gateway/fallback.go"})
	frames = append(frames, demoFrame{Name: "working", Raw: m.View()})

	m.turnStart = time.Now().Add(-12*time.Second - 300*time.Millisecond)
	applyDemoEvent(m, &event.ModelRespondedData{
		Provider: "anthropic", Model: "auto/best-coding", ResolvedModel: "claude-sonnet-4-6",
		Strategy: "coding:reliable", Attempts: 1, TokensIn: 18400, TokensOut: 742, CostUSD: 0.0412,
	})
	m.metrics.CostUSD = 0.0412
	applyDemoEvent(m, &event.TaskCompletedData{Summary: demoAnswer, Output: demoAnswer})
	frames = append(frames, demoFrame{Name: "completed", Raw: m.View()})
	return frames
}

// --- ANSI -> SVG ------------------------------------------------------------

const demoDefaultFG = "#d5d9e2"

type demoStyle struct {
	fg, bg string
	bold   bool
}

type demoRun struct {
	Text  string
	Style demoStyle
}

func atoiOrZero(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}

func rgbHex(r, g, b int) string {
	if r < 0 {
		r = 0
	}
	if g < 0 {
		g = 0
	}
	if b < 0 {
		b = 0
	}
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

func ansi16Color(n int) string {
	base := []string{
		"#1b1f27", "#f2637e", "#8fd66f", "#e6b955", "#56b6ff", "#c58af9", "#2dd4bf", "#d5d9e2",
	}
	bright := []string{
		"#5c6370", "#ff7b93", "#a6e883", "#f0cc6a", "#7cc4ff", "#d7a4ff", "#4fe3d0", "#ffffff",
	}
	if n < 8 {
		return base[n]
	}
	return bright[n-8]
}

func ansi256Color(n int) string {
	if n < 16 {
		return ansi16Color(n)
	}
	if n >= 232 {
		v := 8 + (n-232)*10
		return rgbHex(v, v, v)
	}
	n -= 16
	r, g, b := n/36, (n/6)%6, n%6
	level := func(v int) int {
		if v == 0 {
			return 0
		}
		return 55 + v*40
	}
	return rgbHex(level(r), level(g), level(b))
}

func applyDemoSGR(st demoStyle, params string) demoStyle {
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		n := atoiOrZero(parts[i])
		switch {
		case n == 0:
			st = demoStyle{fg: demoDefaultFG}
		case n == 1:
			st.bold = true
		case n == 2:
			// Faint is only used by the no-colour fallback; leave the fg.
		case n == 22:
			st.bold = false
		case n == 39:
			st.fg = demoDefaultFG
		case n == 49:
			st.bg = ""
		case n == 38 && i+2 < len(parts) && atoiOrZero(parts[i+1]) == 2 && i+4 < len(parts):
			st.fg = rgbHex(atoiOrZero(parts[i+2]), atoiOrZero(parts[i+3]), atoiOrZero(parts[i+4]))
			i += 4
		case n == 48 && i+2 < len(parts) && atoiOrZero(parts[i+1]) == 2 && i+4 < len(parts):
			st.bg = rgbHex(atoiOrZero(parts[i+2]), atoiOrZero(parts[i+3]), atoiOrZero(parts[i+4]))
			i += 4
		case n == 38 && i+2 < len(parts) && atoiOrZero(parts[i+1]) == 5:
			st.fg = ansi256Color(atoiOrZero(parts[i+2]))
			i += 2
		case n == 48 && i+2 < len(parts) && atoiOrZero(parts[i+1]) == 5:
			st.bg = ansi256Color(atoiOrZero(parts[i+2]))
			i += 2
		case n >= 30 && n <= 37:
			st.fg = ansi16Color(n - 30)
		case n >= 90 && n <= 97:
			st.fg = ansi16Color(n - 90 + 8)
		case n >= 40 && n <= 47:
			st.bg = ansi16Color(n - 40)
		case n >= 100 && n <= 107:
			st.bg = ansi16Color(n - 100 + 8)
		}
	}
	return st
}

// parseDemoANSI splits one rendered TUI row into styled runs, preserving every
// visible character and dropping only the SGR escape sequences.
func parseDemoANSI(line string) []demoRun {
	st := demoStyle{fg: demoDefaultFG}
	var runs []demoRun
	var buf strings.Builder
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		runs = append(runs, demoRun{Text: buf.String(), Style: st})
		buf.Reset()
	}
	for i := 0; i < len(line); {
		if line[i] == 0x1b && i+1 < len(line) && line[i+1] == '[' {
			flush()
			j := i + 2
			for j < len(line) && !(line[j] >= '@' && line[j] <= '~') {
				j++
			}
			if j >= len(line) {
				break
			}
			if line[j] == 'm' {
				st = applyDemoSGR(st, line[i+2:j])
			}
			i = j + 1
			continue
		}
		buf.WriteByte(line[i])
		i++
	}
	flush()
	return runs
}

func renderDemoSVG(frames []demoFrame) string {
	const (
		padX   = 24.0
		padTop = 58.0
		lineH  = 17.5
		fontSz = 12.5
		colW   = 7.52
		hold   = 3.0
		bg     = "#0e1016"
		chrome = "#14171f"
		edge   = "#262b38"
	)
	width := int(padX*2 + colW*demoCols)
	height := int(padTop + lineH*demoRows + 22)
	total := hold * float64(len(frames))
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace" font-size="%.1f" role="img" aria-label="OmniHarness Go terminal UI: the home mode dial cycling from build to research with Ctrl+E, a task running with the spinner and model footer, and the completed answer">`+"\n", width, height, width, height, fontSz)
	fmt.Fprintf(&b, `  <rect x="0.5" y="0.5" width="%d" height="%d" rx="12" fill="%s" stroke="%s"/>`+"\n", width-1, height-1, bg, edge)
	fmt.Fprintf(&b, `  <path d="M12 0.5 H%d A11.5 11.5 0 0 1 %d 12 V40 H0.5 V12 A11.5 11.5 0 0 1 12 0.5 Z" fill="%s" stroke="%s"/>`+"\n", width-12, width-1, chrome, edge)
	b.WriteString(`  <circle cx="24" cy="20.5" r="6" fill="#f2637e"/>` + "\n")
	b.WriteString(`  <circle cx="46" cy="20.5" r="6" fill="#e6b955"/>` + "\n")
	b.WriteString(`  <circle cx="68" cy="20.5" r="6" fill="#8fd66f"/>` + "\n")
	b.WriteString(`  <text x="96" y="25" fill="#8b93a7" letter-spacing="1.5">omniharness</text>` + "\n")

	step := 1.0 / float64(len(frames))
	for index, frame := range frames {
		start := float64(index) * step
		times := []float64{0, maxFloat(0, start-0.01), start, start + step - 0.01, minFloat(1, start+step), 1}
		values := []int{0, 0, 1, 1, 0, 0}
		if index == 0 {
			values[0], values[1] = 1, 1
		}
		if index == len(frames)-1 {
			values[len(values)-1] = 1
		}
		opacity := 0
		if index == 0 {
			opacity = 1
		}
		fmt.Fprintf(&b, `  <g opacity="%d" data-frame="%s">`+"\n", opacity, html.EscapeString(frame.Name))
		valueStrings := make([]string, len(values))
		timeStrings := make([]string, len(times))
		for i := range values {
			valueStrings[i] = strconv.Itoa(values[i])
			timeStrings[i] = fmt.Sprintf("%.4f", times[i])
		}
		fmt.Fprintf(&b, `    <animate attributeName="opacity" dur="%.1fs" repeatCount="indefinite" values="%s" keyTimes="%s"/>`+"\n", total, strings.Join(valueStrings, ";"), strings.Join(timeStrings, ";"))

		lines := strings.Split(frame.Raw, "\n")
		for row, line := range lines {
			runs := parseDemoANSI(line)
			baseline := padTop + lineH*float64(row)
			col := 0
			for _, run := range runs {
				widthCols := utf8.RuneCountInString(run.Text)
				if run.Style.bg != "" && widthCols > 0 {
					fmt.Fprintf(&b, `    <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`+"\n",
						padX+float64(col)*colW, baseline-lineH+3.5, float64(widthCols)*colW, lineH, run.Style.bg)
				}
				col += widthCols
			}
			if strings.TrimSpace(plainLine(line)) == "" {
				continue
			}
			fmt.Fprintf(&b, `    <text x="%.1f" y="%.1f" data-row="%d" xml:space="preserve">`, padX, baseline, row)
			for _, run := range runs {
				weight := ""
				if run.Style.bold {
					weight = ` font-weight="600"`
				}
				fg := run.Style.fg
				if fg == "" {
					fg = demoDefaultFG
				}
				fmt.Fprintf(&b, `<tspan fill="%s"%s>%s</tspan>`, fg, weight, html.EscapeString(run.Text))
			}
			b.WriteString("</text>\n")
		}
		b.WriteString("  </g>\n")
	}
	b.WriteString("</svg>\n")
	return b.String()
}

func plainLine(line string) string {
	var b strings.Builder
	for _, run := range parseDemoANSI(line) {
		b.WriteString(run.Text)
	}
	return b.String()
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// --- verification -----------------------------------------------------------

// parseDemoSVG collects the text rows of each animated frame from the SVG.
func parseDemoSVG(text string) (map[string][]string, error) {
	dec := xml.NewDecoder(strings.NewReader(text))
	frames := map[string][]string{}
	currentFrame := ""
	var currentRow strings.Builder
	rowIndex := 0
	inText := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "g" {
				for _, a := range t.Attr {
					if a.Name.Local == "data-frame" {
						currentFrame = a.Value
						frames[currentFrame] = make([]string, demoRows)
					}
				}
			}
			if t.Name.Local == "text" && currentFrame != "" {
				for _, a := range t.Attr {
					if a.Name.Local == "data-row" {
						rowIndex = atoiOrZero(a.Value)
						currentRow.Reset()
						inText = true
					}
				}
			}
		case xml.CharData:
			if inText {
				currentRow.Write([]byte(t))
			}
		case xml.EndElement:
			if t.Name.Local == "text" && inText {
				if rowIndex >= 0 && rowIndex < len(frames[currentFrame]) {
					frames[currentFrame][rowIndex] = currentRow.String()
				}
				inText = false
			}
			if t.Name.Local == "g" && currentFrame != "" {
				currentFrame = ""
			}
		}
	}
	return frames, nil
}

func demoRepoTargets() []string {
	return []string{
		filepath.Join("..", "..", ".github", "assets", "omniharness-demo.svg"),
		filepath.Join("..", "..", "landing", "assets", "demo.svg"),
	}
}

// TestWriteDemoSVG regenerates the README and landing demo SVGs from the real
// TUI render. It only writes when UPDATE_TUI_DEMO=1 is set.
func TestWriteDemoSVG(t *testing.T) {
	if os.Getenv("UPDATE_TUI_DEMO") != "1" {
		t.Skip("set UPDATE_TUI_DEMO=1 to regenerate the TUI demo SVG")
	}
	frames := buildDemoFrames(t)
	svg := renderDemoSVG(frames)
	for _, target := range demoRepoTargets() {
		if err := os.WriteFile(target, []byte(svg), 0o644); err != nil {
			t.Fatalf("write %s: %v", target, err)
		}
		t.Logf("wrote %s", target)
	}
}

// TestDemoSVGMatchesTUI checks that every text row in the committed SVG is
// exactly the row Model.View() prints for that frame, and that both copies
// are identical.
func TestDemoSVGMatchesTUI(t *testing.T) {
	frames := buildDemoFrames(t)
	targets := demoRepoTargets()
	first, err := os.ReadFile(targets[0])
	if err != nil {
		t.Fatalf("read %s: %v", targets[0], err)
	}
	second, err := os.ReadFile(targets[1])
	if err != nil {
		t.Fatalf("read %s: %v", targets[1], err)
	}
	if string(first) != string(second) {
		t.Fatal("landing/assets/demo.svg and .github/assets/omniharness-demo.svg differ")
	}
	if !strings.Contains(string(first), `stroke="#262b38"`) || !strings.Contains(string(first), "#5ea5ff") {
		t.Fatalf("demo SVG does not carry the TUI's real truecolor palette")
	}
	svgFrames, err := parseDemoSVG(string(first))
	if err != nil {
		t.Fatalf("parse SVG: %v", err)
	}
	for _, frame := range frames {
		if !strings.Contains(frame.Raw, "\x1b[") {
			t.Fatalf("frame %s has no ANSI colour: Model.View() did not render in truecolor", frame.Name)
		}
		rows, ok := svgFrames[frame.Name]
		if !ok {
			t.Fatalf("SVG is missing frame %q", frame.Name)
		}
		want := strings.Split(plain(frame.Raw), "\n")
		if len(want) != demoRows {
			t.Fatalf("frame %s has %d rows, want %d", frame.Name, len(want), demoRows)
		}
		for row, line := range want {
			wantRow := strings.TrimRight(line, " ")
			gotRow := strings.TrimRight(rows[row], " ")
			if gotRow != wantRow {
				t.Fatalf("frame %s row %d text differs from Model.View():\n got: %q\nwant: %q", frame.Name, row, gotRow, wantRow)
			}
		}
	}
}
