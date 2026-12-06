package ui

import "github.com/charmbracelet/lipgloss"

// textInput is a minimal single-line text editor for rename operations.
// It supports insertion, deletion, and cursor movement.
type textInput struct {
	buf    []rune
	cursor int
}

// newTextInput creates a textInput pre-filled with the given text and
// the cursor at the end.
func newTextInput(initial string) textInput {
	buf := []rune(initial)
	return textInput{buf: buf, cursor: len(buf)}
}

// insert inserts rune r at the cursor position and advances the cursor.
func (t *textInput) insert(r rune) {
	t.buf = append(t.buf, 0)
	copy(t.buf[t.cursor+1:], t.buf[t.cursor:])
	t.buf[t.cursor] = r
	t.cursor++
}

// deleteBack deletes the rune before the cursor (backspace).
func (t *textInput) deleteBack() {
	if t.cursor > 0 {
		t.buf = append(t.buf[:t.cursor-1], t.buf[t.cursor:]...)
		t.cursor--
	}
}

// moveLeft moves the cursor one position left.
func (t *textInput) moveLeft() {
	if t.cursor > 0 {
		t.cursor--
	}
}

// moveRight moves the cursor one position right.
func (t *textInput) moveRight() {
	if t.cursor < len(t.buf) {
		t.cursor++
	}
}

// moveStart moves the cursor to the beginning.
func (t *textInput) moveStart() {
	t.cursor = 0
}

// moveEnd moves the cursor to the end.
func (t *textInput) moveEnd() {
	t.cursor = len(t.buf)
}

// string returns the current text content.
func (t *textInput) string() string {
	return string(t.buf)
}

// Render renders the input with a block cursor at the current position.
// The cursor character uses cursorStyle for highlighting.
func (t *textInput) Render(cursorStyle lipgloss.Style) string {
	if len(t.buf) == 0 {
		return cursorStyle.Render(" ")
	}

	before := string(t.buf[:t.cursor])
	if t.cursor >= len(t.buf) {
		return before + cursorStyle.Render(" ")
	}
	at := string(t.buf[t.cursor])
	after := ""
	if t.cursor+1 < len(t.buf) {
		after = string(t.buf[t.cursor+1:])
	}
	return before + cursorStyle.Render(at) + after
}
