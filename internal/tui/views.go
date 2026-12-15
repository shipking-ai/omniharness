package tui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"

	"omniharness/internal/event"
	"omniharness/internal/mcp"
	"omniharness/internal/memory"
	"omniharness/internal/version"
)

// spinnerFrames uses only glyphs with no emoji presentation on Windows
// Terminal. U+2733 (✳) is deliberately absent: Windows draws it as a green
// emoji button, which made the spinner flash.
var spinnerFrames = []string{"✻", "✶", "✢", "·"}

// pingPong walks the spinner frames forward and back so the glyph pulses.
var pingPong = []int{0, 1, 2, 3, 2, 1}

func (m *Model) spinner() string {
	idx := pingPong[m.frame%len(pingPong)]
	return spinnerFrames[idx]
}

// assistantBullet is the transcript bullet. It is the plain ● everywhere:
// U+23FA (⏺) has an emoji presentation on some terminals, and the tool rows
// must not flash a colour emoji.
func assistantBullet() string { return "●" }

func last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (m *Model) frameWidth() int {
	if m.width > 0 {
		return m.width
	}
	return 100
}

func (m *Model) frameHeight() int {
	if m.height > 0 {
		return m.height
	}
	return 24
}

// View renders the full screen. Every line is exactly the terminal's width
// and the frame has exactly the terminal's height, so nothing wraps and the
// composer always sits on the last rows.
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
// in this view, so the welcome banner takes the place of the transcript.
func (m *Model) home() bool {
	return len(m.conversation) == 0 && m.previewText == "" && !m.running
}

