package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	ansi "github.com/charmbracelet/x/ansi"
	"github.com/felixls/fm/internal/ops"
)

// --- Help overlay ---

const (
	// helpMaxBody is the maximum number of body rows shown before scrolling.
	helpMaxBody = 20
	// helpMaxInnerW caps the help popup content width.
	helpMaxInnerW = 60
	// helpChromeRows is title + search line + separator + hint (plus 2 border).
	helpChromeRows = 6
)

// helpBinding is a single keybinding row in the help popup.
type helpBinding struct{ key, desc string }

// helpSection groups bindings under a titled header.
type helpSection struct {
	title string
	binds []helpBinding
}

// helpLine is one rendered row of the help popup: a blank spacer row,
// a section header (key holds the title), or a binding.
type helpLine struct {
	blank   bool
	section bool
	key     string
	desc    string
}

func helpSections() []helpSection {
	return []helpSection{
		{"Navigation", []helpBinding{
			{"↑ / k", "Move cursor up"},
			{"↓ / j", "Move cursor down"},
			{"PgUp / Ctrl+U", "Page up"},
			{"PgDn / Ctrl+D", "Page down"},
			{"Tab / ← →", "Switch pane"},
			{"Enter", "Open dir / edit file"},
			{"⌫", "Parent directory"},
			{"f", "Fzf recursive search"},
			{"/", "Search files"},
			{"n / N", "Next / prev match"},
		}},
		{"File Operations", []helpBinding{
			{"y", "Yank (copy)"},
			{"c", "Cut (move)"},
			{"p", "Paste"},
			{"d", "Delete"},
			{"r", "Rename"},
			{"a", "New directory"},
			{"t", "Tar (archive)"},
			{"i", "File info & permissions"},
			{"P", "Preview file"},
			{"v", "Visual selection"},
		}},
		{"Preview", []helpBinding{
			{"P", "Preview (raw text or bat)"},
			{"j/k", "Scroll preview"},
			{"h/l", "Scroll horizontally"},
			{"ctrl+d/u", "Half-page scroll"},
			{"g/G", "Top/bottom of preview"},
		}},
		{"Git", []helpBinding{
			{"g p", "git pull origin --recurse-submodules"},
			{"g g", "Open lazygit"},
		}},
		{"AI", []helpBinding{
			{"A", "Toggle AI explanation panel"},
			{":", "Ask about the explained file"},
			{"Ctrl+D / Ctrl+U", "Scroll the AI answer"},
			{"A / Esc / Q", "Exit AI mode"},
		}},
		{"View & Other", []helpBinding{
			{".", "Toggle hidden files"},
			{"D", "Toggle disk usage sizes"},
			{"s", "Open shell at current dir"},
			{"?", "This help"},
			{"w", "Show operations"},
			{"q / Alt+Q", "Quit + cd to active dir"},
			{"Ctrl+C", "Quit (no cd)"},
		}},
	}
}

// helpFilteredLines returns the help rows matching the current search query.
// A section header matches its whole section; otherwise a section is shown
// only when at least one of its bindings matches.
func (a *App) helpFilteredLines() []helpLine {
	q := strings.ToLower(strings.TrimSpace(a.helpInput.string()))
	var out []helpLine
	for _, sec := range helpSections() {
		titleHit := q != "" && strings.Contains(strings.ToLower(sec.title), q)
		var matched []helpLine
		for _, b := range sec.binds {
			if q == "" || titleHit ||
				strings.Contains(strings.ToLower(b.key), q) ||
				strings.Contains(strings.ToLower(b.desc), q) {
				matched = append(matched, helpLine{key: b.key, desc: b.desc})
			}
		}
		if len(matched) > 0 {
			out = append(out, helpLine{blank: true})
			out = append(out, helpLine{section: true, key: sec.title})
			out = append(out, matched...)
		}
	}
	return out
}

// helpContentSize returns the popup content width and the number of visible
// body rows. It is shared by the renderer and the click hit-test.
func (a *App) helpContentSize() (contentW, bodyRows int) {
	contentW = min(helpMaxInnerW, max(a.width-8, 24))
	// Never grow taller than the terminal: box = body + chrome (+ border).
	bodyRows = min(len(a.helpFilteredLines()), helpMaxBody, max(a.height-helpChromeRows, 1))
	if bodyRows < 1 {
		bodyRows = 1
	}
	return contentW, bodyRows
}

// renderHelpOverlay renders a compact, searchable keybinding popup centered
// on top of the base view (herdr-style): `/` starts a filter, the body
// scrolls with a scrollbar when it overflows.
func (a *App) renderHelpOverlay(base string) string {
	content := a.buildHelpContent()

	box := a.styles.OverlayBorder.
		Padding(0, 2).
		Render(content)

	return a.applyOverlay(base, box)
}

