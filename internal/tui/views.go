package tui

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/event"
	"omniharness/internal/mcp"
	"omniharness/internal/memory"
	"omniharness/internal/version"
)

var (
	pAccent = lipgloss.Color("#5EA5FF")
	pOK     = lipgloss.Color("#3DDC84")
	pErr    = lipgloss.Color("#FF6B6B")
	pWarn   = lipgloss.Color("#FFB020")
	pMuted  = lipgloss.Color("#8A93A3")
)

var spinnerFrames = []string{"|", "/", "-", "\\"}

const (
	screenMargin = 2
	inputBoxMax  = 76
)

func (m *Model) spinner() string {
	return spinnerFrames[m.frame%len(spinnerFrames)]
}

func last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

// View renders the full screen. Every line is exactly the terminal's width
// and the frame has exactly the terminal's height, so nothing wraps and the
// status bar always sits on the last row.
func (m *Model) View() string {
	if m.width == 0 {
		m.width = 100
	}
	if m.height == 0 {
		m.height = 24
	}

	if m.overlay == OverlayBoot {
		return m.renderBoot()
	}

	base := m.renderBase()
	if m.overlay != OverlayNone {
		return m.placeOverlay(base, m.renderOverlay())
	}
	return base
}

// home reports whether the home screen is showing: no task has been run yet
// in this view, so the welcome block takes the place of the transcript.
func (m *Model) home() bool {
	return len(m.conversation) == 0 && m.previewText == "" && !m.running
}

