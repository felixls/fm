package ui

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	ansi "github.com/charmbracelet/x/ansi"
	"github.com/felixls/fm/internal/model"
)

const previewBytesPerLine = 16

// previewMode determines how file content is displayed.
type previewMode int

const (
	previewText     previewMode = iota // text content (small text files)
	previewBat                         // syntax-highlighted via bat
	previewHex                         // hex only (large text files >10MB)
	previewHexASCII                    // hex + ascii (binary files)
	previewArchive                     // archive listing
)

// renderPreviewOverlay renders a near-fullscreen file preview.
func (a *App) renderPreviewOverlay(base string) string {
	content := a.buildPreviewContent()

	boxW := a.width * 2 / 3
	if boxW < 60 {
		boxW = min(a.width-4, 60)
	}
	boxH := a.height * 2 / 3
	if boxH < 10 {
		boxH = min(a.height-2, 10)
	}

	style := a.styles.OverlayBorder.Width(boxW).Height(boxH).Padding(0, 1)
	box := style.Render(content)

	return a.applyOverlay(base, box)
}

func (a *App) buildPreviewContent() string {
	var sb strings.Builder

	// Title bar.
	modeLabel := "text"
	switch a.previewMode {
	case previewHex:
		modeLabel = "hex"
	case previewBat:
		modeLabel = "bat"
	case previewHexASCII:
		modeLabel = "hex+ascii"
	case previewArchive:
		modeLabel = "archive listing"
	}

	title := fmt.Sprintf("📄 %s  [%s]  %s",
		filepath.Base(a.previewPath),
		modeLabel,
		model.HumanSize(a.previewFi.Size()))

	sb.WriteString(a.styles.OverlayTitle.Render(title))
	sb.WriteString("\n")

	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#333333"))
	boxW := a.width * 2 / 3
	if boxW < 60 {
		boxW = min(a.width-4, 60)
	}
	boxH := a.height * 2 / 3
	if boxH < 10 {
		boxH = min(a.height-2, 10)
	}
	innerW := boxW - 6 // account for border (2) + padding (2*2 when applied via overlay centering)
	sb.WriteString(sepStyle.Render(strings.Repeat("─", innerW)))
	sb.WriteString("\n")

	// Content area: box height minus title, sep, bottom sep, and hint lines.
	contentH := max(boxH-6, 1)

	switch a.previewMode {
	case previewText:
		sb.WriteString(a.renderTextPreview(innerW, contentH))
	case previewBat:
		sb.WriteString(a.renderBatPreview(innerW, contentH))
	case previewHex:
		sb.WriteString(a.renderHexPreview(innerW, contentH, false))
	case previewHexASCII:
		sb.WriteString(a.renderHexPreview(innerW, contentH, true))
	case previewArchive:
		sb.WriteString(a.renderArchivePreview(innerW, contentH))
	}

	sb.WriteString(sepStyle.Render(strings.Repeat("─", innerW)))
	sb.WriteString("\n")
	sb.WriteString(a.styles.OverlayHint.Render(
		"j/k scroll  h/l scroll left/right  ctrl+d/u half-page  g/G top/bottom  q/esc close"))

	return sb.String()
}

// renderTextPreview renders cached text lines.
func (a *App) renderTextPreview(width, height int) string {
	total := len(a.previewLines)
	start := int(a.previewOffset)
	if start >= total {
		start = max(total-1, 0)
	}

	end := min(start+height, total)

	lineStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))
	numStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#444444"))

	var sb strings.Builder
	textW := width - 7 // line number column
	for i := start; i < end; i++ {
		line := a.previewLines[i]
		runes := []rune(line)
		if a.previewCol > 0 {
			if a.previewCol >= len(runes) {
				line = ""
			} else {
				line = string(runes[a.previewCol:])
			}
		}
		if lipgloss.Width(line) > textW {
			line = truncateRunes(line, textW)
		}
		num := fmt.Sprintf("%*d ", 5, i+1)
		sb.WriteString(numStyle.Render(num))
		sb.WriteString(lineStyle.Render(line))
		sb.WriteString("\n")
	}

	// Pad remaining lines.
	for i := end - start; i < height; i++ {
		sb.WriteString(strings.Repeat(" ", width))
		sb.WriteString("\n")
	}

	return sb.String()
}

