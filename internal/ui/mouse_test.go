package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/felixls/fm/internal/model"
)

func TestPaneAt(t *testing.T) {
	a := &App{width: 80}
	// availWidth = 80 - 4 = 76, leftW = 38
	// Left pane content: col 2..36 (border+padding to width-border-1)
	if got := a.paneAt(2); got != 0 {
		t.Errorf("paneAt(2) = %d, want 0", got)
	}
	if got := a.paneAt(36); got != 0 {
		t.Errorf("paneAt(36) = %d, want 0", got)
	}
	// Right pane content: col 40..76
	if got := a.paneAt(40); got != 1 {
		t.Errorf("paneAt(40) = %d, want 1", got)
	}
	if got := a.paneAt(76); got != 1 {
		t.Errorf("paneAt(76) = %d, want 1", got)
	}
	// Outside panes (borders, gap, edges)
	if got := a.paneAt(0); got != -1 {
		t.Errorf("paneAt(0) = %d, want -1", got)
	}
	if got := a.paneAt(1); got != -1 {
		t.Errorf("paneAt(1) = %d, want -1", got)
	}
	if got := a.paneAt(37); got != -1 {
		t.Errorf("paneAt(37) = %d, want -1", got)
	}
	if got := a.paneAt(39); got != -1 {
		t.Errorf("paneAt(39) = %d, want -1", got)
	}
	if got := a.paneAt(77); got != -1 {
		t.Errorf("paneAt(77) = %d, want -1", got)
	}
	if got := a.paneAt(79); got != -1 {
		t.Errorf("paneAt(79) = %d, want -1", got)
	}
}

func TestEntryIndexAt(t *testing.T) {
	a := &App{
		panes: [2]*Pane{
			{Entries: []model.Entry{{Name: "a"}, {Name: "b"}, {Name: "c"}}, Offset: 0},
		},
	}

	// Row 0 = top border, row 1 = header, row 2 = separator → -1
	if got := a.entryIndexAt(0, 0); got != -1 {
		t.Errorf("entryIndexAt(0, 0) = %d, want -1", got)
	}
	if got := a.entryIndexAt(0, 1); got != -1 {
		t.Errorf("entryIndexAt(0, 1) = %d, want -1", got)
	}
	if got := a.entryIndexAt(0, 2); got != -1 {
		t.Errorf("entryIndexAt(0, 2) = %d, want -1", got)
	}

	// Row 3 = first entry
	if got := a.entryIndexAt(0, 3); got != 0 {
		t.Errorf("entryIndexAt(0, 3) = %d, want 0", got)
	}
	if got := a.entryIndexAt(0, 4); got != 1 {
		t.Errorf("entryIndexAt(0, 4) = %d, want 1", got)
	}
	if got := a.entryIndexAt(0, 5); got != 2 {
		t.Errorf("entryIndexAt(0, 5) = %d, want 2", got)
	}

	// Out of bounds
	if got := a.entryIndexAt(0, 6); got != -1 {
		t.Errorf("entryIndexAt(0, 6) = %d, want -1", got)
	}
}

func TestEntryIndexAtWithOffset(t *testing.T) {
	a := &App{
		panes: [2]*Pane{
			{Entries: []model.Entry{{Name: "a"}, {Name: "b"}, {Name: "c"}}, Offset: 5},
		},
	}

	// With offset 5, row 3 maps to entry index 5-3=2 (out of bounds since only 3 entries)
	if got := a.entryIndexAt(0, 3); got != -1 {
		t.Errorf("entryIndexAt(0, 3) with offset 5 = %d, want -1", got)
	}
}

func TestHandleMouseScroll(t *testing.T) {
	a := New("/tmp", "/tmp")
	a.Init()

	// Scroll up in browse mode
	msg := tea.MouseMsg{Button: tea.MouseButtonWheelUp, X: 10, Y: 5, Shift: false}
	_, cmd := a.handleMouse(msg)
	if cmd != nil {
		t.Error("expected nil cmd for scroll up")
	}

	// Scroll down in browse mode
	msg = tea.MouseMsg{Button: tea.MouseButtonWheelDown, X: 10, Y: 5, Shift: false}
	_, cmd = a.handleMouse(msg)
	if cmd != nil {
		t.Error("expected nil cmd for scroll down")
	}
}

func TestHandleMouseRelease(t *testing.T) {
	a := New("/tmp", "/tmp")
	a.Init()

	msg := tea.MouseMsg{Action: tea.MouseActionRelease}
	_, cmd := a.handleMouse(msg)
	if cmd != nil {
		t.Error("expected nil cmd for mouse release")
	}
}