// renderBase composes the body and the bottom chrome: slash menu, status row,
// the composer rules, the prompt row and the hint row.
func (m *Model) renderBase() string {
	w, h := m.frameWidth(), m.frameHeight()
	footer := m.footerLines()
	avail := h - len(footer)
	if avail < 0 {
		// A terminal shorter than the bottom chrome: keep the last lines.
		footer = footer[len(footer)+avail:]
		avail = 0
	}

	var body []string
	if avail > 0 {
		if m.home() {
			body = m.bannerLines()
			body = append(body, m.modeDialLines()...)
			if len(body)+1 <= avail {
				body = append([]string{""}, body...)
			}
		} else {
			body = m.chatLines()
		}
	}
	if len(body) > avail {
		body = body[len(body)-avail:]
	}

	lines := make([]string, 0, h)
	lines = append(lines, body...)
	for len(lines) < avail {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return fitFrame(lines, w, h)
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

// workspaceDir is the folder the welcome banner names: the configured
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

// billingPlan is the short billing/plan phrase the banner and status line
// show: the gateway's quota headroom in words, or which key is paying.
func (m *Model) billingPlan() string {
	if q := statusQuota(m.quotaLine); q != "" {
		parts := strings.Split(q, " · ")
		for i := len(parts) - 1; i >= 0; i-- {
			if !strings.Contains(parts[i], "/") {
				return parts[i]
			}
		}
		return q
	}
	if m.cfg.OmniRoute.APIKey != "" {
		return "API key billing"
	}
	return "no API key"
}

// bannerLines is the welcome banner: a full-width rounded box with the title
// embedded in the top border, split by a dim │ into an identity pane and a
// tips pane.
func (m *Model) bannerLines() []string {
	w := m.frameWidth()
	titleText := "omniharness " + version.Short()
	dashes := w - 7 - lipgloss.Width(titleText)
	if dashes < 1 {
		avail := w - 8
		if avail < 1 {
			avail = 1
		}
		titleText = clipLine(titleText, avail)
		dashes = w - 7 - lipgloss.Width(titleText)
		if dashes < 0 {
			dashes = 0
		}
	}
	border := func(s string) string { return m.styles.subtle.Render(s) }
	top := border("╭─── ") + m.styles.accent.Render(titleText) + border(" "+strings.Repeat("─", dashes)+"╮")
	bottomW := w - 2
	if bottomW < 1 {
		bottomW = 1
	}
	bottom := border("╰" + strings.Repeat("─", bottomW) + "╯")

	inner := w - 7
	if inner < 8 {
		inner = 8
	}
	leftW := inner * 2 / 5
	if leftW < 8 {
		leftW = 8
	}
	rightW := inner - leftW
	if rightW < 8 {
		rightW = 8
	}

	model := m.cfg.Models.Default
	if model == "" {
		model = "no model"
	}
	bold := lipgloss.NewStyle().Bold(true)
	left := []string{
		m.styles.accent.Render("█▀█ █ █") + " " + bold.Render(clipLine("omniharness", maxInt(1, leftW-8))),
		m.styles.accent.Render("█▄█ █▀█") + " " + m.styles.muted.Render(clipLine("agent harness", maxInt(1, leftW-8))),
		"",
		bold.Render(clipLine(model, leftW)),
		m.styles.muted.Render(clipLine(m.billingPlan(), leftW)),
	}
	if folder := m.workspaceDir(); folder != "" {
		left = append(left, m.styles.muted.Render(clipLine(folder, leftW)))
	}

	right := []string{
		bold.Render(clipLine("Tips for getting started", rightW)),
		m.styles.muted.Render(clipLine("  Ctrl+E cycles mode", rightW)),
		m.styles.muted.Render(clipLine("  Ctrl+O picks a model", rightW)),
		m.styles.muted.Render(clipLine("  / for commands", rightW)),
		m.styles.muted.Render(clipLine("  ? for keyboard shortcuts", rightW)),
		"",
		bold.Render(clipLine("What's new", rightW)),
		m.styles.muted.Render(clipLine("  · full-width banner and composer", rightW)),
		m.styles.muted.Render(clipLine("  · slash commands menu", rightW)),
		m.styles.muted.Render(clipLine("  · truecolor theme, 16-colour fallback", rightW)),
	}

	rows := len(left)
	if len(right) > rows {
		rows = len(right)
	}
	lines := make([]string, 0, rows+2)
	lines = append(lines, top)
	for i := 0; i < rows; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		l = padToWidth(clipStyled(l, leftW), leftW)
		r = padToWidth(clipStyled(r, rightW), rightW)
		lines = append(lines, border("│")+" "+l+" "+border("│")+" "+r+" "+border("│"))
	}
	lines = append(lines, bottom)
	return lines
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

// splitGlyph separates the leading spinner glyph from the rest of a route
// row.
func splitGlyph(s string) (string, string) {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return "", ""
	}
	runes := []rune(s)
	return string(runes[0]), strings.TrimLeft(string(runes[1:]), " ")
}

// chatLines renders the transcript as a chat: the user's messages are
// right-aligned rounded bubbles, the assistant's are left-aligned bubbles,
// tool calls keep their ● and ⎿ rows, and one working/summary row sits above
// the answer.
func (m *Model) chatLines() []string {
	width := m.frameWidth()
	if width < 4 {
		width = 4
	}
	var out []string
	// A finished route row is the turn footer: hold it until the answer has
	// been drawn, so it sits below the reply like Claude Code's turn line.
	var pendingFooter []string
	for _, c := range m.conversation {
		if c.Kind == chatRoute && !c.Working {
			pendingFooter = m.routeLines(c, width)
			continue
		}
		if c.Kind == chatUser && pendingFooter != nil {
			out = append(out, pendingFooter...)
			pendingFooter = nil
		}
		switch c.Kind {
		case chatUser:
			out = append(out, m.bubbleLines(c.Text, width, true)...)
		case chatRoute:
			out = append(out, m.routeLines(c, width)...)
		case chatResult:
			out = append(out, m.bubbleLines(c.Text, width, false)...)
			if pendingFooter != nil {
				out = append(out, pendingFooter...)
				pendingFooter = nil
			}
		case chatTool:
			if c.Tool != nil {
				out = append(out, m.toolLines(c.Tool, width)...)
			}
		case chatError:
			out = append(out, m.errorLines(c.Text, width)...)
		default:
			for _, l := range wrapPlain(c.Text, width) {
				out = append(out, m.styles.muted.Render(l))
			}
		}
	}
	if pendingFooter != nil {
		out = append(out, pendingFooter...)
	}

	// A reply being written: the streamed text grows inside the assistant
	// bubble, with a cursor at the end.
	if m.previewText != "" {
		preview := []rune(m.previewText)
		if len(preview) > 300 {
			preview = preview[len(preview)-300:]
		}
		out = append(out, m.bubbleLines(string(preview)+"▌", width, false)...)
	}
	return out
}

// bubbleMaxWidth caps a chat bubble on a very wide terminal. The cap is high
// enough that a 120-column terminal gets a wide reply, not a half-width one.
const bubbleMaxWidth = 120

// inlineStyle is one run of styled text inside a message.
type inlineStyle int

const (
	stylePlain inlineStyle = iota
	styleBold
	styleItalic
	styleCode
	styleHeading
	styleBullet
)

type inlineSpan struct {
	text  string
	style inlineStyle
}

// bubbleRow is one line inside a bubble. Code rows keep their indentation and
// get a thin code rail; prose rows carry styled spans.
type bubbleRow struct {
	spans []inlineSpan
	text  string
	code  bool
	blank bool
}

// spanWord is one word with the style of the span it came from.
type spanWord struct {
	text        string
	style       inlineStyle
	spaceBefore bool
}

func rowWidth(row bubbleRow) int {
	if row.code {
		return 2 + lipgloss.Width(row.text)
	}
	w := 0
	for _, span := range row.spans {
		w += lipgloss.Width(span.text)
	}
	return w
}

// parseInline turns **bold**, *italic*, __bold__, _italic_ and `code` into
// styled spans. Unmatched markers stay as plain text.
func parseInline(s string) []inlineSpan {
	var out []inlineSpan
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, inlineSpan{text: plain.String()})
			plain.Reset()
		}
	}
	for i := 0; i < len(s); {
		switch {
		case s[i] == '`':
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				flush()
				out = append(out, inlineSpan{text: s[i+1 : i+1+j], style: styleCode})
				i += j + 2
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if j := strings.Index(s[i+2:], "**"); j >= 0 {
				flush()
				out = append(out, inlineSpan{text: s[i+2 : i+2+j], style: styleBold})
				i += j + 4
				continue
			}
		case strings.HasPrefix(s[i:], "__"):
			if j := strings.Index(s[i+2:], "__"); j >= 0 {
				flush()
				out = append(out, inlineSpan{text: s[i+2 : i+2+j], style: styleBold})
				i += j + 4
				continue
			}
		case s[i] == '*':
			if j := strings.IndexByte(s[i+1:], '*'); j >= 0 {
				flush()
				out = append(out, inlineSpan{text: s[i+1 : i+1+j], style: styleItalic})
				i += j + 2
				continue
			}
		case s[i] == '_':
			if j := strings.IndexByte(s[i+1:], '_'); j >= 0 {
				flush()
				out = append(out, inlineSpan{text: s[i+1 : i+1+j], style: styleItalic})
				i += j + 2
				continue
			}
		}
		plain.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

// tokenizeSpans splits styled spans into words and remembers whether a space
// came before each word, so wrapping can keep word boundaries.
func tokenizeSpans(spans []inlineSpan) []spanWord {
	var out []spanWord
	pendingSpace := false
	for _, span := range spans {
		var word strings.Builder
		flush := func() {
			if word.Len() == 0 {
				return
			}
			out = append(out, spanWord{text: word.String(), style: span.style, spaceBefore: pendingSpace && len(out) > 0})
			word.Reset()
			pendingSpace = false
		}
		for _, r := range span.text {
			if unicode.IsSpace(r) {
				flush()
				if len(out) > 0 {
					pendingSpace = true
				}
				continue
			}
			word.WriteRune(r)
		}
		flush()
	}
	return out
}

// wrapSpans wraps styled words to inner columns. prefix is drawn on the first
// row and cont on later rows, so a bullet gets a hanging indent.
func wrapSpans(spans []inlineSpan, inner int, prefix, cont string) []bubbleRow {
	prefixW := lipgloss.Width(prefix)
	contW := lipgloss.Width(cont)
	max := inner - maxInt(prefixW, contW)
	if max < 1 {
		max = 1
	}
	words := tokenizeSpans(spans)
	var rows []bubbleRow
	var cur []inlineSpan
	curW := 0
	first := true
	flush := func() {
		p := prefix
		style := styleBullet
		if !first {
			p = cont
			style = stylePlain
		}
		rowSpans := make([]inlineSpan, 0, len(cur)+1)
		if p != "" {
			rowSpans = append(rowSpans, inlineSpan{text: p, style: style})
		}
		rowSpans = append(rowSpans, cur...)
		rows = append(rows, bubbleRow{spans: rowSpans})
		cur = nil
		curW = 0
		first = false
	}
	for _, word := range words {
		sep := 0
		if len(cur) > 0 && word.spaceBefore {
			sep = 1
		}
		w := lipgloss.Width(word.text)
		if len(cur) > 0 && curW+sep+w > max {
			flush()
			sep = 0
		}
		if w > max {
			rest := word.text
			for rest != "" {
				avail := max - curW
				if avail < 1 {
					flush()
					avail = max
				}
				head, tail := cutPlain(rest, avail)
				if head == "" {
					head, tail = cutPlain(rest, max)
				}
				if sep > 0 && len(cur) > 0 {
					cur = append(cur, inlineSpan{text: " "})
					curW++
				}
				sep = 0
				cur = append(cur, inlineSpan{text: head, style: word.style})
				curW += lipgloss.Width(head)
				rest = tail
				if rest != "" {
					flush()
				}
			}
			continue
		}
		if sep > 0 {
			cur = append(cur, inlineSpan{text: " "})
			curW++
		}
		cur = append(cur, inlineSpan{text: word.text, style: word.style})
		curW += w
	}
	if len(cur) > 0 || len(rows) == 0 {
		flush()
	}
	return rows
}

func headingText(s string) (int, string, bool) {
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(s) || s[n] != ' ' {
		return 0, "", false
	}
	return n, strings.TrimSpace(s[n:]), true
}

func bulletText(s string) (string, bool) {
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && s[1] == ' ' {
		return strings.TrimSpace(s[2:]), true
	}
	return "", false
}

func numberedText(s string) (string, string, bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(s) || s[i] != '.' || s[i+1] != ' ' {
		return "", "", false
	}
	prefix := s[:i+1] + " "
	return prefix, strings.TrimSpace(s[i+2:]), true
}

// wrapCodeLine keeps every character of a code line. A long line is split
// into chunks instead of being cut with an ellipsis.
func wrapCodeLine(s string, max int) []string {
	if max < 1 {
		max = 1
	}
	s = strings.ReplaceAll(s, "\t", "    ")
	if s == "" {
		return []string{""}
	}
	var out []string
	for lipgloss.Width(s) > max {
		head, rest := cutPlain(s, max)
		if head == "" {
			head, rest = cutPlain(s, max)
		}
		out = append(out, head)
		s = rest
	}
	out = append(out, s)
	return out
}

// messageRows turns message text into bubble rows. Assistant text is parsed as
// markdown: headings, bullets, inline styles and fenced code blocks. User text
// stays literal and only wraps.
func messageRows(text string, inner int, markdown bool) []bubbleRow {
	if inner < 1 {
		inner = 1
	}
	var rows []bubbleRow
	blank := func() {
		if len(rows) == 0 || rows[len(rows)-1].blank {
			return
		}
		rows = append(rows, bubbleRow{blank: true})
	}
	if !markdown {
		for _, raw := range strings.Split(text, "\n") {
			raw = strings.TrimRight(raw, " \t")
			if strings.TrimSpace(raw) == "" {
				blank()
				continue
			}
			for _, l := range wrapPlain(raw, inner) {
				rows = append(rows, bubbleRow{spans: []inlineSpan{{text: l}}})
			}
		}
		for len(rows) > 0 && rows[len(rows)-1].blank {
			rows = rows[:len(rows)-1]
		}
		return rows
	}

	inCode := false
	for _, raw := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			if !inCode {
				inCode = true
				blank()
			} else {
				inCode = false
				blank()
			}
			continue
		}
		if inCode {
			for _, cl := range wrapCodeLine(raw, maxInt(1, inner-2)) {
				rows = append(rows, bubbleRow{code: true, text: cl})
			}
			continue
		}
		if trimmed == "" {
			blank()
			continue
		}
		if _, heading, ok := headingText(trimmed); ok {
			spans := parseInline(heading)
			for i := range spans {
				spans[i].style = styleHeading
			}
			rows = append(rows, wrapSpans(spans, inner, "", "")...)
			continue
		}
		if rest, ok := bulletText(trimmed); ok {
			rows = append(rows, wrapSpans(parseInline(rest), inner, "• ", "  ")...)
			continue
		}
		if prefix, rest, ok := numberedText(trimmed); ok {
			rows = append(rows, wrapSpans(parseInline(rest), inner, prefix, spaces(lipgloss.Width(prefix)))...)
			continue
		}
		rows = append(rows, wrapSpans(parseInline(trimmed), inner, "", "")...)
	}
	for len(rows) > 0 && rows[len(rows)-1].blank {
		rows = rows[:len(rows)-1]
	}
	return rows
}

