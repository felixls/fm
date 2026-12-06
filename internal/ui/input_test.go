package ui

import "testing"

func TestTextInputInsert(t *testing.T) {
	ti := newTextInput("")
	ti.insert('h')
	ti.insert('i')

	if got := ti.string(); got != "hi" {
		t.Errorf("expected 'hi', got %q", got)
	}
	if ti.cursor != 2 {
		t.Errorf("expected cursor at 2, got %d", ti.cursor)
	}
}

func TestTextInputDeleteBack(t *testing.T) {
	ti := newTextInput("hello")
	ti.cursor = 5
	ti.deleteBack()

	if got := ti.string(); got != "hell" {
		t.Errorf("expected 'hell', got %q", got)
	}
	if ti.cursor != 4 {
		t.Errorf("expected cursor at 4, got %d", ti.cursor)
	}
}

func TestTextInputMoveCursor(t *testing.T) {
	ti := newTextInput("abc")

	ti.moveLeft()
	if ti.cursor != 2 {
		t.Errorf("expected cursor at 2, got %d", ti.cursor)
	}

	ti.insert('X')
	if got := ti.string(); got != "abXc" {
		t.Errorf("expected 'abXc', got %q", got)
	}

	ti.moveStart()
	if ti.cursor != 0 {
		t.Errorf("expected cursor at 0, got %d", ti.cursor)
	}

	ti.moveEnd()
	if ti.cursor != 4 {
		t.Errorf("expected cursor at 4, got %d", ti.cursor)
	}
}

func TestTextInputDeleteAtStart(t *testing.T) {
	ti := newTextInput("abc")
	ti.cursor = 0
	ti.deleteBack() // should be no-op

	if got := ti.string(); got != "abc" {
		t.Errorf("expected 'abc', got %q", got)
	}
	if ti.cursor != 0 {
		t.Errorf("expected cursor at 0, got %d", ti.cursor)
	}
}

func TestTruncatePath(t *testing.T) {
	tests := []struct {
		input string
		maxW  int
		want  string
	}{
		{"/short", 20, "/short"},
		{"/very/long/path/that/does/not/fit", 15, "...does/not/fit"},
	}

	for _, tt := range tests {
		got := truncatePath(tt.input, tt.maxW)
		if got != tt.want {
			t.Errorf("truncatePath(%q, %d) = %q, want %q", tt.input, tt.maxW, got, tt.want)
		}
	}
}
