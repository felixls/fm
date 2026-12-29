package ui

import (
	"bytes"
	"os"
	"os/exec"
	"strings"

	cvt "charm.land/cvt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	uv "github.com/charmbracelet/ultraviolet"
	ansi "github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// termOutputMsg signals that an embedded terminal (lazygit, fzf) produced new
// output; the event loop re-renders the overlay in response.
type termOutputMsg struct{}

// termSession embeds a child TUI (lazygit, fzf) in a pty-backed virtual
// terminal so it can be rendered inside a centered overlay instead of taking
// over the whole screen.
//
// Data flow:
//   - child stdout (pty slave) → readOutput goroutine → em.Write
//   - em keeps a cell buffer of the child's screen
//   - View renders em.Render() inside an overlay border
//   - fm keys/mouse → em.SendKey/SendMouse → pumpInput goroutine → pty master
type termSession struct {
	cmd    *exec.Cmd
	ptmx   *os.File
	em     *cvt.SafeEmulator
	send   func(tea.Msg)
	innerW int
	innerH int

	// done, when set, produces the message delivered to the event loop after
	// the child exits. Callers set it before start.
	done func(err error) tea.Msg

	// capture, when non-nil, receives a copy of the child's stdout in
	// addition to the emulator. fzf uses it to recover the selected path
	// from the output stream.
	capture *bytes.Buffer

	// readDone is closed by readOutput after the pty reaches EOF, so
	// waitDone can deliver the done message only once all output has been
	// captured (otherwise the last chunk can race the done message).
	readDone chan struct{}
}

// termBoxSize returns the outer (border-included) size of the embedded
// terminal overlay: 80% of the terminal, with minimums so tiny terminals
// stay usable.
func termBoxSize(width, height int) (int, int) {
	boxW := width * 8 / 10
	boxH := height * 8 / 10
	if boxW < 40 {
		boxW = min(width, 40)
	}
	if boxH < 12 {
		boxH = min(height, 12)
	}
	return boxW, boxH
}

// termInnerSize returns the pty/emulator size (inside the overlay border).
func termInnerSize(width, height int) (int, int) {
	boxW, boxH := termBoxSize(width, height)
	return max(boxW-2, 10), max(boxH-2, 4)
}

// newTermSession starts cmd on a pty of the given size and creates the
// virtual terminal that mirrors its screen. send (optional) delivers messages
// back to the bubbletea event loop from background goroutines.
func newTermSession(c *exec.Cmd, w, h int, send func(tea.Msg)) (*termSession, error) {
	ptmx, err := pty.StartWithSize(c, &pty.Winsize{
		Rows: uint16(h), //nolint:gosec // sizes are bounded small ints
		Cols: uint16(w), //nolint:gosec // sizes are bounded small ints
	})
	if err != nil {
		return nil, err
	}
	return &termSession{
		cmd:      c,
		ptmx:     ptmx,
		em:       cvt.NewSafeEmulator(w, h),
		send:     send,
		innerW:   w,
		innerH:   h,
		readDone: make(chan struct{}),
	}, nil
}

// start launches the pump/reader/waiter goroutines.
func (s *termSession) start() {
	go s.pumpInput()
	go s.readOutput()
	go s.waitDone()
}

// notify delivers a message to the event loop when a sender is wired up.
func (s *termSession) notify(m tea.Msg) {
	if s.send != nil {
		s.send(m)
	}
}

// pumpInput forwards encoded input from the emulator to the pty. The emulator
// writes to an unbuffered pipe, so this goroutine must run for the whole
// session; it exits when the emulator is closed.
func (s *termSession) pumpInput() {
	buf := make([]byte, 256)
	for {
		n, err := s.em.Read(buf)
		if n > 0 {
			if _, werr := s.ptmx.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// readOutput feeds the child's output into the virtual terminal (and the
// optional capture buffer) and asks the event loop to re-render after every
// chunk.
func (s *termSession) readOutput() {
	defer close(s.readDone)
	buf := make([]byte, 8192)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			_, _ = s.em.Write(buf[:n])
			if s.capture != nil {
				s.capture.Write(buf[:n])
			}
			s.notify(termOutputMsg{})
		}
		if err != nil {
			return
		}
	}
}

// waitDone blocks until the child exits, waits for the output reader to
// drain the pty (so capture is complete), tears the session down, and
// reports through the caller-provided done message.
func (s *termSession) waitDone() {
	err := s.cmd.Wait()
	<-s.readDone
	_ = s.ptmx.Close()
	_ = s.em.Close()
	if s.done != nil {
		s.notify(s.done(err))
	}
}

// resize resizes both the emulator and the pty (SIGWINCH to the child).
func (s *termSession) resize(w, h int) {
	s.innerW, s.innerH = w, h
	s.em.Resize(w, h)
	_ = pty.Setsize(s.ptmx, &pty.Winsize{
		Rows: uint16(h), //nolint:gosec // sizes are bounded small ints
		Cols: uint16(w), //nolint:gosec // sizes are bounded small ints
	})
}

// renderTermOverlay renders an embedded terminal's screen centered on top of
// the base view, bordered like fm's other overlays.
func (a *App) renderTermOverlay(base string, s *termSession) string {
	content := s.em.Render()
	lines := strings.Split(content, "\n")

	// Pad every line to the emulator width so the border is rectangular
	// (Render may leave trailing cells unpadded).
	w := s.innerW
	padded := make([]string, 0, len(lines))
	for _, line := range lines {
		if pad := w - lipgloss.Width(line); pad > 0 {
			line += strings.Repeat(" ", pad)
		}
		padded = append(padded, line)
	}
	for len(padded) < s.innerH {
		padded = append(padded, strings.Repeat(" ", w))
	}

	box := a.styles.OverlayBorder.Render(strings.Join(padded, "\n"))
	return a.applyOverlay(base, box)
}

// handleTermKey forwards a key to an embedded terminal.
func (a *App) handleTermKey(s *termSession, msg tea.KeyMsg) {
	if k, ok := termKeyEvent(msg); ok {
		s.em.SendKey(k)
	}
}

// handleTermMouse forwards a mouse event, with coordinates made relative to
// the overlay's content area.
func (a *App) handleTermMouse(s *termSession, msg tea.MouseMsg) {
	m, ok := termMouseBase(msg)
	if !ok {
		return
	}
	boxW, boxH := termBoxSize(a.width, a.height)
	startRow := max((a.height-boxH)/2, 0)
	startCol := max((a.width-boxW)/2, 0)
	m.X = max(min(m.X-startCol-1, s.innerW-1), 0) // -1: skip the border
	m.Y = max(min(m.Y-startRow-1, s.innerH-1), 0)

	var ev uv.MouseEvent
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		ev = uv.MouseWheelEvent(m)
	default:
		switch msg.Action {
		case tea.MouseActionPress:
			ev = uv.MouseClickEvent(m)
		case tea.MouseActionRelease:
			ev = uv.MouseReleaseEvent(m)
		case tea.MouseActionMotion:
			ev = uv.MouseMotionEvent(m)
		}
	}
	if ev != nil {
		s.em.SendMouse(ev)
	}
}

// termKeyEvent converts a bubbletea key message into a ultraviolet key
// event, or reports whether the key is forwardable.
func termKeyEvent(msg tea.KeyMsg) (uv.KeyEvent, bool) {
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace:
		k := uv.Key{Text: string(msg.Runes)}
		if len(msg.Runes) > 0 {
			k.Code = msg.Runes[0]
		}
		if msg.Alt {
			k.Mod |= uv.ModAlt
		}
		return uv.KeyPressEvent(k), true
	case tea.KeyEnter:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}), true
	case tea.KeyBackspace:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyBackspace}), true
	case tea.KeyTab:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}), true
	case tea.KeyEscape:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyEscape}), true
	case tea.KeyUp:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyUp}), true
	case tea.KeyDown:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyDown}), true
	case tea.KeyLeft:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}), true
	case tea.KeyRight:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyRight}), true
	case tea.KeyPgUp:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyPgUp}), true
	case tea.KeyPgDown:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyPgDown}), true
	case tea.KeyHome:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyHome}), true
	case tea.KeyEnd:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyEnd}), true
	case tea.KeyDelete:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyDelete}), true
	case tea.KeyInsert:
		return uv.KeyPressEvent(uv.Key{Code: uv.KeyInsert}), true
	}

	// ctrl+letter: bubbletea encodes these as control-character key types
	// (KeyCtrlA == 1 ... KeyCtrlZ == 26). Explicit types above (tab, enter)
	// already claimed their colliding values.
	if msg.Type >= tea.KeyCtrlA && msg.Type <= tea.KeyCtrlZ {
		k := uv.Key{
			Code: rune(msg.Type-1) + 'a',
			Mod:  uv.ModCtrl,
		}
		return uv.KeyPressEvent(k), true
	}

	return nil, false
}