// renderBase composes the body, the prompt box, the hint and the status bar.
func (m *Model) renderBase() string {
	footer := strings.Split(m.renderFooter(), "\n")
	avail := m.height - len(footer)
	if avail < 0 {
		// A terminal shorter than the bottom chrome: keep the last lines.
		footer = footer[len(footer)+avail:]
		avail = 0
	}
	spacer := 0
	if avail >= 4 {
		spacer = 1
		avail--
	}
	bodyH := avail

	var body []string
	if bodyH > 0 {
		if m.home() {
			body = m.welcomeLines()
		} else {
			body = m.chatLines()
		}
	}
	if len(body) > bodyH {
		body = body[len(body)-bodyH:]
	}

	lines := make([]string, 0, m.height)
	lines = append(lines, body...)
	for len(lines) < bodyH {
		lines = append(lines, "")
	}
	if spacer == 1 {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return fitFrame(lines, m.width, m.height)
}

// fitFrame clips each line to the width and makes the frame exactly height
// rows. It never wraps a line: a value too wide is shortened with an ellipsis.
func fitFrame(lines []string, width, height int) string {
	if len(lines) > height {
		lines = lines[len(lines)-height:]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	out := make([]string, height)
	for i := 0; i < height; i++ {
		line := strings.ReplaceAll(lines[i], "\r", "")
		out[i] = padToWidth(clipStyled(line, width), width)
	}
	return strings.Join(out, "\n")
}

// clipStyled shortens a styled line to max columns, marking the cut with an
// ellipsis. Lipgloss measures the visible columns, not the escape codes.
func clipStyled(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= max {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(max).Render(clipLine(s, max))
}

// clipLine truncates a plain line to max columns and marks the cut.
func clipLine(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	target := max - 1
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > target {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}

func padToWidth(s string, width int) string {
	if n := width - lipgloss.Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

// workspaceDir is the folder the welcome line names: the configured
// workspace root, or the folder the harness was started in.
func (m *Model) workspaceDir() string {
	dir := m.cfg.Policy.WorkspaceRoot
	if dir == "" {
		if wd, err := os.Getwd(); err == nil {
			dir = wd
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && dir != "" {
		if dir == home {
			dir = "~"
		} else {
			for _, sep := range []string{string(os.PathSeparator), "/"} {
				if strings.HasPrefix(dir, home+sep) {
					dir = "~" + dir[len(home):]
					break
				}
			}
		}
	}
	return strings.ReplaceAll(dir, "\\", "/")
}

// welcomeLines is the home screen's welcome block: a two-line mark, the name
// and the version, then one dim line with the folder, the model and the
// gateway. Left-aligned with a margin, never full-bleed.
func (m *Model) welcomeLines() []string {
	margin := screenMargin
	markStyle := m.styles.accent
	nameStyle := lipgloss.NewStyle().Bold(true)
	dim := m.styles.muted

	line1 := spaces(margin) + markStyle.Render("█▀█ █ █") + "  " +
		nameStyle.Render("omniharness") + "  " + dim.Render(version.Short())
	line2 := spaces(margin) + markStyle.Render("█▄█ █▀█")

	folder := m.workspaceDir()
	model := m.cfg.Models.Default
	endpoint := m.cfg.OmniRoute.Endpoint
	avail := m.width - margin

	tailParts := make([]string, 0, 2)
	if model != "" {
		tailParts = append(tailParts, model)
	}
	if endpoint != "" {
		tailParts = append(tailParts, endpoint)
	}
	tail := strings.Join(tailParts, " · ")

	var meta string
	switch {
	case folder == "":
		meta = tail
	case tail == "":
		meta = clipLine(folder, avail)
	case lipgloss.Width(folder)+3+lipgloss.Width(tail) <= avail:
		meta = folder + " · " + tail
	default:
		budget := avail - 3 - lipgloss.Width(tail)
		if budget < 8 {
			meta = clipLine(folder+" · "+tail, avail)
		} else {
			meta = clipLine(folder, budget) + " · " + tail
			if lipgloss.Width(meta) > avail {
				meta = clipLine(meta, avail)
			}
		}
	}
	metaLine := spaces(margin) + dim.Render(meta)

	return []string{line1, line2, "", metaLine}
}

// wrapPlain splits plain text into lines no wider than max columns. Long
// words are cut, never left to overflow.
func wrapPlain(s string, max int) []string {
	if max < 1 {
		max = 1
	}
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		raw = strings.TrimRight(raw, " \t")
		if strings.TrimSpace(raw) == "" {
			out = append(out, "")
			continue
		}
		cur := ""
		for _, word := range strings.Fields(raw) {
			for word != "" {
				rem := max - lipgloss.Width(cur)
				if cur != "" {
					rem--
				}
				if lipgloss.Width(word) <= rem {
					if cur != "" {
						cur += " " + word
					} else {
						cur = word
					}
					break
				}
				if cur != "" {
					out = append(out, cur)
					cur = ""
					continue
				}
				head, rest := cutPlain(word, max)
				out = append(out, head)
				word = rest
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

// cutPlain takes the longest rune prefix of s that fits in max columns.
func cutPlain(s string, max int) (string, string) {
	if max < 1 {
		max = 1
	}
	runes := []rune(s)
	w, n := 0, 0
	for _, r := range runes {
		rw := lipgloss.Width(string(r))
		if n > 0 && w+rw > max {
			break
		}
		w += rw
		n++
		if w >= max {
			break
		}
	}
	if n == 0 && len(runes) > 0 {
		n = 1
	}
	return string(runes[:n]), string(runes[n:])
}

// chatLines renders the transcript without timestamps: those belong to a log
// view, not to the conversation or the prompt. The answer is plain text lined
// up with the prompt's caret; the route line above it is the only dim line,
// and diagnostic lines appear only in verbose mode.
func (m *Model) chatLines() []string {
	margin := screenMargin
	inner := m.width - margin
	if inner < 8 {
		inner = 8
	}
	var out []string
	for _, c := range m.conversation {
		switch c.Kind {
		case chatUser:
			for i, l := range wrapPlain(c.Text, inner-2) {
				if i == 0 {
					out = append(out, spaces(margin)+m.styles.accent.Render("> ")+l)
				} else {
					out = append(out, spaces(margin+2)+l)
				}
			}
		case chatRoute:
			for _, l := range wrapPlain(c.Text, inner) {
				out = append(out, spaces(margin)+m.styles.muted.Render(l))
			}
		case chatResult:
			// The answer is plain text, lined up with the prompt's caret.
			for _, l := range wrapPlain(c.Text, inner-2) {
				out = append(out, spaces(margin+2)+l)
			}
		case chatError:
			const label = "error"
			for i, l := range wrapPlain(c.Text, inner-len(label)-2) {
				if i == 0 {
					out = append(out, spaces(margin)+m.styles.err.Render(label+"  ")+l)
				} else {
					out = append(out, spaces(margin+len(label)+2)+l)
				}
			}
		default:
			for _, l := range wrapPlain(c.Text, inner) {
				out = append(out, spaces(margin)+m.styles.muted.Render(l))
			}
		}
	}

	// A reply being written. The text arrives plain and lined up with the
	// answer; the working marker above it names the model and provider.
	if m.previewText != "" {
		preview := []rune(m.previewText)
		if len(preview) > 300 {
			preview = preview[len(preview)-300:]
		}
		for _, l := range wrapPlain(string(preview)+"▌", inner-2) {
			out = append(out, spaces(margin+2)+l)
		}
	}
	return out
}

// inputBoxWidth is the prompt box's set width: up to 76 columns, always at
// least 4 columns narrower than the terminal so it can centre.
func (m *Model) inputBoxWidth() int {
	w := m.width - 4
	if w > inputBoxMax {
		w = inputBoxMax
	}
	if w < 8 {
		w = m.width
	}
	if w < 4 {
		w = 4
	}
	return w
}

// renderInputBox draws the prompt inside a rounded thin border, centred on
// the screen. The prompt line is the only focused thing, so its border and
// its prompt take the accent colour.
func (m *Model) renderInputBox() string {
	boxW := m.inputBoxWidth()
	innerW := boxW - 4
	if innerW < 1 {
		innerW = 1
	}
	borderStyle := m.styles.muted
	if m.inputFocused && m.approval == nil {
		borderStyle = m.styles.accent
	}
	if m.inputFocused {
		m.input.PromptStyle = m.styles.accent
	} else {
		m.input.PromptStyle = m.styles.muted
	}
	m.input.PlaceholderStyle = m.styles.muted
	m.input.Width = innerW - 2
	if m.input.Width < 1 {
		m.input.Width = 1
	}

	content := strings.ReplaceAll(m.input.View(), "\n", " ")
	content = lipgloss.NewStyle().MaxWidth(innerW).Render(content)
	content = padToWidth(content, innerW)

	left := ""
	if m.width > boxW {
		left = spaces((m.width - boxW) / 2)
	}
	edge := borderStyle.Render
	top := left + edge("╭"+strings.Repeat("─", boxW-2)+"╮")
	mid := left + edge("│") + " " + content + " " + edge("│")
	bottom := left + edge("╰"+strings.Repeat("─", boxW-2)+"╯")
	return strings.Join([]string{top, mid, bottom}, "\n")
}

// hintText is the one hint line under the prompt box.
func (m *Model) hintText() string {
	switch {
	case m.approval != nil:
		return "approval required  ·  y approve  ·  n deny"
	case m.keyInput, m.endpointInput:
		return "enter to save  ·  esc to cancel"
	default:
		return "? for shortcuts  ·  / commands"
	}
}

// renderHint centres the hint under the prompt box.
func (m *Model) renderHint() string {
	style := m.styles.muted
	if m.approval != nil {
		style = m.styles.warn
	}
	text := clipLine(m.hintText(), m.width)
	boxW := m.inputBoxWidth()
	inner := boxW - 4
	if inner < 1 {
		inner = 1
	}
	pad := 0
	if m.width > boxW {
		pad = (m.width - boxW) / 2
	}
	pad += 2
	if w := lipgloss.Width(text); w < inner {
		pad += (inner - w) / 2
	}
	if pad < 0 {
		pad = 0
	}
	return clipStyled(spaces(pad)+style.Render(text), m.width)
}

type statusItem struct {
	text string
	// priority decides what drops off first when the bar is too narrow:
	// lower values go first. The model and the key stay longest.
	priority int
}

// fitStatus joins the status items with a middle dot inside maxW columns. It
// never wraps: the widest item is shortened with an ellipsis until the line
// fits, and optional items drop off when even that is not enough.
func fitStatus(items []statusItem, maxW int) string {
	if maxW < 1 {
		return ""
	}
	for i := range items {
		items[i].text = strings.Join(strings.Fields(items[i].text), " ")
	}
	active := make([]bool, len(items))
	for i, it := range items {
		active[i] = it.text != ""
	}
	const minItem = 8
	const sep = " · "
	joined := func() (string, int) {
		parts := make([]string, 0, len(items))
		for i, it := range items {
			if active[i] {
				parts = append(parts, it.text)
			}
		}
		s := strings.Join(parts, sep)
		return s, lipgloss.Width(s)
	}
	for iter := 0; iter < 64; iter++ {
		s, w := joined()
		if w <= maxW {
			return s
		}
		idx := -1
		widest := minItem
		for i, it := range items {
			if !active[i] {
				continue
			}
			if iw := lipgloss.Width(it.text); iw > widest {
				widest = iw
				idx = i
			}
		}
		if idx >= 0 {
			overflow := w - maxW
			newW := lipgloss.Width(items[idx].text) - overflow
			if newW < minItem {
				newW = minItem
			}
			items[idx].text = clipLine(items[idx].text, newW)
			continue
		}
		dropIdx := -1
		best := 1 << 30
		for i, it := range items {
			if !active[i] || it.priority >= 100 {
				continue
			}
			if it.priority < best {
				best = it.priority
				dropIdx = i
			}
		}
		if dropIdx < 0 {
			return clipLine(s, maxW)
		}
		active[dropIdx] = false
	}
	s, _ := joined()
	return clipLine(s, maxW)
}

// renderStatusBar is the one status line on the bottom row: model, route,
// quota headroom and key, joined with a middle dot.
func (m *Model) renderStatusBar() string {
	items := make([]statusItem, 0, 5)
	model := m.cfg.Models.Default
	if model == "" {
		model = "no model"
	}
	items = append(items, statusItem{text: model, priority: 100})

	route := ""
	if m.lastProvider != "" {
		route = "via " + m.lastProvider
	} else if m.lastStrategy != "" {
		route = m.lastStrategy
	}
	if route != "" {
		items = append(items, statusItem{text: route, priority: 20})
	}
	if m.metrics.CostUSD > 0 {
		items = append(items, statusItem{text: fmt.Sprintf("$%.3f", m.metrics.CostUSD), priority: 10})
	}
	if q := statusQuota(m.quotaLine); q != "" {
		items = append(items, statusItem{text: q, priority: 30})
	}
	if m.cfg.OmniRoute.APIKey != "" {
		items = append(items, statusItem{text: "key_" + last4(m.cfg.OmniRoute.APIKey), priority: 90})
	} else {
		items = append(items, statusItem{text: "no key", priority: 90})
	}
	maxW := m.width - 2
	if maxW < 1 {
		maxW = 1
	}
	return " " + m.styles.muted.Render(fitStatus(items, maxW))
}

// statusQuota turns the gateway's headroom line into words the status bar can
// show: "quota chat 0/200 · ai_credits unlimited" becomes
// "chat 0/200 · credits unlimited". A quota with no real numbers ("0/0", or a
// value the gateway did not report) has no value and is left out.
func statusQuota(line string) string {
	if strings.TrimSpace(line) == "" {
		return ""
	}
	parts := make([]string, 0, 3)
	for _, raw := range strings.Split(line, " · ") {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "quota ") {
			fields := strings.Fields(p)
			if len(fields) < 3 {
				continue
			}
			ratio := fields[len(fields)-1]
			if quotaRatioHasNoValue(ratio) {
				continue
			}
			p = strings.Join(fields[1:len(fields)-1], " ") + " " + ratio
		} else if strings.HasPrefix(p, "ai_credits ") {
			p = "credits " + strings.TrimPrefix(p, "ai_credits ")
		} else if p == "ai_credits" {
			p = "credits"
		}
		fields := strings.Fields(p)
		if len(fields) >= 2 && quotaRatioHasNoValue(fields[len(fields)-1]) {
			continue
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " · ")
}

// quotaRatioHasNoValue reports a used/total pair that carries no information:
// zero over zero, or a value the gateway did not report ("?").
func quotaRatioHasNoValue(ratio string) bool {
	bits := strings.SplitN(ratio, "/", 2)
	if len(bits) != 2 {
		return false
	}
	a, b := strings.TrimSpace(bits[0]), strings.TrimSpace(bits[1])
	if a == "?" || b == "?" || a == "" || b == "" {
		return true
	}
	af, errA := strconv.ParseFloat(a, 64)
	bf, errB := strconv.ParseFloat(b, 64)
	if errA != nil || errB != nil {
		return false
	}
	return af == 0 && bf == 0
}

// renderFooter is the bottom chrome: the prompt box, its hint line and the
// status bar, one line each.
func (m *Model) renderFooter() string {
	return strings.Join([]string{m.renderInputBox(), m.renderHint(), m.renderStatusBar()}, "\n")
}

// overlayWidth is the panel width. The model picker gets more room than the
// other overlays: it lists three groups, and a provider/model id is long.
func (m *Model) overlayWidth() int {
	if m.overlay == OverlayModelPicker {
		w := m.width - 6
		if w > 100 {
			w = 100
		}
		if w < 24 {
			w = 24
		}
		return w
	}
	w := m.width * 3 / 4
	if w > 60 {
		w = 60
	}
	return w
}

// overlayHeight is the panel height, with the same extra room for the picker.
func (m *Model) overlayHeight() int {
	if m.overlay == OverlayModelPicker {
		h := m.height - 4
		if h > 40 {
			h = 40
		}
		if h < 8 {
			h = 8
		}
		return h
	}
	h := m.height * 2 / 3
	if h > 20 {
		h = 20
	}
	return h
}

// placeOverlay centres the overlay on the screen and keeps it inside the
// terminal: a panel wider than the terminal is clipped, never wrapped.
func (m *Model) placeOverlay(base, overlay string) string {
	wrapped := m.styles.border.Width(m.overlayWidth()).Render(overlay)

	lines := make([]string, 0, len(strings.Split(wrapped, "\n")))
	for _, l := range strings.Split(wrapped, "\n") {
		l = clipStyled(l, m.width)
		pad := (m.width - lipgloss.Width(l)) / 2
		if pad < 0 {
			pad = 0
		}
		lines = append(lines, spaces(pad)+l)
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	padTop := (m.height - len(lines)) / 2
	if padTop > 0 {
		top := make([]string, padTop)
		lines = append(top, lines...)
	}
	return fitFrame(lines, m.width, m.height)
}

// renderBoot shows the boot sequence: a plain wordmark and the checks as they
// resolve. No colour cycling, no fake progress bar.
func (m *Model) renderBoot() string {
	lines := []string{"", ""}
	lines = append(lines, spaces(2)+
		m.styles.accent.Render("omni")+
		lipgloss.NewStyle().Bold(true).Render("harness"))
	lines = append(lines, spaces(2)+m.styles.muted.Render("v"+version.Version), "")

	total := 4
	step := m.bootPhase + 1
	if step > total {
		step = total
	}
	lines = append(lines, spaces(2)+m.styles.muted.Render(fmt.Sprintf("step %d/%d", step, total)), "")

	for _, msg := range m.bootMsgs {
		if strings.HasPrefix(msg, "!") {
			lines = append(lines, spaces(2)+m.styles.warn.Render(msg))
		} else {
			lines = append(lines, spaces(2)+m.styles.ok.Render(msg))
		}
	}
	if !m.bootDone {
		lines = append(lines, "", spaces(2)+m.styles.muted.Render(m.spinner()+" booting"))
	}
	return fitFrame(lines, m.width, m.height)
}

// renderOverlay renders the active overlay dialog.
func (m *Model) renderOverlay() string {
	switch m.overlay {
	case OverlayModelPicker:
		return m.renderModelPicker()
	case OverlaySessions:
		return m.renderSessionsOverlay()
	case OverlayHelp:
		return m.renderHelpOverlay()
	case OverlayCapabilities:
		return m.renderCapabilitiesOverlay()
	}
	return ""
}

// renderSessionsOverlay shows the session list.
func (m *Model) renderSessionsOverlay() string {
	var b strings.Builder
	b.WriteString(m.styles.title.Render("sessions") + "\n")
	b.WriteString(m.styles.muted.Render("up/down navigate  enter resume  esc close") + "\n\n")

	if len(m.sessions) == 0 {
		b.WriteString(m.styles.muted.Render("no sessions yet"))
	} else {
		for i, ss := range m.sessions {
			marker := "  "
			if i == m.selected {
				marker = m.styles.accent.Render("> ")
			}
			fmt.Fprintf(&b, "%s%-9s %-40s %s\n", marker, ss.Status, truncate(ss.Title, 40),
				ss.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
	}
	return b.String()
}

// renderHelpOverlay shows keyboard shortcuts.
func (m *Model) renderHelpOverlay() string {
	rows := [][2]string{
		{"enter", "send message / focus input"},
		{"i", "focus input"},
		{"esc", "unfocus input / close overlay"},
		{"c", "cancel running task"},
		{"Ctrl+O", "pick a model (presets, combos, catalog)"},
		{"Ctrl+A", "switch session"},
		{"Ctrl+K", "set API key"},
		{"Ctrl+E", "change endpoint"},
		{"Ctrl+T", "what this run can do (capabilities)"},
		{"?", "toggle this help"},
		{"q / Ctrl+C", "quit"},
	}

	var b strings.Builder
	b.WriteString(m.styles.title.Render("keyboard shortcuts") + "\n\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-16s %s\n", r[0], r[1])
	}
	b.WriteString("\n" + m.styles.muted.Render("esc or ? to close"))
	return b.String()
}

func compactEvent(e event.Event) string {
	switch e.Type {
	case event.StrategySelected:
		var d event.StrategySelectedData
		decode(e, &d)
		return d.Strategy
	case event.AgentCreated:
		var d event.AgentCreatedData
		decode(e, &d)
		return fmt.Sprintf("agent %s (%s)", shortID(e.AgentID), d.Role)
	case event.AgentUpdated, event.AgentCompleted, event.AgentFailed, event.AgentPaused, event.AgentCancelled:
		var d event.AgentStateData
		decode(e, &d)
		s := string(d.Status)
		if d.Action != "" {
			s += " " + d.Action
		}
		return s
	case event.ModelRequested:
		var d event.ModelRequestedData
		decode(e, &d)
		return "-> " + d.Model
	case event.ModelResponded:
		var d event.ModelRespondedData
		decode(e, &d)
		return fmt.Sprintf("<- %s %d+%d tok $%.4f", d.Model, d.TokensIn, d.TokensOut, d.CostUSD)
	case event.ModelFailed:
		var d event.ModelFailedData
		decode(e, &d)
		return "failed " + d.Model + " " + truncate(d.Error, 80)
	case event.ToolRequested:
		var d event.ToolRequestedData
		decode(e, &d)
		return "tool " + d.Tool + " [" + d.Risk + "]"
	case event.ToolCompleted:
		var d event.ToolFinishedData
		decode(e, &d)
		return "ok " + d.Tool
	case event.ToolFailed:
		var d event.ToolFailedData
		decode(e, &d)
		return "failed tool " + d.Tool + ": " + truncate(d.Error, 80)
	case event.TaskCompleted:
		return "task completed"
	case event.TaskFailed:
		var d event.TaskFailedData
		decode(e, &d)
		return "task failed: " + truncate(d.Error, 80)
	case event.TaskCancelled:
		return "task cancelled"
	default:
		return ""
	}
}

// renderCapabilitiesOverlay answers "what can this run actually do?" by
// capability rather than by tool name. That is the question worth asking when
// an external provider is involved: the tools are named at runtime, so a list
// of names says nothing about what is possible.
func (m *Model) renderCapabilitiesOverlay() string {
	var b strings.Builder
	b.WriteString(m.styles.title.Render("what this run can do") + "\n\n")

	caps := m.rt.Tools.Capabilities()
	if len(caps) == 0 {
		b.WriteString(m.styles.muted.Render("  no tools are registered") + "\n")
	}
	for _, c := range caps {
		providers := m.rt.Tools.WithCapability(c)
		names := make([]string, 0, len(providers))
		for _, p := range providers {
			names = append(names, p.Name)
		}
		line := strings.Join(names, ", ")
		if len(names) > 4 {
			line = strings.Join(names[:4], ", ") + fmt.Sprintf(" (+%d)", len(names)-4)
		}
		fmt.Fprintf(&b, "  %-18s %s\n", string(c), line)
	}

	if len(m.rt.MCPClients) > 0 {
		b.WriteString("\n" + m.styles.title.Render("tool providers") + "\n\n")
		for _, c := range m.rt.MCPClients {
			provider := mcp.ProviderName(c.Name())
			state := "running"
			if !c.Alive() {
				state = "exited"
			}
			fmt.Fprintf(&b, "  %-18s %-8s %d tool(s)\n", c.Name(), state, len(m.rt.Tools.WithProvider(provider)))
		}
	}

	// A provider that died is not simply absent — say so, or the reader is
	// left wondering whether it was ever configured.
	if len(m.lostProviders) > 0 {
		b.WriteString("\n" + m.styles.title.Render("lost during this session") + "\n\n")
		for _, p := range m.lostProviders {
			fmt.Fprintf(&b, "  %s\n", p)
		}
	}

	// Tools that have earned a bad reputation here. Only tools with enough
	// attempts to have a record at all: one failure out of one call is noise,
	// not evidence, and reporting it would train the reader to ignore this.
	if stats, err := memory.ToolStats(m.rt.Store); err == nil {
		if bad := memory.Unreliable(stats, 3, 0.6); len(bad) > 0 {
			b.WriteString("\n" + m.styles.title.Render("unreliable here") + "\n\n")
			for _, st := range bad {
				fmt.Fprintf(&b, "  %-18s %s\n", st.Tool, st.Summary())
				if st.LastError != "" {
					fmt.Fprintf(&b, "  %-18s   last: %s\n", "", truncate(st.LastError, 60))
				}
			}
		}
	}

	b.WriteString("\n" + m.styles.muted.Render("esc to close"))
	return b.String()
}