func (a *App) buildHelpContent() string {
	contentW, bodyRows := a.helpContentSize()
	lines := a.helpFilteredLines()
	q := strings.TrimSpace(a.helpInput.string())

	// Clamp scroll after a resize or query change.
	maxScroll := max(len(lines)-bodyRows, 0)
	if a.helpScroll > maxScroll {
		a.helpScroll = maxScroll
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#00D4AA"))
	keyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5"))
	hlStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#F0C419"))
	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#444444"))

	var sb strings.Builder

	title := a.styles.OverlayTitle.Render("Keybindings")
	if q != "" {
		title += a.styles.OverlayHint.Render(fmt.Sprintf("  (%d matches)", countHelpMatches(lines)))
	}
	sb.WriteString(title)
	sb.WriteString("\n")

	// Search line.
	sb.WriteString(a.styles.OverlayHint.Render("Search: "))
	switch {
	case a.helpSearching:
		sb.WriteString(a.helpInput.Render(a.styles.Cursor))
	case q != "":
		sb.WriteString(q)
	default:
		sb.WriteString(a.styles.OverlayHint.Render("/ to filter"))
	}
	sb.WriteString("\n")

	sb.WriteString(sepStyle.Render(strings.Repeat("─", contentW)))
	sb.WriteString("\n")

	// Body viewport.
	bar := helpScrollbar(a.helpScroll, len(lines), bodyRows)
	maxKey := helpKeyWidth()
	descW := contentW - 2 - maxKey - 2
	if descW < 10 {
		descW = 10
	}

	for i := a.helpScroll; i < min(a.helpScroll+bodyRows, len(lines)); i++ {
		l := lines[i]
		var row string
		switch {
		case l.blank:
			row = ""
		case l.section:
			row = "  " + highlightSub(titleStyle.Render(l.key), q, hlStyle)
		default:
			desc := l.desc
			if lipgloss.Width(desc) > descW {
				desc = ansi.Truncate(desc, descW, "…")
			}
			if q != "" {
				row = "  " + padToWidth(highlightSub(keyStyle.Render(l.key), q, hlStyle), maxKey) +
					"  " + highlightSub(desc, q, hlStyle)
			} else {
				row = "  " + padToWidth(keyStyle.Render(l.key), maxKey) + "  " + desc
			}
		}
		// Pad every row to a fixed width so the scrollbar column aligns.
		sb.WriteString(padToWidth(row, contentW-1))
		sb.WriteString(" ")
		if j := i - a.helpScroll; j >= 0 && j < len(bar) {
			sb.WriteString(bar[j])
		}
		sb.WriteString("\n")
	}
	// Pad short viewports so the box keeps a stable height.
	for i := max(len(lines)-a.helpScroll, 0); i < bodyRows; i++ {
		sb.WriteString(strings.Repeat(" ", contentW-1))
		sb.WriteString(" ")
		if j := i - a.helpScroll; j >= 0 && j < len(bar) {
			sb.WriteString(bar[j])
		}
		sb.WriteString("\n")
	}
	if len(lines) == 0 {
		sb.WriteString(a.styles.OverlayHint.Render("  No matches"))
		sb.WriteString(strings.Repeat(" ", max(contentW-10, 1)))
		sb.WriteString(" \n")
	}

	sb.WriteString(sepStyle.Render(strings.Repeat("─", contentW)))
	sb.WriteString("\n")
	sb.WriteString(a.styles.OverlayHint.Render("/ search  j/k scroll  Esc close"))

	return sb.String()
}

// padToWidth pads s with spaces up to w display width (ANSI-aware).
func padToWidth(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

// helpKeyWidth returns the display width of the widest binding key.
func helpKeyWidth() int {
	maxKey := 0
	for _, sec := range helpSections() {
		for _, b := range sec.binds {
			if w := lipgloss.Width(b.key); w > maxKey {
				maxKey = w
			}
		}
	}
	return maxKey
}

// countHelpMatches counts binding rows in the filtered help lines.
func countHelpMatches(lines []helpLine) int {
	n := 0
	for _, l := range lines {
		if !l.section && !l.blank {
			n++
		}
	}
	return n
}

// helpScrollbar returns one char per visible body row: a filled block for the
// thumb, a dim track elsewhere. Returns a blank column when everything fits.
func helpScrollbar(scroll, total, visible int) []string {
	if total <= visible {
		return make([]string, visible)
	}
	thumb := max(visible*visible/total, 1)
	if thumb > visible {
		thumb = visible
	}
	start := scroll * (visible - thumb) / (total - visible)

	thumbStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA"))
	trackStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#333333"))

	out := make([]string, visible)
	for i := range out {
		if i >= start && i < start+thumb {
			out[i] = thumbStyle.Render("█")
		} else {
			out[i] = trackStyle.Render("│")
		}
	}
	return out
}

// highlightSub wraps every case-insensitive occurrence of sub in s with the
// given style.
func highlightSub(s, sub string, style lipgloss.Style) string {
	if sub == "" {
		return s
	}
	low, lsub := strings.ToLower(s), strings.ToLower(sub)
	var out strings.Builder
	i := 0
	for {
		j := strings.Index(low[i:], lsub)
		if j < 0 {
			out.WriteString(s[i:])
			return out.String()
		}
		j += i
		out.WriteString(s[i:j])
		out.WriteString(style.Render(s[j : j+len(lsub)]))
		i = j + len(lsub)
	}
}

// renderJobsOverlay renders the operations list centered on top of the base view.
func (a *App) renderJobsOverlay(base string) string {
	content := a.buildJobsContent()

	box := a.styles.OverlayBorder.
		Padding(1, 3).
		Render(content)

	return a.applyOverlay(base, box)
}

func (a *App) buildJobsContent() string {
	var sb strings.Builder

	sb.WriteString(a.styles.OverlayTitle.Render("Operations"))
	sb.WriteString("\n\n")

	allOps := a.opMgr.Operations()
	if len(allOps) == 0 {
		sb.WriteString(a.styles.OverlayHint.Render("No operations yet."))
		sb.WriteString("\n\n")
		sb.WriteString(a.styles.OverlayHint.Render("Press Esc to close"))
		return sb.String()
	}

	// Column layout: # | type | source | progress | status
	typeCol := 4
	srcCol := "Source"
	statusCol := "Status"

	maxSrc := len(srcCol)
	for _, op := range allOps {
		if len(op.SrcName) > maxSrc {
			maxSrc = len(op.SrcName)
		}
	}
	if maxSrc > 40 {
		maxSrc = 40
	}

	hdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7FB3D5"))
	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#444444"))

	totalW := 2 + 3 + 2 + typeCol + 2 + maxSrc + 2 + 8 + 2 + len(statusCol)

	sb.WriteString(hdrStyle.Render(fmt.Sprintf("    %-3s  %-*s  %-*s  %-8s  %s",
		"#", typeCol, "Type", maxSrc, srcCol, "Progress", statusCol)))
	sb.WriteString("\n")
	sb.WriteString(sepStyle.Render(strings.Repeat("─", totalW)))
	sb.WriteString("\n")

	for i, op := range allOps {
		sb.WriteString(renderOpRow(op, typeCol, maxSrc, i == a.jobsCursor))
		sb.WriteString("\n")
	}

	sb.WriteString("\n")
	sb.WriteString(a.styles.OverlayHint.Render("j/k select  x cancel  Esc to close"))

	return sb.String()
}

func renderOpRow(op *ops.Operation, typeCol, srcCol int, selected bool) string {
	idStr := fmt.Sprintf("%d", op.ID)
	typeStr := op.Type.String()

	srcName := op.SrcName
	if len(srcName) > srcCol {
		srcName = srcName[:srcCol-3] + "..."
	}

	var progressStr string
	switch op.Status {
	case ops.StatusRunning:
		pct := int(op.Ratio() * 100)
		progressStr = fmt.Sprintf("%3d%%", pct)
	case ops.StatusDone:
		progressStr = "  100%"
	case ops.StatusError:
		progressStr = "  ---"
	case ops.StatusCancelled:
		progressStr = "  ---"
	}

	var statusStr, statusColor string
	switch op.Status {
	case ops.StatusRunning:
		statusStr = "⏳ running"
		statusColor = "#F0AD4E"
	case ops.StatusDone:
		statusStr = "✓ done"
		statusColor = "#00D4AA"
	case ops.StatusError:
		errMsg := op.Err
		if len(errMsg) > 20 {
			errMsg = errMsg[:17] + "..."
		}
		statusStr = "✗ " + errMsg
		statusColor = "#E74C3C"
	case ops.StatusCancelled:
		statusStr = "⊘ cancelled"
		statusColor = "#888888"
	}

	statusStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(statusColor))
	idStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
	typeStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5"))
	srcStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))
	progressStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#AAAAAA"))

	cursor := " "
	rowStyle := lipgloss.NewStyle()
	if selected {
		cursor = ">"
	}

	return fmt.Sprintf("%s %s  %s  %s  %s  %s",
		rowStyle.Render(cursor),
		idStyle.Render(fmt.Sprintf("%-3s", idStr)),
		typeStyle.Render(fmt.Sprintf("%-*s", typeCol, typeStr)),
		srcStyle.Render(fmt.Sprintf("%-*s", srcCol, srcName)),
		progressStyle.Render(progressStr),
		statusStyle.Render(statusStr))
}

// applyOverlay centers the box on top of the base view, preserving the
// underlying content using ANSI-aware truncation (same technique as dfree).
func (a *App) applyOverlay(base, box string) string {
	baseLines := strings.Split(base, "\n")
	boxLines := strings.Split(box, "\n")

	boxW := 0
	for _, l := range boxLines {
		if w := lipgloss.Width(l); w > boxW {
			boxW = w
		}
	}

	startRow := max((a.height-len(boxLines))/2, 0)
	startCol := max((a.width-boxW)/2, 0)

	for i, boxLine := range boxLines {
		row := startRow + i
		if row < 0 || row >= len(baseLines) {
			continue
		}
		baseLine := baseLines[row]
		leftPart := ansi.Truncate(baseLine, startCol, "")
		rightPart := ansi.TruncateLeft(baseLine, startCol+boxW, "")
		baseLines[row] = leftPart + boxLine + rightPart
	}

	return strings.Join(baseLines, "\n")
}