func (m *Model) renderSpans(spans []inlineSpan) string {
	var b strings.Builder
	for _, span := range spans {
		switch span.style {
		case styleBold:
			b.WriteString(m.styles.bold.Render(span.text))
		case styleItalic:
			b.WriteString(m.styles.italic.Render(span.text))
		case styleCode:
			b.WriteString(m.styles.inlineCode.Render(span.text))
		case styleHeading:
			b.WriteString(m.styles.heading.Render(span.text))
		case styleBullet:
			b.WriteString(m.styles.bullet.Render(span.text))
		default:
			b.WriteString(span.text)
		}
	}
	return b.String()
}

// bubbleLines renders one message as a single rounded bubble. The user's
// bubble is right-aligned and tinted; the assistant's is left-aligned and
// clean. There is no second rail outside the box. Text wraps on word
// boundaries, code blocks keep a code rail, and nothing is cut with an
// ellipsis.
func (m *Model) bubbleLines(text string, width int, user bool) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	margin := 1
	maxOuter := width - 2*margin
	if maxOuter > bubbleMaxWidth {
		maxOuter = bubbleMaxWidth
	}
	if maxOuter < 8 {
		margin = 0
		maxOuter = width
		if maxOuter < 4 {
			maxOuter = 4
		}
	}
	innerMax := maxOuter - 4
	if innerMax < 1 {
		innerMax = 1
	}
	rows := messageRows(text, innerMax, !user)
	natural := 0
	for _, row := range rows {
		if w := rowWidth(row); w > natural {
			natural = w
		}
	}
	outer := natural + 4
	if outer > maxOuter {
		outer = maxOuter
	}
	if outer < 6 {
		outer = 6
	}
	if outer > width {
		outer = width
	}
	inner := outer - 4
	if inner < 1 {
		inner = 1
	}
	if inner != innerMax {
		rows = messageRows(text, inner, !user)
	}

	border := m.styles.assistantBorder
	contentStyle := m.styles.assistantBubble
	if user {
		border = m.styles.userBorder
		contentStyle = m.styles.userBubble
	}
	top := border.Render("╭" + strings.Repeat("─", outer-2) + "╮")
	bottom := border.Render("╰" + strings.Repeat("─", outer-2) + "╯")
	lines := make([]string, 0, len(rows)+3)
	if width >= 24 {
		if user {
			lines = append(lines, spaces(maxInt(0, width-len("you")-margin))+m.styles.muted.Render("you"))
		} else {
			lines = append(lines, spaces(margin)+m.styles.muted.Render("omniharness"))
		}
	}
	bubble := make([]string, 0, len(rows)+2)
	bubble = append(bubble, top)
	for _, row := range rows {
		var content string
		if row.code {
			content = m.styles.subtle.Render("│ ") + contentStyle.Render(row.text)
		} else {
			content = m.renderSpans(row.spans)
		}
		content = padToWidth(content, inner)
		if user {
			bubble = append(bubble, border.Render("│ ")+contentStyle.Render(content)+border.Render(" │"))
		} else {
			bubble = append(bubble, m.styles.assistantBorder.Render("│ ")+content+m.styles.assistantBorder.Render(" │"))
		}
	}
	bubble = append(bubble, bottom)
	for _, line := range bubble {
		pad := margin
		if user {
			pad = width - lipgloss.Width(line) - margin
		}
		if pad < 0 {
			pad = 0
		}
		lines = append(lines, spaces(pad)+line)
	}
	return lines
}

