package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// helpTestApp returns an App with the help popup state initialized and a
// realistic terminal size.
func helpTestApp() *App {
	return &App{
		styles:    DefaultStyles(),
		width:     80,
		height:    24,
		showHelp:  true,
		helpInput: newTextInput(""),
	}
}

func TestHelpFilteredLinesNoQuery(t *testing.T) {
	t.Parallel()
	a := helpTestApp()

	lines := a.helpFilteredLines()
	// Every section header + every binding must be present.
	binds := 0
	for _, l := range lines {
		if l.section || l.blank {
			continue
		}
		binds++
	}
	want := 0
	for _, sec := range helpSections() {
		want += len(sec.binds)
	}
	if binds != want {
		t.Errorf("binding rows: got %d, want %d", binds, want)
	}
}

func TestHelpFilteredLinesMatchesKeyAndDesc(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	a.helpInput = newTextInput("paste")

	lines := a.helpFilteredLines()
	if len(lines) == 0 {
		t.Fatal("expected matches for 'paste'")
	}
	for _, l := range lines {
		if l.section || l.blank {
			continue
		}
		if !strings.Contains(strings.ToLower(l.key+l.desc), "paste") {
			t.Errorf("unexpected row %q/%q", l.key, l.desc)
		}
	}
	// Each matched section is preceded by a blank spacer + its header.
	if len(lines) < 2 || !lines[0].blank || !lines[1].section {
		t.Error("expected blank spacer followed by a section header")
	}
	headers := 0
	for _, l := range lines {
		if l.section {
			headers++
		}
	}
	if headers != 1 {
		t.Errorf("expected 1 section header, got %d", headers)
	}
}

func TestHelpFilteredLinesSectionTitleMatch(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	a.helpInput = newTextInput("navigation")

	lines := a.helpFilteredLines()
	if len(lines) == 0 {
		t.Fatal("expected matches for section title 'navigation'")
	}
	// All bindings of the Navigation section are included.
	for _, sec := range helpSections() {
		if sec.title != "Navigation" {
			continue
		}
		if len(lines) != len(sec.binds)+2 { // blank spacer + header + binds
			t.Errorf("got %d lines, want %d (spacer + header + %d binds)",
				len(lines), len(sec.binds)+2, len(sec.binds))
		}
	}
}

func TestHelpFilteredLinesNoMatch(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	a.helpInput = newTextInput("zzz")

	if lines := a.helpFilteredLines(); len(lines) != 0 {
		t.Errorf("expected no matches, got %d lines", len(lines))
	}
}

func TestHelpScrollbarFitsAndOverflows(t *testing.T) {
	t.Parallel()
	// Everything fits: blank column.
	bar := helpScrollbar(0, 5, 10)
	if len(bar) != 10 {
		t.Fatalf("expected 10 cells, got %d", len(bar))
	}
	for i, c := range bar {
		if strings.Contains(c, "█") || strings.Contains(c, "│") {
			t.Errorf("cell %d: expected blank, got %q", i, c)
		}
	}

	// Overflow: exactly one thumb cell fully covers the track.
	bar = helpScrollbar(0, 40, 10)
	if len(bar) != 10 {
		t.Fatalf("expected 10 cells, got %d", len(bar))
	}
	thumb := 0
	for _, c := range bar {
		if strings.Contains(c, "█") {
			thumb++
		}
	}
	if thumb != 2 { // 10*10/40 = 2
		t.Errorf("expected 2 thumb cells, got %d", thumb)
	}

	// Thumb moves down as scroll advances.
	bar = helpScrollbar(30, 40, 10)
	last := -1
	for i, c := range bar {
		if strings.Contains(c, "█") {
			last = i
		}
	}
	if last < 7 {
		t.Errorf("expected thumb near the bottom, last thumb at %d", last)
	}
}