// renderHexPreview reads a visible chunk from the file and renders it as hex.
// When showASCII is true, an ASCII representation column is appended.
func (a *App) renderHexPreview(width, height int, showASCII bool) string {
	bpl := previewBytesPerLine
	lines := height

	startByte := max(a.previewOffset*int64(bpl), 0)

	data := make([]byte, int64(bpl)*int64(lines))
	n := 0
	if f, err := os.Open(a.previewPath); err == nil {
		if _, err := f.Seek(startByte, 0); err == nil {
			n, _ = f.Read(data)
		}
		f.Close()
	}
	data = data[:n]

	offsetStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5"))
	hexStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))
	asciiStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#C39BD3"))

	var sb strings.Builder
	rows := (n + bpl - 1) / bpl
	if rows == 0 {
		rows = 1 // ensure at least one line for empty files
	}

	for i := range rows {
		off := startByte + int64(i*bpl)
		sb.WriteString(offsetStyle.Render(fmt.Sprintf("%08x", off)))
		sb.WriteString("  ")

		chunkStart := i * bpl
		chunkEnd := min(chunkStart+bpl, n)

		// Hex section (two groups of 8).
		var hexPart strings.Builder
		for j := range bpl {
			if j == 8 {
				hexPart.WriteString(" ")
			}
			if chunkStart+j < chunkEnd {
				fmt.Fprintf(&hexPart, "%02x ", data[chunkStart+j]) //nolint:gosec // hex output, not user-facing
			} else {
				hexPart.WriteString("   ")
			}
		}
		sb.WriteString(hexStyle.Render(hexPart.String()))

		if showASCII {
			sb.WriteString(" ")
			var asciiPart strings.Builder
			asciiPart.WriteString("|")
			for j := range bpl {
				if chunkStart+j < chunkEnd {
					c := data[chunkStart+j]
					if c >= 0x20 && c < 0x7f {
						asciiPart.WriteByte(c)
					} else {
						asciiPart.WriteByte('.')
					}
				} else {
					asciiPart.WriteByte(' ')
				}
			}
			asciiPart.WriteString("|")
			sb.WriteString(asciiStyle.Render(asciiPart.String()))
		}

		sb.WriteString("\n")
	}

	// Pad remaining lines.
	for i := rows; i < height; i++ {
		sb.WriteString(strings.Repeat(" ", width))
		sb.WriteString("\n")
	}

	return sb.String()
}

// --- Preview key handling ---

func (a *App) handlePreviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	totalLines := a.previewContentLines()

	switch msg.String() {
	case "esc", "q", "ctrl+c":
		a.showPreview = false
		a.previewLines = nil
		a.previewBatLines = nil

	case "j", "down":
		a.previewOffset++
		a.clampPreviewOffset(totalLines)

	case "k", "up":
		if a.previewOffset > 0 {
			a.previewOffset--
		}

	case "l", "right":
		a.previewCol += 8
		a.clampPreviewCol()

	case "h", "left":
		a.previewCol -= 8
		if a.previewCol < 0 {
			a.previewCol = 0
		}

	case "ctrl+d":
		a.previewOffset += int64(max(totalLines/2, 1))
		a.clampPreviewOffset(totalLines)

	case "ctrl+u":
		a.previewOffset -= int64(max(totalLines/2, 1))
		if a.previewOffset < 0 {
			a.previewOffset = 0
		}

	case "g":
		a.previewOffset = 0

	case "G":
		a.previewOffset = int64(max(totalLines-1, 0))
	}
	return a, nil
}

// previewContentLines returns the total scrollable lines based on preview mode.
func (a *App) previewContentLines() int {
	switch a.previewMode {
	case previewText:
		return len(a.previewLines)
	case previewBat:
		return len(a.previewBatLines)
	case previewHex, previewHexASCII:
		bpl := int64(previewBytesPerLine)
		total := (a.previewFi.Size() + bpl - 1) / bpl
		return int(total)
	case previewArchive:
		return len(a.previewLines)
	}
	return 0
}

func (a *App) clampPreviewOffset(totalLines int) {
	maxOff := int64(max(totalLines-1, 0))
	if a.previewOffset > maxOff {
		a.previewOffset = maxOff
	}
}

func (a *App) clampPreviewCol() {
	if a.previewMode != previewText {
		return
	}
	maxCol := 0
	for _, line := range a.previewLines {
		if w := lipgloss.Width(line); w > maxCol {
			maxCol = w
		}
	}
	visibleW := a.previewTextWidth()
	maxCol = max(maxCol-visibleW, 0)
	if a.previewCol > maxCol {
		a.previewCol = maxCol
	}
}

func (a *App) previewTextWidth() int {
	boxW := a.width * 2 / 3
	if boxW < 60 {
		boxW = min(a.width-4, 60)
	}
	innerW := boxW - 6
	return max(innerW-7, 1) // minus line number column
}

// loadPreview initializes the preview state for the given path.
func (a *App) loadPreview(path string) {
	fi, err := os.Stat(path)
	if err != nil {
		a.setFlash(fmt.Sprintf("preview: %v", err))
		return
	}
	if fi.IsDir() {
		a.setFlash("preview: cannot preview directory")
		return
	}

	a.showPreview = true
	a.previewPath = path
	a.previewFi = fi
	a.previewOffset = 0
	a.previewCol = 0

	isBin, _ := model.IsBinary(path)

	switch {
	case isBin:
		a.previewMode = previewHexASCII
	case fi.Size() > maxOpenSize:
		a.previewMode = previewHex
	default:
		// Try bat preview if available (detected at startup).
		if a.batAvailable {
			cmd := exec.CommandContext(context.Background(), "bat",
				"--style=numbers",
				"--color=always",
				"--paging=never",
				"--wrap=never",
				path,
			)
			cmd.Dir = filepath.Dir(path)
			out, err := cmd.Output()
			if err == nil {
				a.previewMode = previewBat
				a.previewLines = nil
				a.previewBatLines = parseBatOutput(out)
				return
			}
		}
		// Fallback to raw text preview.
		a.previewMode = previewText
		a.previewLines = loadTextLines(path)
	}
}

