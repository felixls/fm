package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	ansi "github.com/charmbracelet/x/ansi"
	"github.com/felixls/fm/internal/ops"
)

// renderHelpOverlay renders the keybinding help centered on top of the base view.
func (a *App) renderHelpOverlay(base string) string {
	content := a.buildHelpContent()

	box := a.styles.OverlayBorder.
		Padding(1, 3).
		Render(content)

	return a.applyOverlay(base, box)
}

func (a *App) buildHelpContent() string {
	var sb strings.Builder

	sb.WriteString(a.styles.OverlayTitle.Render("Keybindings"))
	sb.WriteString("\n\n")

	sections := []struct {
		title string
		binds [][2]string
	}{
		{"Navigation", [][2]string{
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
		{"File Operations", [][2]string{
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
		{"Preview", [][2]string{
			{"P", "Preview file (raw text or bat if available)"},
			{"j/k", "Scroll preview"},
			{"h/l", "Scroll horizontally"},
			{"ctrl+d/u", "Half-page scroll"},
			{"g/G", "Top/bottom of preview"},
		}},
		{"Git", [][2]string{
			{"g p", "git pull origin --recurse-submodules"},
			{"g g", "Open lazygit"},
		}},
		{"AI", [][2]string{
			{"A", "Toggle AI explanation panel (right pane)"},
			{":", "Ask a question about the explained file"},
			{"Ctrl+D / Ctrl+U", "Scroll the AI answer"},
			{"A / Esc / Q", "Exit AI mode"},
		}},
		{"View & Other", [][2]string{
			{".", "Toggle hidden files"},
			{"D", "Toggle disk usage sizes"},
			{"s", "Open shell at current dir"},
			{"?", "This help"},
			{"w", "Show operations"},
			{"q / Alt+Q", "Quit + cd to active dir"},
			{"Ctrl+C", "Quit (no cd)"},
		}},
	}

	maxKey := 0
	for _, sec := range sections {
		for _, b := range sec.binds {
			if len(b[0]) > maxKey {
				maxKey = len(b[0])
			}
		}
	}

	for _, sec := range sections {
		sb.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7FB3D5")).Render(sec.title))
		sb.WriteString("\n")
		for _, b := range sec.binds {
			fmt.Fprintf(&sb, "  %-*s  %s\n", maxKey, b[0], b[1])
		}
		sb.WriteString("\n")
	}

	sb.WriteString(a.styles.OverlayHint.Render("Press ? or Esc to close"))

	return sb.String()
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