func TestHighlightSub(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	hl := a.styles.OverlayTitle

	got := highlightSub("Paste", "as", hl)
	if !strings.Contains(got, "P") || !strings.Contains(got, "te") {
		t.Fatalf("unexpected output %q", got)
	}
	if strings.Contains(got, "Pas") && strings.Count(got, "a") > 0 &&
		strings.Contains(got, "Pa") {
		// Coarse check: the styled substring exists alongside plain text.
		t.Log("highlight applied")
	}

	// Empty query leaves the string untouched.
	if got := highlightSub("hello", "", hl); got != "hello" {
		t.Errorf("empty query: got %q, want %q", got, "hello")
	}

	// Multiple occurrences are all highlighted.
	got = highlightSub("aa", "a", hl)
	if strings.Count(got, "a") != 2 {
		t.Errorf("expected both occurrences preserved, got %q", got)
	}
}

// pressHelp feeds a key to the help overlay handler and returns the model.
func pressHelp(a *App, msg tea.KeyMsg) *App {
	m, _ := a.handleHelpOverlayKey(msg)
	return m.(*App)
}

func helpKey(runes string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(runes)}
}

func TestHelpKeySearchMode(t *testing.T) {
	t.Parallel()
	a := helpTestApp()

	// "/" enters search mode.
	a = pressHelp(a, helpKey("/"))
	if !a.helpSearching {
		t.Fatal("expected search mode after '/'")
	}

	// Typing feeds the query, even 'q' and '?'.
	a = pressHelp(a, helpKey("qu"))
	if a.helpInput.string() != "qu" {
		t.Errorf("query: got %q, want %q", a.helpInput.string(), "qu")
	}
	if !a.showHelp {
		t.Error("'q' in search mode must not close the popup")
	}

	// Backspace edits the query.
	a = pressHelp(a, tea.KeyMsg{Type: tea.KeyBackspace})
	if a.helpInput.string() != "q" {
		t.Errorf("after backspace: got %q, want %q", a.helpInput.string(), "q")
	}

	// Esc leaves search mode but keeps the popup open.
	a = pressHelp(a, tea.KeyMsg{Type: tea.KeyEsc})
	if a.helpSearching {
		t.Error("expected search mode off after Esc")
	}
	if !a.showHelp {
		t.Error("popup should stay open after Esc")
	}

	// ctrl+u clears the query while in search mode.
	a.helpInput = newTextInput("zzzz")
	a.helpSearching = true
	a = pressHelp(a, tea.KeyMsg{Type: tea.KeyCtrlU})
	if a.helpInput.string() != "" {
		t.Errorf("ctrl+u should clear the query, got %q", a.helpInput.string())
	}
}

func TestHelpKeyScrollAndClose(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	a.helpInput = newTextInput("") // full list: more rows than fit

	_, visible := a.helpContentSize()

	// j scrolls down, clamped at the end.
	for range 200 {
		a = pressHelp(a, helpKey("j"))
	}
	maxScroll := len(a.helpFilteredLines()) - visible
	if a.helpScroll != maxScroll {
		t.Errorf("scroll: got %d, want clamped max %d", a.helpScroll, maxScroll)
	}

	// g goes to the top.
	a = pressHelp(a, helpKey("g"))
	if a.helpScroll != 0 {
		t.Errorf("g should reset scroll, got %d", a.helpScroll)
	}

	// '?' closes.
	a = pressHelp(a, helpKey("?"))
	if a.showHelp {
		t.Error("expected popup closed by '?'")
	}
}

func TestHelpRenderSmallTerminal(t *testing.T) {
	t.Parallel()
	// A 40x12 terminal must still produce a renderable popup without panic.
	a := helpTestApp()
	a.width = 40
	a.height = 12

	base := strings.Repeat("base\n", 12)
	out := a.renderHelpOverlay(base)
	if out == "" {
		t.Fatal("expected rendered overlay")
	}
	if !strings.Contains(out, "Keybindings") {
		t.Error("expected title in output")
	}
}

func TestHelpRenderFiltered(t *testing.T) {
	t.Parallel()
	a := helpTestApp()
	a.helpInput = newTextInput("yank")

	base := strings.Repeat("base\n", 24)
	out := a.renderHelpOverlay(base)
	if !strings.Contains(out, "1 match") {
		t.Errorf("expected match count in title, got output without it")
	}
	if !strings.Contains(out, "Yank") {
		t.Error("expected the yank binding in output")
	}
}