// routeLines draws the turn's single route row: the accent spinner and gerund
// with a dim detail while working, or the past-tense summary once finished.
func (m *Model) routeLines(c chatLine, width int) []string {
	glyph, rest := splitGlyph(c.Text)
	if glyph == "" {
		glyph = "✻"
	}
	if c.Working {
		head, detail := rest, ""
		if i := strings.Index(rest, " ("); i >= 0 {
			head, detail = rest[:i], rest[i+1:]
		}
		line := m.styles.accent.Render(glyph + " " + head)
		if detail != "" {
			line += " " + m.styles.muted.Render(detail)
		}
		return []string{clipStyled(line, width)}
	}
	line := m.styles.accent.Render(glyph+" ") + m.styles.muted.Render(rest)
	return []string{clipStyled(line, width)}
}

// toolLines renders a tool call as ⏺ Bash(cmd) and its result below as
//
//	⎿  first line, with extra lines collapsed behind ctrl+o to expand.
func (m *Model) toolLines(t *toolRow, width int) []string {
	b := assistantBullet()
	label := t.Label
	if label == "" {
		label = t.Tool
	}
	label = clipLine(label, maxInt(1, width-2))
	out := []string{m.styles.accent.Render(b) + " " + label}

	res := t.Output
	if t.Status == "failed" && t.Err != "" {
		res = t.Err
	}
	res = strings.ReplaceAll(res, "\r\n", "\n")
	res = strings.ReplaceAll(res, "\r", "")
	res = strings.TrimRight(res, "\n")
	if res == "" {
		return out
	}
	raw := strings.Split(res, "\n")
	const prefixW = 5 // "  ⎿  "
	first := raw[0]
	if len(raw) > 1 && !m.toolsExpanded {
		first += " (ctrl+o to expand)"
	}
	first = clipLine(first, maxInt(1, width-prefixW))
	connector := m.styles.subtle.Render("  ⎿  ")
	style := m.styles.base
	if t.Status == "failed" {
		style = m.styles.err
	}
	out = append(out, connector+style.Render(first))
	if m.toolsExpanded && len(raw) > 1 {
		for _, l := range raw[1:] {
			if l == "" {
				out = append(out, "")
				continue
			}
			for _, wl := range wrapPlain(l, maxInt(1, width-prefixW)) {
				out = append(out, spaces(prefixW)+wl)
			}
		}
	}
	return out
}

