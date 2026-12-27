package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	ansi "github.com/charmbracelet/x/ansi"
)

func linePlainWidth(s string) int {
	return lipgloss.Width(ansi.Strip(s))
}

func TestRenderMarkdownLinesHeadings(t *testing.T) {
	t.Parallel()

	lines := renderMarkdownLines("# Title\n\n## Sub\n\nbody", 40)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Title") || !strings.Contains(joined, "Sub") {
		t.Errorf("headings missing: %q", joined)
	}
	if strings.Contains(joined, "#") {
		t.Errorf("raw hashes should be stripped: %q", joined)
	}
}

func TestRenderMarkdownLinesCodeFence(t *testing.T) {
	t.Parallel()

	lines := renderMarkdownLines("```go\nfunc main() {}\n```", 40)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "func main() {}") {
		t.Errorf("code content missing: %q", joined)
	}
	if strings.Contains(joined, "```") {
		t.Errorf("fences should be dropped: %q", joined)
	}
}

func TestRenderMarkdownLinesLists(t *testing.T) {
	t.Parallel()

	lines := renderMarkdownLines("- one\n- two", 40)
	joined := strings.Join(lines, "\n")
	if strings.Count(joined, "•") != 2 {
		t.Errorf("want 2 bullets: %q", joined)
	}
}

func TestRenderMarkdownLinesInline(t *testing.T) {
	t.Parallel()

	lines := renderMarkdownLines("uses `fmt.Println` and **bold** text", 80)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "fmt.Println") || !strings.Contains(joined, "bold") {
		t.Errorf("inline spans missing: %q", joined)
	}
	if strings.Contains(joined, "`") || strings.Contains(joined, "**") {
		t.Errorf("markers should be consumed: %q", joined)
	}
}

func TestRenderMarkdownLinesHardBreaksLongWords(t *testing.T) {
	t.Parallel()

	word := strings.Repeat("x", 95)
	lines := renderMarkdownLines("see "+word+" now", 40)
	joined := strings.Join(lines, "")
	if !strings.Contains(joined, word) {
		t.Errorf("long word lost to truncation: %q", joined)
	}
	for _, l := range lines {
		if linePlainWidth(l) > 40 {
			t.Errorf("line wider than width: %d: %q", linePlainWidth(l), l)
		}
	}
}

func TestRenderMarkdownLinesWrap(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("word ", 40)
	lines := renderMarkdownLines(long, 20)
	if len(lines) < 4 {
		t.Errorf("expected wrapped lines, got %d: %q", len(lines), lines)
	}
	for _, l := range lines {
		if linePlainWidth(l) > 20 {
			t.Errorf("line too wide (%d): %q", linePlainWidth(l), l)
		}
	}
}

func TestRenderMarkdownLinesEmpty(t *testing.T) {
	t.Parallel()

	lines := renderMarkdownLines("", 40)
	if len(lines) != 1 || lines[0] != "" {
		t.Errorf("empty markdown = %v", lines)
	}
}

func TestRenderMarkdownLinesTable(t *testing.T) {
	t.Parallel()

	md := "# T\n\n| Name | Size |\n|------|------|\n| a.go | 12 |\n| longer.go | 3 |"
	lines := renderMarkdownLines(md, 60)
	plain := make([]string, len(lines))
	for i, l := range lines {
		plain[i] = ansi.Strip(l)
	}
	joined := strings.Join(plain, "\n")

	if strings.Contains(joined, "------") {
		t.Error("separator row leaked into output")
	}
	if !strings.Contains(joined, "Name") || !strings.Contains(joined, "Size") {
		t.Error("header cells missing")
	}

	// Columns must align: the separator appears at the same column on
	// both body rows.
	idxA, idxL := -1, -1
	for _, l := range plain {
		if strings.Contains(l, "a.go") {
			idxA = strings.Index(l, "│")
		}
		if strings.Contains(l, "longer.go") {
			idxL = strings.Index(l, "│")
		}
	}
	if idxA < 0 || idxA != idxL {
		t.Errorf("columns not aligned: a.go=%d longer.go=%d\n%s", idxA, idxL, joined)
	}

	for _, l := range lines {
		if linePlainWidth(l) > 60 {
			t.Errorf("table line too wide: %q", l)
		}
	}
}

func TestRenderMarkdownLinesTableLongCells(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("word ", 40)
	md := "| Name | Description |\n|---|---|\n| x | " + long + " |\n| y | short |"
	lines := renderMarkdownLines(md, 40)

	if len(lines) == 0 {
		t.Fatal("no lines rendered")
	}
	for _, l := range lines {
		if linePlainWidth(l) > 40 {
			t.Errorf("line too wide (%d): %q", linePlainWidth(l), l)
		}
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "word") || !strings.Contains(joined, "short") {
		t.Errorf("cell content missing: %q", joined)
	}
}