// loadTextLines reads a text file and returns its lines.
func loadTextLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) //nolint:mnd // allow long lines
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if lines == nil {
		lines = []string{""}
	}
	return lines
}

// loadArchivePreviewLines reads an archive and returns a text listing of its contents.
func loadArchivePreviewLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var reader io.ReadCloser = f

	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		gr, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("gzip: %w", err)
		}
		reader = gr
		defer gr.Close()
	}

	tr := tar.NewReader(reader)
	var lines []string
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		// Skip path traversal.
		if strings.HasPrefix(header.Name, "..") || strings.Contains(header.Name, "../") {
			continue
		}

		marker := " "
		if header.Typeflag == tar.TypeDir {
			marker = "📁"
		}
		lines = append(lines, fmt.Sprintf("%s  %s  %s",
			marker,
			header.Name,
			model.HumanSize(header.Size)))
	}

	if lines == nil {
		lines = []string{"(empty archive)"}
	}
	return lines, nil
}

// renderArchivePreview renders the cached archive listing.
func (a *App) renderArchivePreview(width, height int) string {
	total := len(a.previewLines)
	start := int(a.previewOffset)
	if start >= total {
		start = max(total-1, 0)
	}
	end := min(start+height, total)

	lineStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))
	var sb strings.Builder
	for i := start; i < end; i++ {
		line := a.previewLines[i]
		if lipgloss.Width(line) > width {
			line = truncateRunes(line, width)
		}
		sb.WriteString(lineStyle.Render(line))
		sb.WriteString("\n")
	}
	for i := end - start; i < height; i++ {
		sb.WriteString(strings.Repeat(" ", width))
		sb.WriteString("\n")
	}
	return sb.String()
}

// renderBatPreview renders bat's syntax-highlighted output.
// Each line is already ANSI-encoded; we render them through lipgloss which
// passes the ANSI codes through to the terminal for color rendering.
// Line numbers are included (from bat's --style=numbers).
func (a *App) renderBatPreview(width, height int) string {
	total := len(a.previewBatLines)
	start := int(a.previewOffset)
	if start >= total {
		start = max(total-1, 0)
	}

	end := min(start+height, total)

	var sb strings.Builder
	for i := start; i < end; i++ {
		line := a.previewBatLines[i]
		// Truncate to width using plain (ANSI-stripped) width.
		if lipgloss.Width(line.plain) > width {
			line.raw = truncateWithANSI(line.raw, line.plain, width)
		}
		sb.WriteString(line.raw)
		sb.WriteString("\n")
	}

	// Pad remaining lines.
	for i := end - start; i < height; i++ {
		sb.WriteString(strings.Repeat(" ", width))
		sb.WriteString("\n")
	}

	return sb.String()
}

// truncateWithANSI truncates a raw (ANSI-annotated) string to maxW display
// width. It uses the plain-text version to determine the truncation point,
// then extracts the corresponding prefix from the raw string.
func truncateWithANSI(raw, plain string, maxW int) string {
	// Count runes in plain until we hit maxW display width.
	runes := []rune(plain)
	w := 0
	truncateIdx := len(runes)
	for i, r := range runes {
		if w > maxW-3 {
			truncateIdx = i
			break
		}
		w += lipgloss.Width(string(r))
		if w >= maxW-3 {
			truncateIdx = i + 1
			break
		}
	}

	if truncateIdx >= len(runes) {
		return raw
	}

	// Walk through raw, skipping ANSI codes, counting runes.
	var result strings.Builder
	ri := 0
	runeCount := 0
	for ri < len(raw) {
		if runeCount >= truncateIdx {
			break
		}
		b := raw[ri]
		if b == 0x1b && ri+1 < len(raw) && raw[ri+1] == '[' {
			// Skip SGR sequence.
			ri += 2
			for ri < len(raw) && raw[ri] != 'm' {
				ri++
			}
			if ri < len(raw) {
				ri++ // include 'm'
			}
			continue
		}
		// Count this byte as a rune (approximate for multi-byte UTF-8).
		_, size := utf8.DecodeRuneInString(raw[ri:])
		result.WriteString(raw[ri : ri+size])
		ri += size
		runeCount++
	}
	return result.String() + "..."
}

// parseBatOutput parses bat's --color=always output into a slice of batLine,
// each containing the raw ANSI string and a plain-text version (ANSI stripped).
func parseBatOutput(data []byte) []batLine {
	lines := strings.Split(string(data), "\n")
	result := make([]batLine, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		plain := ansi.Strip(line)
		result = append(result, batLine{raw: line, plain: plain})
	}
	if len(result) == 0 {
		result = []batLine{{raw: "", plain: ""}}
	}
	return result
}