func (m *Model) errorLines(text string, width int) []string {
	const label = "error"
	wrapped := wrapPlain(text, maxInt(1, width-len(label)-2))
	out := make([]string, 0, len(wrapped))
	for i, l := range wrapped {
		if i == 0 {
			out = append(out, m.styles.err.Render(label+"  ")+l)
		} else {
			out = append(out, spaces(len(label)+2)+l)
		}
	}
	return out
}

// slashMenuLines draws the filtered command menu above the composer.
func (m *Model) slashMenuLines() []string {
	w := m.frameWidth()
	entries := m.slashEntries()
	if len(entries) == 0 {
		return []string{clipStyled("  "+m.styles.muted.Render("no matching command"), w)}
	}
	sel := m.slashSel
	if sel < 0 {
		sel = 0
	}
	if sel >= len(entries) {
		sel = len(entries) - 1
	}
	const maxShow = 8
	start := 0
	if sel >= maxShow {
		start = sel - maxShow + 1
	}
	end := start + maxShow
	if end > len(entries) {
		end = len(entries)
	}
	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		e := entries[i]
		var line string
		if i == sel {
			line = "  " + m.styles.accent.Render("❯ ") + m.styles.accent.Render(e.Name) + "  " + m.styles.muted.Render(e.Desc)
		} else {
			line = "    " + e.Name + "  " + m.styles.muted.Render(e.Desc)
		}
		out = append(out, clipStyled(line, w))
	}
	return out
}

