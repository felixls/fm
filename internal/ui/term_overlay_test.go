package ui

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cvt "charm.land/cvt"
	tea "github.com/charmbracelet/bubbletea"
	uv "github.com/charmbracelet/ultraviolet"
	ansi "github.com/charmbracelet/x/ansi"
)

func TestTermBoxSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		width      int
		height     int
		wantW      int
		wantH      int
		wantInnerW int
		wantInnerH int
	}{
		{"80 percent of large terminal", 200, 100, 160, 80, 158, 78},
		{"minimums kick in", 50, 20, 40, 16, 38, 14},
		{"tiny terminal capped at screen", 30, 10, 30, 10, 28, 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotW, gotH := termBoxSize(tt.width, tt.height)
			if gotW != tt.wantW || gotH != tt.wantH {
				t.Fatalf("termBoxSize(%d, %d) = (%d, %d), want (%d, %d)",
					tt.width, tt.height, gotW, gotH, tt.wantW, tt.wantH)
			}
			inW, inH := termInnerSize(tt.width, tt.height)
			if inW != tt.wantInnerW || inH != tt.wantInnerH {
				t.Fatalf("termInnerSize(%d, %d) = (%d, %d), want (%d, %d)",
					tt.width, tt.height, inW, inH, tt.wantInnerW, tt.wantInnerH)
			}
		})
	}
}

func TestTermKeyEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		msg      tea.KeyMsg
		wantCode rune
		wantMod  uv.KeyMod
		wantText string
	}{
		{"runes forward text and code", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}, 'q', 0, "q"},
		{"space", tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}, ' ', 0, " "},
		{"enter", tea.KeyMsg{Type: tea.KeyEnter}, uv.KeyEnter, 0, ""},
		{"escape", tea.KeyMsg{Type: tea.KeyEscape}, uv.KeyEscape, 0, ""},
		{"tab", tea.KeyMsg{Type: tea.KeyTab}, uv.KeyTab, 0, ""},
		{"backspace", tea.KeyMsg{Type: tea.KeyBackspace}, uv.KeyBackspace, 0, ""},
		{"up arrow", tea.KeyMsg{Type: tea.KeyUp}, uv.KeyUp, 0, ""},
		{"pgdown", tea.KeyMsg{Type: tea.KeyPgDown}, uv.KeyPgDown, 0, ""},
		{"ctrl+a maps to letter with ctrl mod", tea.KeyMsg{Type: tea.KeyCtrlA}, 'a', uv.ModCtrl, ""},
		{"ctrl+z maps to letter with ctrl mod", tea.KeyMsg{Type: tea.KeyCtrlZ}, 'z', uv.ModCtrl, ""},
		{"alt+r sets alt mod", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r"), Alt: true}, 'r', uv.ModAlt, "r"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ev, ok := termKeyEvent(tt.msg)
			if !ok {
				t.Fatalf("termKeyEvent(%v) not forwardable", tt.msg)
			}
			k := ev.Key()
			if k.Code != tt.wantCode {
				t.Errorf("Code = %q, want %q", k.Code, tt.wantCode)
			}
			if k.Mod != tt.wantMod {
				t.Errorf("Mod = %v, want %v", k.Mod, tt.wantMod)
			}
			if k.Text != tt.wantText {
				t.Errorf("Text = %q, want %q", k.Text, tt.wantText)
			}
		})
	}
}

func TestTermKeyEventUnmapped(t *testing.T) {
	t.Parallel()
	if _, ok := termKeyEvent(tea.KeyMsg{Type: tea.KeyF1}); ok {
		t.Fatal("F1 should not be forwardable")
	}
}

