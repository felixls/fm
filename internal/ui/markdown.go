package ui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	ansi "github.com/charmbracelet/x/ansi"
)

// Minimal markdown renderer for the AI panel: enough GFM to present LLM
// output (headings, fenced code, bullet lists, inline code/bold) without
// pulling in a heavyweight dependency.

var (
	reMarkdownHeading = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	reMarkdownUL      = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	reMarkdownCode    = regexp.MustCompile("`([^`]+)`")
	reMarkdownBold    = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reTableSepCell    = regexp.MustCompile(`^:?-+:?$`)
)

// renderMarkdownLines converts markdown text into styled terminal lines,
// each wrapped to width display columns.
func renderMarkdownLines(md string, width int) []string {
	width = max(width, 1)

	headingStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#00D4AA"))
	subHeadingStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7FB3D5"))
	codeBlockStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
	inlineCodeStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#C39BD3"))
	boldStyle := lipgloss.NewStyle().Bold(true)
	listStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA"))
	textStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))

	wrap := func(s string) []string {
		split := strings.Split(ansi.Wordwrap(s, width, ""), "\n")
		out := make([]string, 0, len(split))
		for _, l := range split {
			out = append(out, hardBreak(l, width)...)
		}
		return out
	}

	var lines []string
	var tableBuf []string
	inCode := false

	// flushTable renders buffered pipe-table rows as aligned columns.
	flushTable := func() {
		if len(tableBuf) == 0 {
			return
		}
		lines = append(lines, renderTableLines(tableBuf, width,
			boldStyle, inlineCodeStyle)...,
		)
		tableBuf = nil
	}

	for _, raw := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(raw)

		// Fenced code block boundaries toggle the code state.
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}

		if inCode {
			lines = append(lines, wrap(codeBlockStyle.Render("  "+raw))...)
			continue
		}

		// Pipe tables are buffered until the next non-table line.
		if isTableRow(trimmed) {
			tableBuf = append(tableBuf, trimmed)
			continue
		}
		flushTable()

		switch {
		case trimmed == "":
			lines = append(lines, "")

		case reMarkdownHeading.MatchString(trimmed):
			m := reMarkdownHeading.FindStringSubmatch(trimmed)
			style := subHeadingStyle
			if len(m[1]) <= 2 {
				style = headingStyle
			}
			lines = append(lines, wrap(style.Render(styleInline(m[2], inlineCodeStyle, boldStyle)))...)

		case reMarkdownUL.MatchString(trimmed):
			m := reMarkdownUL.FindStringSubmatch(trimmed)
			indent := strings.Repeat("  ", len(m[1])/2) //nolint:mnd // list nesting
			bullet := listStyle.Render(indent + "•")
			lines = append(lines, wrap(bullet+" "+styleInline(m[2], inlineCodeStyle, boldStyle))...)

		default:
			lines = append(lines, wrap(textStyle.Render(styleInline(trimmed, inlineCodeStyle, boldStyle)))...)
		}
	}
	flushTable()
	return lines
}

// isTableRow reports whether a trimmed line looks like a pipe-table row.
func isTableRow(trimmed string) bool {
	return len(trimmed) > 1 &&
		strings.HasPrefix(trimmed, "|") &&
		strings.HasSuffix(trimmed, "|") &&
		strings.Count(trimmed, "|") >= 2
}

// renderTableLines renders pipe-table rows as space-aligned columns. The
// first row is treated as a header (bold); `---` separator rows are dropped.
// Cell text wraps within its column, and columns shrink (widest first) when
// the table is wider than width.
func renderTableLines(rows []string, width int,
	boldStyle, codeStyle lipgloss.Style,
) []string {
	var grid [][]string
	for _, r := range rows {
		inner := strings.TrimSuffix(strings.TrimPrefix(r, "|"), "|")
		cells := strings.Split(inner, "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if isTableSepRow(cells) {
			continue
		}
		grid = append(grid, cells)
	}
	if len(grid) == 0 {
		return nil
	}

	cols := 0
	for _, r := range grid {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return nil
	}

	const sepW = 3 // " │ "
	const minCol = 6

	colW := make([]int, cols)
	for _, r := range grid {
		for i, c := range r {
			colW[i] = max(colW[i], lipgloss.Width(c))
		}
	}
	// Shrink the widest columns until the table fits the available width.
	total := (cols-1)*sepW + sumInts(colW)
	for total > width {
		widest := -1
		for i, w := range colW {
			if w > minCol && (widest < 0 || w > colW[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			break // every column at the floor; let cells wrap/truncate
		}
		colW[widest]--
		total--
	}

	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#444444"))
	sep := sepStyle.Render(" │ ")

	var out []string
	for ri, r := range grid {
		// Wrap every cell into its column, then emit the row band by band.
		cellLines := make([][]string, cols)
		rowHeight := 1
		for i := range cols {
			cell := ""
			if i < len(r) {
				cell = r[i]
			}
			cellLines[i] = wrapTableCell(cell, colW[i], codeStyle, boldStyle, ri == 0)
			rowHeight = max(rowHeight, len(cellLines[i]))
		}
		for h := 0; h < rowHeight; h++ {
			var sb strings.Builder
			for i := range cols {
				cell := ""
				if h < len(cellLines[i]) {
					cell = cellLines[i][h]
				}
				pad := colW[i] - lipgloss.Width(ansi.Strip(cell))
				sb.WriteString(cell)
				sb.WriteString(strings.Repeat(" ", max(pad, 0)))
				if i < cols-1 {
					sb.WriteString(sep)
				}
			}
			out = append(out, sb.String())
		}
	}
	return out
}

// wrapTableCell styles one table cell and wraps it to colW display columns.
func wrapTableCell(cell string, colW int, codeStyle, boldStyle lipgloss.Style, header bool) []string {
	if cell == "" {
		return []string{""}
	}
	s := styleInline(cell, codeStyle, boldStyle)
	if header {
		s = boldStyle.Render(s)
	}
	var out []string
	for _, l := range strings.Split(ansi.Wordwrap(s, colW, ""), "\n") {
		out = append(out, hardBreak(l, colW)...)
	}
	return out
}

// hardBreak splits a line into chunks of at most limit display columns.
// ansi.Wordwrap leaves words wider than the limit intact (it only breaks at
// spaces), so over-long tokens — URLs, identifiers, code spans — would be
// cut by the pane's defensive truncation; splitting them here keeps every
// character visible.
func hardBreak(s string, limit int) []string {
	if limit < 1 || lipgloss.Width(s) <= limit {
		return []string{s}
	}
	var out []string
	start, w := 0, 0
	for i, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > limit && i > start {
			out = append(out, s[start:i])
			start = i
			w = 0
		}
		w += rw
	}
	return append(out, s[start:])
}

func sumInts(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

// isTableSepRow reports whether every non-empty cell is a `---` separator.
func isTableSepRow(cells []string) bool {
	seen := false
	for _, c := range cells {
		if c == "" {
			continue
		}
		if !reTableSepCell.MatchString(c) {
			return false
		}
		seen = true
	}
	return seen
}

// styleInline applies inline code and bold styling to markdown spans.
func styleInline(s string, codeStyle, boldStyle lipgloss.Style) string {
	s = reMarkdownCode.ReplaceAllStringFunc(s, func(m string) string {
		return codeStyle.Render(strings.Trim(m, "`"))
	})
	s = reMarkdownBold.ReplaceAllStringFunc(s, func(m string) string {
		return boldStyle.Render(strings.Trim(m, "*"))
	})
	return s
}