type statusItem struct {
	text string
	// priority decides what drops off first when the row is too narrow:
	// lower values go first. The model and the quota headroom stay longest.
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
		widestIdx, widestW := -1, 0
		for i, it := range items {
			if !active[i] {
				continue
			}
			if iw := lipgloss.Width(it.text); iw > widestW {
				widestIdx, widestW = i, iw
			}
		}
		// Drop a less important item before shortening the widest one, so
		// a long quota stays whole while a route or key drops off first.
		dropIdx := -1
		best := 1 << 30
		if widestIdx >= 0 {
			widestPrio := items[widestIdx].priority
			for i, it := range items {
				if !active[i] || it.priority >= 100 || it.priority >= widestPrio {
					continue
				}
				if it.priority < best {
					best = it.priority
					dropIdx = i
				}
			}
		}
		if dropIdx >= 0 {
			active[dropIdx] = false
			continue
		}
		if widestIdx >= 0 && widestW > minItem {
			overflow := w - maxW
			newW := widestW - overflow
			if newW < minItem {
				newW = minItem
			}
			items[widestIdx].text = clipLine(items[widestIdx].text, newW)
			continue
		}
		// Shortening the widest item alone cannot fit: drop the least
		// important optional item left.
		best = 1 << 30
		dropIdx = -1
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

// renderStatusRow is the right-aligned line above the composer: the ● badge
// with the model, then route, spend, quota headroom and key.
func (m *Model) renderStatusRow() string {
	w := m.frameWidth()
	items := make([]statusItem, 0, 5)
	model := m.cfg.Models.Default
	if model == "" {
		model = "no model"
	}
	items = append(items, statusItem{text: "● " + model, priority: 100})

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
		items = append(items, statusItem{text: q, priority: 40})
	}
	if m.cfg.OmniRoute.APIKey != "" {
		items = append(items, statusItem{text: "key_" + last4(m.cfg.OmniRoute.APIKey), priority: 30})
	} else {
		items = append(items, statusItem{text: "no key", priority: 30})
	}
	maxW := w - 1
	if maxW < 1 {
		maxW = 1
	}
	fitted := fitStatus(items, maxW)
	var styled string
	if strings.HasPrefix(fitted, "● ") {
		styled = m.styles.accent.Render("●") + m.styles.muted.Render(fitted[len("●"):])
	} else {
		styled = m.styles.muted.Render(fitted)
	}
	pad := w - lipgloss.Width(styled)
	if pad < 0 {
		pad = 0
	}
	return clipStyled(spaces(pad)+styled, w)
}