// TestCvtKeyEncoding pins the byte sequences the virtual terminal emits for
// key events, guarding against encoder changes on charm.land/cvt upgrades.
func TestCvtKeyEncoding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  uv.Key
		// preWrite is fed to the emulator before the key, to put it into a
		// specific mode (e.g. application cursor keys).
		preWrite []byte
		want     string
	}{
		{"down is CSI B", uv.Key{Code: uv.KeyDown}, nil, "\x1b[B"},
		{"enter is CR", uv.Key{Code: uv.KeyEnter}, nil, "\r"},
		{"runes pass through", uv.Key{Text: "b", Code: 'b'}, nil, "b"},
		{
			"down is SS3 O B under application cursor keys",
			uv.Key{Code: uv.KeyDown},
			[]byte("\x1b[?1h"), // smkx, set by fullscreen apps like fzf
			"\x1bOB",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			em := cvt.NewSafeEmulator(80, 24)
			defer em.Close() //nolint:errcheck
			if tt.preWrite != nil {
				_, _ = em.Write(tt.preWrite)
			}
			// The input pipe is unbuffered: SendKey blocks until a reader
			// consumes it, so feed it from a goroutine.
			go em.SendKey(uv.KeyPressEvent(tt.key))
			buf := make([]byte, 64)
			n, err := em.Read(buf) //nolint:errcheck
			if err != nil || n == 0 {
				t.Fatalf("Read after SendKey(%+v): n=%d err=%v", tt.key, n, err)
			}
			if got := string(buf[:n]); got != tt.want {
				t.Errorf("SendKey(%+v) -> %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestTermMouseBase(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		msg        tea.MouseMsg
		wantButton uv.MouseButton
		wantOK     bool
	}{
		{"left click", tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}, uv.MouseLeft, true},
		{"wheel up", tea.MouseMsg{Button: tea.MouseButtonWheelUp}, uv.MouseWheelUp, true},
		{"wheel down", tea.MouseMsg{Button: tea.MouseButtonWheelDown}, uv.MouseWheelDown, true},
		{"unsupported button", tea.MouseMsg{Button: tea.MouseButtonBackward}, uv.MouseNone, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, ok := termMouseBase(tt.msg)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && m.Button != tt.wantButton {
				t.Errorf("Button = %v, want %v", m.Button, tt.wantButton)
			}
		})
	}
}

func TestFzfSelection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		stream string
		want   string
	}{
		{
			"picks the accepted item as last line",
			"\x1b[H\x1b[2J> docs\r\n> internal\x1b[B\x1b[32m> internal/ui\x1b[K\r\n\x1b[32minternal/ui/app.go\x1b[K\r\n",
			"internal/ui/app.go",
		},
		{
			"strips ANSI and trailing whitespace",
			"\x1b[1;38;5;212msrc/main.go\x1b[K \r\n",
			"src/main.go",
		},
		{"empty stream", "", ""},
		{"only escape sequences", "\x1b[H\x1b[2J\r\n\r\n", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fzfSelection(tt.stream); got != tt.want {
				t.Fatalf("fzfSelection(%q) = %q, want %q", tt.stream, got, tt.want)
			}
		})
	}
}

// TestTermSessionFzfEndToEnd drives a real fzf through a termSession: it
// waits for the UI, moves the selection to the next item, accepts it, and
// checks that the captured stdout stream yields the selected path.
func TestTermSessionFzfEndToEnd(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("fzf"); err != nil {
		t.Skip("fzf not installed")
	}

	dir := t.TempDir()
	for _, name := range []string{"alpha.txt", "beta.txt", "gamma.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	msgs := make(chan tea.Msg, 256)
	c := exec.Command("sh", "-c", `(printf 'alpha.txt\nbeta.txt\ngamma.txt\n') | fzf`) //nolint:gosec,noctx // fixed pipeline
	c.Dir = dir
	// Hermetic environment: the user's FZF_DEFAULT_OPTS (--multi, --tmux,
	// --border, …) must not change what this test drives.
	c.Env = nil
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "FZF_") {
			c.Env = append(c.Env, kv)
		}
	}
	s, err := newTermSession(c, 80, 24, func(m tea.Msg) { msgs <- m })
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	s.capture = &bytes.Buffer{}
	s.done = func(err error) tea.Msg { return fzfDoneMsg{err: err} }
	s.start()

	// Wait for fzf to render its UI, then give it a moment to finish its
	// terminal setup — input sent during startup can be discarded by it.
	sawFirstOutput := false
	for !sawFirstOutput {
		select {
		case <-msgs:
			sawFirstOutput = true
		case <-time.After(3 * time.Second):
			t.Fatal("fzf produced no output")
		}
	}
	time.Sleep(300 * time.Millisecond)

	// fzf's list is anchored to the prompt at the bottom of the screen — the
	// current item sits right above the prompt — so Up (not Down) moves from
	// the first item to the next. Move alpha → beta and accept.
	s.em.SendKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyUp}))
	time.Sleep(100 * time.Millisecond)
	s.em.SendKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))

	var fzfErr error
	done := false
	for !done {
		select {
		case m := <-msgs:
			if d, ok := m.(fzfDoneMsg); ok {
				fzfErr = d.err
				done = true
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for fzf to exit")
		}
	}
	if fzfErr != nil {
		t.Fatalf("fzf exit: %v", fzfErr)
	}

	stream := s.capture.String()
	if got := fzfSelection(stream); got != "beta.txt" {
		plain := ansi.Strip(stream)
		if len(plain) > 200 {
			plain = plain[len(plain)-200:]
		}
		t.Fatalf("fzfSelection = %q, want %q; stripped tail: %q", got, "beta.txt", plain)
	}
}
