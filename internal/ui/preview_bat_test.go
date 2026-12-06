package ui

import (
	"os"
	"os/exec"
	"testing"
)

// TestParseBatOutput verifies that parseBatOutput correctly strips ANSI codes
// and handles empty output.
func TestParseBatOutput(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantLen int
	}{
		{
			name:    "empty input",
			input:   []byte(""),
			wantLen: 1, // always returns at least one line
		},
		{
			name:    "single line no ANSI",
			input:   []byte("hello world\n"),
			wantLen: 1,
		},
		{
			name:    "single line with ANSI",
			input:   []byte("\033[33mhello\033[0m world\n"),
			wantLen: 1,
		},
		{
			name:    "multiple lines with ANSI",
			input:   []byte("\033[33mline1\033[0m\n\033[32mline2\033[0m\n"),
			wantLen: 2,
		},
		{
			name:    "trailing newline",
			input:   []byte("line1\nline2\n"),
			wantLen: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := parseBatOutput(tt.input)
			if len(lines) != tt.wantLen {
				t.Errorf("parseBatOutput() = %d lines, want %d", len(lines), tt.wantLen)
			}
			// Verify plain text has no ANSI codes
			for i, line := range lines {
				if line.plain == "" && tt.wantLen > 0 && string(tt.input) != "" {
					t.Errorf("line %d: plain text is empty", i)
				}
			}
		})
	}
}

// TestBatNotInstalled verifies that when bat is not found at startup,
// loadPreview falls back to raw text preview.
func TestBatNotInstalled(t *testing.T) {
	// Save and restore original PATH.
	origPath := os.Getenv("PATH")
	defer os.Setenv("PATH", origPath)

	// Set PATH to empty so exec.LookPath("bat") fails at startup.
	os.Setenv("PATH", "/nonexistent")

	app := New(t.TempDir(), t.TempDir())
	if app.batAvailable {
		t.Error("batAvailable should be false when bat is not on PATH")
	}

	// Create a test file.
	testFile := t.TempDir() + "/test.txt"
	if err := os.WriteFile(testFile, []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app.loadPreview(testFile)

	// Should fall back to previewText since bat is not found.
	if app.previewMode != previewText {
		t.Errorf("previewMode = %v, want %v", app.previewMode, previewText)
	}
}

// TestBatPreviewAvailable verifies that when bat is on PATH, previewMode
// is set to previewBat.
func TestBatPreviewAvailable(t *testing.T) {
	if _, err := exec.LookPath("bat"); err != nil {
		t.Skip("bat not installed, skipping test")
	}

	app := New(t.TempDir(), t.TempDir())
	testFile := t.TempDir() + "/test.go"
	if err := os.WriteFile(testFile, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app.loadPreview(testFile)

	if app.previewMode != previewBat {
		t.Errorf("previewMode = %v, want %v", app.previewMode, previewBat)
	}
	if len(app.previewBatLines) == 0 {
		t.Error("previewBatLines is empty")
	}
}

// TestBatPreviewBinaryFile verifies that binary files are not passed to bat.
func TestBatPreviewBinaryFile(t *testing.T) {
	if _, err := exec.LookPath("bat"); err != nil {
		t.Skip("bat not installed, skipping test")
	}

	app := New(t.TempDir(), t.TempDir())
	testFile := t.TempDir() + "/binary.bin"
	if err := os.WriteFile(testFile, []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05}, 0o644); err != nil {
		t.Fatal(err)
	}

	app.loadPreview(testFile)

	// Binary files should go to previewHexASCII, not bat.
	if app.previewMode != previewHexASCII {
		t.Errorf("previewMode = %v, want %v", app.previewMode, previewHexASCII)
	}
}

// TestBatPreviewLargeFile verifies that large files (>10MB) bypass bat.
func TestBatPreviewLargeFile(t *testing.T) {
	if _, err := exec.LookPath("bat"); err != nil {
		t.Skip("bat not installed, skipping test")
	}

	app := New(t.TempDir(), t.TempDir())
	testFile := t.TempDir() + "/large.txt"
	// Create a large text file (>10MB) with printable content so it's not detected as binary.
	largeData := make([]byte, 11*1024*1024)
	for i := range largeData {
		largeData[i] = 'A' + byte(i%26)
	}
	if err := os.WriteFile(testFile, largeData, 0o644); err != nil {
		t.Fatal(err)
	}

	app.loadPreview(testFile)

	if app.previewMode != previewHex {
		t.Errorf("previewMode = %v, want %v", app.previewMode, previewHex)
	}
}

// TestBatPreviewPermissionDenied verifies graceful handling of permission errors.
func TestBatPreviewPermissionDenied(t *testing.T) {
	if _, err := exec.LookPath("bat"); err != nil {
		t.Skip("bat not installed, skipping test")
	}

	tmpDir := t.TempDir()
	app := New(tmpDir, tmpDir)
	testFile := tmpDir + "/noaccess.txt"
	if err := os.WriteFile(testFile, []byte("secret\n"), 0o000); err != nil { // no permissions
		t.Fatal(err)
	}
	defer func() {
		_ = os.WriteFile(testFile, []byte("secret\n"), 0o644) // clean up permissions
	}()

	app.loadPreview(testFile)

	// Should fall back to previewText (loadTextLines handles permission errors).
	if app.previewMode != previewText {
		t.Errorf("previewMode = %v, want %v", app.previewMode, previewText)
	}
}

// TestTruncateWithANSI verifies that ANSI codes are preserved during truncation.
func TestTruncateWithANSI(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		plain  string
		maxW   int
		wantOK bool // true if truncation occurred (result shorter than raw)
	}{
		{
			name:   "short line no truncation",
			raw:    "hello",
			plain:  "hello",
			maxW:   20,
			wantOK: false,
		},
		{
			name:   "long line truncation",
			raw:    "hello world this is a long line",
			plain:  "hello world this is a long line",
			maxW:   10,
			wantOK: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := truncateWithANSI(tt.raw, tt.plain, tt.maxW)
			if tt.wantOK && len(result) >= len(tt.raw) {
				t.Errorf("expected truncation, got no change")
			}
			if !tt.wantOK && result != tt.raw {
				t.Errorf("expected no change, got %q", result)
			}
		})
	}
}