// renderRule is one full-width composer rule.
func (m *Model) renderRule() string {
	w := m.frameWidth()
	if w < 1 {
		w = 1
	}
	return m.styles.rule.Render(strings.Repeat("─", w))
}

// renderComposerRow is the prompt between the two rules: ❯ and the input or
// its dim placeholder.
func (m *Model) renderComposerRow() string {
	w := m.frameWidth()
	m.input.Prompt = "❯ "
	if m.inputFocused && m.approval == nil {
		m.input.PromptStyle = m.modeStyle(m.currentMode())
	} else {
		m.input.PromptStyle = m.styles.muted
	}
	m.input.PlaceholderStyle = m.styles.muted
	m.input.Width = w - 2
	if m.input.Width < 1 {
		m.input.Width = 1
	}
	content := strings.ReplaceAll(m.input.View(), "\n", " ")
	return clipStyled(content, w)
}

// hintText is the dim key hint row under the composer.
func (m *Model) hintText() string {
	switch {
	case m.approval != nil:
		return "approval required  ·  y approve  ·  n deny"
	case m.keyInput, m.endpointInput:
		return "enter to save  ·  esc to cancel"
	case m.hasCollapsibleTools():
		return "? for shortcuts  ·  / commands  ·  " + m.modeHint() + "  ·  ctrl+o expand"
	default:
		return "? for shortcuts  ·  / commands  ·  " + m.modeHint()
	}
}