// termMouseBase converts a bubbletea mouse message into a ultraviolet mouse
// position and button. Coordinates are still in terminal space here; the
// caller re-bases them onto the overlay.
func termMouseBase(msg tea.MouseMsg) (uv.Mouse, bool) {
	m := uv.Mouse{X: msg.X, Y: msg.Y}
	switch msg.Button {
	case tea.MouseButtonLeft:
		m.Button = uv.MouseLeft
	case tea.MouseButtonMiddle:
		m.Button = uv.MouseMiddle
	case tea.MouseButtonRight:
		m.Button = uv.MouseRight
	case tea.MouseButtonWheelUp:
		m.Button = uv.MouseWheelUp
	case tea.MouseButtonWheelDown:
		m.Button = uv.MouseWheelDown
	default:
		return m, false
	}
	return m, true
}

// fzfSelection extracts the selected path from fzf's stdout stream. fzf
// prints its UI frames and, on accept, the chosen item (ANSI-styled) as the
// final output. Terminal redraws separate lines with \r (cursor returns to
// column 0), so the stream is split on \r and \n alike; the last non-empty
// fragment after stripping escapes is the result.
func fzfSelection(stream string) string {
	plain := ansi.Strip(stream)
	lines := strings.FieldsFunc(plain, func(r rune) bool { return r == '\r' || r == '\n' })
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