// renderHint draws the bottom row: key hints only, no status items.
func (m *Model) renderHint() string {
	w := m.frameWidth()
	style := m.styles.muted
	if m.approval != nil {
		style = m.styles.warn
	}
	text := clipLine(m.hintText(), maxInt(1, w-1))
	return " " + style.Render(text)
}

// statusQuota turns the gateway's headroom line into words the status row can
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

// footerLines is the bottom chrome: the slash menu when open, then the
// status row, the top rule, the prompt row, the bottom rule and the hint row.
func (m *Model) footerLines() []string {
	var lines []string
	if m.slashOpen && m.inputFocused && !m.keyInput && !m.endpointInput {
		lines = append(lines, m.slashMenuLines()...)
	}
	lines = append(lines, m.renderStatusRow(), m.renderRule(), m.renderComposerRow(), m.renderRule(), m.renderHint())
	return lines
}

// renderFooter is the bottom chrome as text, one row per line.
func (m *Model) renderFooter() string {
	return strings.Join(m.footerLines(), "\n")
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

// placeOverlay centres the rounded panel on the screen and keeps it inside
// the terminal: a panel wider than the terminal is clipped, never wrapped.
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
	return fitFrame(lines, m.frameWidth(), m.frameHeight())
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

// renderSessionsOverlay shows the session list with its hint row at the
// bottom of the dialog.
func (m *Model) renderSessionsOverlay() string {
	var b strings.Builder
	b.WriteString(m.styles.title.Render("sessions") + "\n\n")

	if len(m.sessions) == 0 {
		b.WriteString(m.styles.muted.Render("no sessions yet"))
	} else {
		for i, ss := range m.sessions {
			marker := "  "
			if i == m.selected {
				marker = m.styles.accent.Render("❯ ")
			}
			fmt.Fprintf(&b, "%s%-9s %-40s %s\n", marker, ss.Status, truncate(ss.Title, 40),
				ss.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
	}
	b.WriteString("\n" + m.styles.muted.Render("up/down navigate  enter resume  esc close"))
	return b.String()
}

// renderHelpOverlay shows keyboard shortcuts with its hint row at the bottom.
func (m *Model) renderHelpOverlay() string {
	rows := [][2]string{
		{"enter", "send message / focus input"},
		{"i", "focus input"},
		{"esc", "unfocus input / close overlay"},
		{"/", "command menu (/help, /model, /mode, /sessions, /usage, /clear, /quit)"},
		{"c", "cancel running task"},
		{"Ctrl+O", "expand tool output, or pick a model"},
		{"Ctrl+E", "cycle working mode (plan · build · research · crazy)"},
		{"Ctrl+A", "switch session"},
		{"Ctrl+K", "set API key"},
		{"Ctrl+T", "what this run can do (capabilities)"},
		{"/endpoint", "change the gateway URL"},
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
