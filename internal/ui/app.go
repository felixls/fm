package ui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/felixls/fm/internal/ai"
	"github.com/felixls/fm/internal/model"
	"github.com/felixls/fm/internal/ops"
)

var errNotFoundInArchive = errors.New("file not found in archive")

// --- Messages ---

type tickMsg time.Time

type opDoneMsg struct{ id int }

type editorDoneMsg struct{ err error }

type duResultMsg struct {
	paneIdx int
	sizes   map[string]int64
}

type shellDoneMsg struct{}

type gitPullDoneMsg struct {
	dir string
	out string
	err error
}

type lazygitDoneMsg struct{ err error }

type fzfDoneMsg struct{ err error }

type fzfResultMsg struct {
	path string
	dir  string
}

type sha256ResultMsg struct {
	path string
	hash string
	err  error
}

// batLine represents a single rendered line from bat, with per-segment ANSI styling.
type batLine struct {
	raw   string // the raw string with embedded ANSI codes (for lipgloss rendering)
	plain string // ANSI codes stripped (for width calculations)
}

// --- Clipboard ---

type clipAction int

const (
	clipCopy clipAction = iota
	clipCut
)

type clipItem struct {
	path         string // disk path for regular files, or archive path for archive items
	name         string // display name (basename)
	archivePath  string // non-empty if this item came from an archive
	archiveDir   string // subdirectory within the archive (may be "")
	internalName string // full path inside the archive (e.g. "src/main.go")
}

type clipboard struct {
	items  []clipItem
	action clipAction
}

func (c clipboard) empty() bool { return len(c.items) == 0 }

// --- App modes ---

type appMode int

const (
	modeBrowse appMode = iota
	modeDeleteConfirm
	modeCutConfirm
	modeRename
	modeMkdir
	modeOpenConfirm
	modeTarConfirm
	modeSearch
	modeAI
	modeAIAsk
)

// maxOpenSize is the largest file size that opens in the editor without
// confirmation. Files larger than this trigger a y/n prompt on enter.
const maxOpenSize int64 = 10 * 1024 * 1024 // 10 MB

// --- App ---

// App is the root bubbletea model for fm.
type App struct {
	styles Styles
	panes  [2]*Pane
	active int

	width  int
	height int

	clip   clipboard
	opMgr  *ops.Manager
	editor string

	mode                appMode
	renameInput         textInput
	renameOldPath       string
	mkdirInput          textInput
	deletePaths         []string
	openPath            string
	openSize            int64
	openArchivePath     string // archive path for confirm-before-open
	openArchiveInternal string // internal path within archive
	tarEntries          []model.Entry

	searchInput      textInput
	searchQuery      string
	searchOrigCursor int

	quitWithCD bool

	gitLeader bool

	flash     string
	flashTime time.Time

	// Help popup state: helpInput is the search query, helpSearching is true
	// while the search field has focus.
	showHelp      bool
	helpInput     textInput
	helpSearching bool
	helpScroll    int
	showJobs      bool
	showInfo      bool
	jobsCursor    int

	infoPath   string
	infoFi     os.FileInfo
	infoMode   os.FileMode
	infoCursor int

	infoSHA256     string
	infoSHA256Busy bool

	// Lazygit overlay: an embedded pty-backed terminal session rendering
	// lazygit inside a centered box (see term_overlay.go). Nil when closed.
	lazySession *termSession

	// Fzf overlay: an embedded fzf session for recursive search (f).
	// fzfDir is the directory fzf was started in. Nil when closed.
	fzfSession *termSession
	fzfDir     string

	// send lets background goroutines push messages into the event loop;
	// main wires it to tea.Program.Send.
	send func(tea.Msg)

	showPreview     bool
	previewPath     string
	previewFi       os.FileInfo
	previewMode     previewMode
	previewOffset   int64
	previewCol      int
	previewLines    []string
	previewBatLines []batLine

	duNeedsRecompute [2]bool

	batAvailable bool

	// AI panel state. aiDirCtx is only touched from the aiRun goroutine
	// (one request in flight at a time); aiGen invalidates stale messages
	// after cancellation or a new request.
	aiActive     bool
	aiClient     ai.Client
	aiClientErr  error
	aiCache      *ai.Cache
	aiDirCtx     *ai.DirContext
	aiBatches    []ai.FileBatch // memoized batch plan for aiBatchesDir
	aiBatchesFP  string
	aiBatchesDir string
	aiTurns      []ai.Turn
	aiSubject    string // path being explained
	aiQuestion   string // question whose answer is streaming
	aiToolLabel  string // memory tool in flight ("memory_search"), for the title
	aiAnswer     strings.Builder
	aiBusy       bool
	aiCancel     context.CancelFunc
	aiChunkCh    chan string
	aiGen        int
	aiScroll     int
	aiLineCount  int
	aiFollow     bool   // keep the newest Q&A in view while a question streams
	aiPending    string // path awaiting debounced explanation
	aiPendingAt  time.Time
	aiAskInput   textInput
}

// New creates a new App with the given left and right pane paths.
func New(leftPath, rightPath string) *App {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}

	a := &App{
		styles: DefaultStyles(),
		panes: [2]*Pane{
			NewPane(leftPath),
			NewPane(rightPath),
		},
		active: 0,
		opMgr:  ops.NewManager(),
		mode:   modeBrowse,
		editor: editor,
	}
	_, err := exec.LookPath("bat")
	a.batAvailable = (err == nil)
	return a
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	a.reloadPane(0)
	a.reloadPane(1)
	return tea.Batch(
		waitForOpDone(a.opMgr.Done()),
		tickCmd(),
	)
}

// Update implements tea.Model.
//
//nolint:gocyclo // big switch on tea.Msg types is the bubbletea pattern
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.resizeTermOverlays()
		return a, nil

	case tickMsg:
		if a.flash != "" && time.Since(a.flashTime) > 3*time.Second {
			a.flash = ""
		}
		var cmds []tea.Cmd
		for i := range a.panes {
			if a.checkDirChanged(i) {
				a.reloadPane(i)
			}
			if a.duNeedsRecompute[i] {
				a.duNeedsRecompute[i] = false
				cmds = append(cmds, a.computeDU(i))
			}
		}
		if cmd := a.aiPendingCmd(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		cmds = append(cmds, tickCmd())
		return a, tea.Batch(cmds...)

	case opDoneMsg:
		op := a.opMgr.GetOp(msg.id)
		if op != nil {
			switch op.Status {
			case ops.StatusDone:
				a.setFlash(fmt.Sprintf("✓ %s complete", op.SrcName))
			case ops.StatusError:
				a.setFlash(fmt.Sprintf("✗ %s: %s", op.SrcName, op.Err))
			}
		}
		a.reloadPane(0)
		a.reloadPane(1)
		return a, waitForOpDone(a.opMgr.Done())

	case editorDoneMsg:
		a.reloadPane(a.active)
		if msg.err != nil {
			a.setFlash(fmt.Sprintf("editor: %v", msg.err))
		}
		return a, tea.Batch(tea.EnterAltScreen, tea.EnableMouseCellMotion)

	case shellDoneMsg:
		a.reloadPane(a.active)
		return a, tea.Batch(tea.EnterAltScreen, tea.EnableMouseCellMotion)

	case gitPullDoneMsg:
		if msg.err != nil {
			a.setFlash(fmt.Sprintf("✗ git pull: %s", shortLine(msg.out)))
		} else {
			a.setFlash(fmt.Sprintf("✓ git pull %s", filepath.Base(msg.dir)))
		}
		a.reloadPane(a.active)
		return a, nil

	case termOutputMsg:
		// The embedded terminal changed; the next View pass re-renders it.
		return a, nil

	case lazygitDoneMsg:
		a.lazySession = nil
		if msg.err != nil {
			a.setFlash(fmt.Sprintf("lazygit: %v", msg.err))
		}
		a.reloadPane(a.active)
		return a, nil

	case fzfDoneMsg:
		a.finishFzf(msg)
		return a, nil

	case duResultMsg:
		a.panes[msg.paneIdx].DUSizes = msg.sizes
		return a, nil

	case fzfResultMsg:
		a.handleFzfResult(msg)
		return a, nil

	case sha256ResultMsg:
		if a.showInfo && msg.path == a.infoPath {
			a.infoSHA256Busy = false
			if msg.err != nil {
				a.setFlash(fmt.Sprintf("sha256: %v", msg.err))
			} else {
				a.infoSHA256 = msg.hash
			}
		}
		return a, nil

	case aiChunkMsg, aiChunksDoneMsg, aiDoneMsg:
		return a.handleAIMsg(msg)

	case tea.MouseMsg:
		if a.forwardTermMouse(msg) {
			return a, nil
		}
		return a.handleMouse(msg)

	case tea.KeyMsg:
		if a.forwardTermKey(msg) {
			return a, nil
		}
		if a.showHelp {
			return a.handleHelpOverlayKey(msg)
		}
		if a.showJobs {
			return a.handleJobsOverlayKey(msg)
		}
		if a.showInfo {
			return a.handleInfoOverlayKey(msg)
		}
		if a.showPreview {
			return a.handlePreviewKey(msg)
		}

		switch a.mode {
		case modeBrowse:
			if a.gitLeader {
				return a.handleGitLeaderKey(msg)
			}
			return a.handleBrowseKey(msg)
		case modeDeleteConfirm:
			return a.handleDeleteConfirmKey(msg)
		case modeCutConfirm:
			return a.handleCutConfirmKey(msg)
		case modeRename:
			return a.handleRenameKey(msg)
		case modeMkdir:
			return a.handleMkdirKey(msg)
		case modeOpenConfirm:
			return a.handleOpenConfirmKey(msg)
		case modeTarConfirm:
			return a.handleTarConfirmKey(msg)
		case modeSearch:
			return a.handleSearchKey(msg)
		case modeAI:
			return a.handleAIKey(msg)
		case modeAIAsk:
			return a.handleAIAskKey(msg)
		}
	}

	return a, nil
}

// View implements tea.Model.
func (a *App) View() string {
	if a.width == 0 || a.height == 0 {
		return "Initializing..."
	}

	base := a.renderBase()

	if a.fzfSession != nil {
		return a.renderTermOverlay(base, a.fzfSession)
	}
	if a.lazySession != nil {
		return a.renderTermOverlay(base, a.lazySession)
	}
	if a.showHelp {
		return a.renderHelpOverlay(base)
	}
	if a.showJobs {
		return a.renderJobsOverlay(base)
	}
	if a.showInfo {
		return a.renderInfoOverlay(base)
	}
	if a.showPreview {
		return a.renderPreviewOverlay(base)
	}

	return base
}

func (a *App) renderBase() string {
	// Each pane's border adds 2 columns; two panes = 4 extra columns.
	availWidth := a.width - 4
	leftW := availWidth / 2
	rightW := availWidth - leftW

	// Panes border adds 2 rows; 1 status line + 1 prompt line.
	paneHeight := max(a.height-4, 4)

	left := a.renderPane(0, leftW, paneHeight)
	right := a.renderPane(1, rightW, paneHeight)
	if a.aiActive {
		right = a.renderAIPane(rightW, paneHeight)
	}

	panes := lipgloss.JoinHorizontal(lipgloss.Top, left, right)
	status := a.renderStatus()
	prompt := a.renderPrompt()

	return panes + "\n" + status + "\n" + prompt
}

// handleWheel scrolls the AI panel, the preview overlay, or the active pane
// in response to a wheel event. It reports whether the event was consumed.
func (a *App) handleWheel(msg tea.MouseMsg) (bool, tea.Model) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if a.aiActive {
			a.aiFollow = false
			if a.aiScroll > 0 {
				a.aiScroll--
			}
			return true, a
		}
		if a.showHelp {
			if a.helpScroll > 0 {
				a.helpScroll--
			}
			return true, a
		}
		if a.showPreview {
			if a.previewOffset > 0 {
				a.previewOffset--
			}
			return true, a
		}
		a.activePane().cursorUp()
		return true, a

	case tea.MouseButtonWheelDown:
		if a.aiActive {
			a.aiFollow = false
			a.aiScroll++
			return true, a
		}
		if a.showHelp {
			_, visible := a.helpContentSize()
			a.helpScroll = min(a.helpScroll+1, max(len(a.helpFilteredLines())-visible, 0))
			return true, a
		}
		if a.showPreview {
			totalLines := a.previewContentLines()
			a.previewOffset++
			a.clampPreviewOffset(totalLines)
			return true, a
		}
		a.activePane().cursorDown()
		return true, a

	case tea.MouseButtonMiddle, tea.MouseButtonRight:
		return true, a
	}
	return false, a
}

// --- Key handlers ---

func (a *App) handleHelpOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Search mode: every key feeds the query.
	if a.helpSearching {
		switch msg.String() {
		case "esc", "enter":
			a.helpSearching = false
		case "ctrl+u":
			a.helpInput = newTextInput("")
			a.helpScroll = 0
		case "backspace":
			a.helpInput.deleteBack()
			a.helpScroll = 0
		case "left":
			a.helpInput.moveLeft()
		case "right":
			a.helpInput.moveRight()
		default:
			for _, r := range msg.Runes {
				a.helpInput.insert(r)
			}
			a.helpScroll = 0
		}
		return a, nil
	}

	_, visible := a.helpContentSize()
	maxScroll := max(len(a.helpFilteredLines())-visible, 0)

	switch msg.String() {
	case "esc", "?", "q", "ctrl+c":
		a.showHelp = false
	case "/":
		a.helpSearching = true
	case "j", "down":
		a.helpScroll = min(a.helpScroll+1, maxScroll)
	case "k", "up":
		a.helpScroll = max(a.helpScroll-1, 0)
	case "ctrl+d":
		a.helpScroll = min(a.helpScroll+max(visible/2, 1), maxScroll)
	case "ctrl+u":
		a.helpScroll = max(a.helpScroll-max(visible/2, 1), 0)
	case "g":
		a.helpScroll = 0
	case "G":
		a.helpScroll = maxScroll
	}
	return a, nil
}

func (a *App) handleJobsOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	allOps := a.opMgr.Operations()
	switch msg.String() {
	case "esc", "w", "q", "ctrl+c":
		a.showJobs = false
		a.opMgr.ClearFinished()
		a.jobsCursor = 0
	case "j", "down":
		if a.jobsCursor < len(allOps)-1 {
			a.jobsCursor++
		}
	case "k", "up":
		if a.jobsCursor > 0 {
			a.jobsCursor--
		}
	case "x", "d":
		if a.jobsCursor < len(allOps) {
			op := allOps[a.jobsCursor]
			if a.opMgr.Cancel(op.ID) {
				a.setFlash(fmt.Sprintf("cancelling: %s", op.SrcName))
			}
		}
	}
	return a, nil
}

//nolint:gocyclo // big switch on key strings is the bubbletea pattern
func (a *App) handleBrowseKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return a, tea.Quit

	case "q", "alt+q":
		a.quitWithCD = true
		return a, tea.Quit

	case "tab", "shift+tab":
		a.activePane().exitVisual()
		a.active = 1 - a.active
		return a, nil

	case "left", "h":
		a.activePane().exitVisual()
		a.active = 0
		return a, nil

	case "right", "l":
		a.activePane().exitVisual()
		a.active = 1
		return a, nil

	case "v":
		a.activePane().toggleVisual()
		return a, nil

	case "j", "down":
		a.activePane().cursorDown()
		return a, nil

	case "k", "up":
		a.activePane().cursorUp()
		return a, nil

	case "pgdown", "ctrl+d":
		a.pageActive(1)
		return a, nil

	case "pgup", "ctrl+u":
		a.pageActive(-1)
		return a, nil

	case "g":
		a.gitLeader = true
		return a, nil

	case "enter":
		return a.handleEnter()

	case "backspace", "delete":
		return a.handleBackspace()

	case "y":
		a.handleYank()
		return a, nil

	case "c":
		a.handleCut()
		return a, nil

	case "p":
		return a.handlePaste()

	case "d":
		return a.handleDelete()

	case "r":
		return a.handleRename()

	case "a":
		return a.handleMkdir()

	case "t":
		return a.handleTar()

	case "i":
		return a.handleInfo()

	case "P":
		return a.handlePreview()

	case "A":
		return a.handleAIToggle()

	case ".":
		a.panes[0].showHidden = !a.panes[0].showHidden
		a.panes[1].showHidden = a.panes[0].showHidden
		a.reloadPane(0)
		a.reloadPane(1)
		if a.panes[0].showHidden {
			a.setFlash("hidden files: shown")
		} else {
			a.setFlash("hidden files: hidden")
		}
		return a, nil

	case "D":
		return a.toggleDUSizes()

	case "s":
		return a.handleShell()

	case "f":
		return a.handleFzf()

	case "/":
		a.mode = modeSearch
		a.searchInput = newTextInput("")
		a.searchOrigCursor = a.activePane().Cursor
		return a, nil

	case "n":
		a.searchNext(true)
		return a, nil

	case "N":
		a.searchNext(false)
		return a, nil

	case "?":
		a.showHelp = true
		a.helpSearching = false
		a.helpInput = newTextInput("")
		a.helpScroll = 0
		return a, nil

	case "w":
		a.showJobs = true
		return a, nil

	case "esc":
		if a.activePane().visualMode {
			a.activePane().exitVisual()
		}
		a.flash = ""
		return a, nil
	}

	return a, nil
}

// handleGitLeaderKey handles the second key of a g<key> sequence.
func (a *App) handleGitLeaderKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	a.gitLeader = false
	switch msg.String() {
	case "p":
		return a.gitPull()
	case "g":
		return a.openLazygit()
	default:
		return a, nil
	}
}

// pageActive moves the active pane's cursor up or down by the visible page
// size (the file-list rows inside a pane border).
func (a *App) pageActive(dir int) {
	// Same computation as renderPane/renderBase: pane height minus header
	// and separator rows.
	listHeight := max(max(a.height-4, 4)-2, 1)
	if dir > 0 {
		a.activePane().cursorPageDown(listHeight)
	} else {
		a.activePane().cursorPageUp(listHeight)
	}
}

// --- Mouse handling ---

func (a *App) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Scroll wheel: AI panel, preview overlay, or active pane.
	if handled, m := a.handleWheel(msg); handled {
		return m, nil
	}

	// Ignore release and motion events.
	if msg.Action == tea.MouseActionRelease || msg.Action == tea.MouseActionMotion {
		return a, nil
	}

	// Only handle left button press.
	if msg.Button != tea.MouseButtonLeft {
		return a, nil
	}

	row, col := msg.Y, msg.X

	// If any overlay is open, check if click is outside → close it.
	if a.showHelp || a.showJobs || a.showInfo {
		if !a.isInsideOverlay(row, col) {
			a.showHelp = false
			a.showJobs = false
			a.showInfo = false
		}
		return a, nil
	}

	// Preview overlay: scroll wheel handled above, clicks do nothing.
	if a.showPreview {
		return a, nil
	}

	// Browse mode: determine which pane was clicked.
	paneIdx := a.paneAt(col)
	if paneIdx < 0 {
		return a, nil // clicked outside panes (status bar, prompt, etc.)
	}

	// In AI mode the right pane is the AI panel: clicks there do nothing
	// and focus stays on the left pane.
	if a.aiActive && paneIdx == 1 {
		return a, nil
	}

	// Switch focus to clicked pane.
	if a.aiActive {
		a.active = 0
	} else {
		a.active = paneIdx
	}
	a.activePane().exitVisual()

	// Calculate entry index from row.
	entryIdx := a.entryIndexAt(paneIdx, row)
	if entryIdx < 0 {
		return a, nil // clicked in empty space within pane bounds
	}

	pane := a.panes[paneIdx]
	if entryIdx >= len(pane.Entries) {
		return a, nil
	}

	entry := &pane.Entries[entryIdx]

	// Left click: open entry.
	if entry.Name == ".." {
		return a.handleBackspace()
	}
	if entry.IsDir {
		// Archive-aware directory navigation.
		if pane.inArchive {
			pane.exitVisual()
			if pane.archiveDir == "" {
				pane.archiveDir = entry.Name
			} else {
				pane.archiveDir = filepath.Join(pane.archiveDir, entry.Name)
			}
			pane.Cursor = 0
			pane.Offset = 0
			a.reloadPane(a.active)
			return a, nil
		}
		pane.exitVisual()
		pane.Path = filepath.Join(pane.Path, entry.Name)
		pane.Cursor = 0
		pane.Offset = 0
		a.reloadPane(a.active)
		return a, nil
	}

	// Archive: enter as virtual directory.
	if entry.IsArchive {
		pane.exitVisual()
		pane.inArchive = true
		pane.archiveDir = ""
		pane.Path = filepath.Join(pane.Path, entry.Name)
		pane.archivePath = pane.Path
		pane.Cursor = 0
		pane.Offset = 0
		a.reloadPane(a.active)
		return a, nil
	}

	// Open file in editor.
	path := filepath.Join(pane.Path, entry.Name)
	if pane.inArchive {
		// Build internal path within the archive
		var internalPath string
		if pane.archiveDir != "" {
			internalPath = filepath.Join(pane.archiveDir, entry.Name)
		} else {
			internalPath = entry.Name
		}
		if entry.Size > maxOpenSize {
			a.mode = modeOpenConfirm
			a.openArchivePath = pane.archivePath
			a.openArchiveInternal = internalPath
			a.openSize = entry.Size
			return a, nil
		}
		return a, extractAndOpenEditor(pane.archivePath, internalPath, a.editor)
	}
	if entry.Size > maxOpenSize {
		a.mode = modeOpenConfirm
		a.openPath = path
		a.openSize = entry.Size
		return a, nil
	}
	return a, openEditor(a.editor, path)
}

// paneAt returns the pane index (0 or 1) for the given column, or -1 if
// the column is outside both panes.
//
// Each pane is rendered with lipgloss .Width(n).Height(n) which sets the
// total dimensions including the 1-char border on each side. Padding(0,1)
// adds 1 char of horizontal padding inside the border. So the content area
// is: startCol = border(1) + padding(1) = 2, endCol = width - border(1) - 1.
func (a *App) paneAt(col int) int {
	availWidth := a.width - 4
	leftW := availWidth / 2
	rightW := availWidth - leftW

	// Left pane: total width = leftW, content starts at col 2 (border+padding),
	// ends at col leftW-2 (1-indexed from left edge of left pane = 0).
	leftContentStart := 2
	leftContentEnd := leftW - 2
	if col >= leftContentStart && col <= leftContentEnd {
		return 0
	}

	// Right pane: starts after left pane (leftW cols) + 2 cols gap (left border right-edge + right border left-edge).
	// Actually the gap is: left pane's right border is at col leftW-1,
	// right pane's left border is at col leftW, gap at col leftW+1,
	// right pane content starts at col leftW+2.
	rightContentStart := leftW + 2
	rightContentEnd := leftW + 2 + rightW - 2
	if col >= rightContentStart && col <= rightContentEnd {
		return 1
	}
	return -1
}

// entryIndexAt returns the entry index for the given pane and row, or -1
// if the row is not on a file entry (header, separator, or empty space).
//
// The pane is rendered with lipgloss .Height(n) which includes the border.
// Row 0 = top border, row 1 = content header (path), row 2 = separator,
// row 3+ = file entries.
func (a *App) entryIndexAt(paneIdx, row int) int {
	pane := a.panes[paneIdx]
	// Row 0 = top border, row 1 = header, row 2 = separator, row 3+ = entries.
	if row < 3 {
		return -1
	}
	idx := row - 3 + pane.Offset
	if idx < 0 || idx >= len(pane.Entries) {
		return -1
	}
	return idx
}

// isInsideOverlay returns true if the given (row, col) falls within the
// currently open overlay box.
func (a *App) isInsideOverlay(row, col int) bool {
	var boxLines int
	var boxW int

	// Reconstruct overlay dimensions from the same logic as the render functions.
	switch {
	case a.showHelp:
		// Help popup: Padding(0, 2) adds 4 columns; border adds 2 more.
		// Body rows + 4 chrome lines + 2 border lines.
		contentW, bodyRows := a.helpContentSize()
		boxW = contentW + 6
		boxLines = bodyRows + helpChromeRows
	case a.showJobs:
		content := a.buildJobsContent()
		lines := strings.Split(content, "\n")
		boxLines = len(lines) + 2 // +2 for border
		for _, l := range lines {
			if w := lipgloss.Width(l); w+2 > boxW { // +2 for padding
				boxW = w + 2
			}
		}
	case a.showInfo:
		content := a.buildInfoContent()
		lines := strings.Split(content, "\n")
		boxLines = len(lines) + 2
		for _, l := range lines {
			if w := lipgloss.Width(l); w+2 > boxW {
				boxW = w + 2
			}
		}
	}

	if boxW == 0 {
		return false
	}

	startRow := (a.height - boxLines) / 2
	if startRow < 0 {
		startRow = 0
	}
	startCol := (a.width - boxW) / 2
	if startCol < 0 {
		startCol = 0
	}

	return row >= startRow && row < startRow+boxLines &&
		col >= startCol && col < startCol+boxW
}

func (a *App) handleEnter() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	entry := pane.SelectedEntry()
	if entry == nil {
		return a, nil
	}

	if entry.Name == ".." {
		return a.handleBackspace()
	}

	if entry.IsDir {
		// Archive-aware directory navigation.
		if pane.inArchive {
			pane.exitVisual()
			if pane.archiveDir == "" {
				pane.archiveDir = entry.Name
			} else {
				pane.archiveDir = filepath.Join(pane.archiveDir, entry.Name)
			}
			pane.Cursor = 0
			pane.Offset = 0
			a.reloadPane(a.active)
			return a, nil
		}
		pane.exitVisual()
		pane.Path = filepath.Join(pane.Path, entry.Name)
		pane.Cursor = 0
		pane.Offset = 0
		a.reloadPane(a.active)
		return a, nil
	}

	// Archive branch: enter archive as virtual directory.
	if entry.IsArchive {
		pane.exitVisual()
		pane.inArchive = true
		pane.archiveDir = ""
		pane.Path = filepath.Join(pane.Path, entry.Name)
		pane.archivePath = pane.Path
		pane.Cursor = 0
		pane.Offset = 0
		a.reloadPane(a.active)
		return a, nil
	}

	// Open file in editor.
	path := filepath.Join(pane.Path, entry.Name)
	if pane.inArchive {
		// Build internal path within the archive
		var internalPath string
		if pane.archiveDir != "" {
			internalPath = filepath.Join(pane.archiveDir, entry.Name)
		} else {
			internalPath = entry.Name
		}
		if entry.Size > maxOpenSize {
			a.mode = modeOpenConfirm
			a.openArchivePath = pane.archivePath
			a.openArchiveInternal = internalPath
			a.openSize = entry.Size
			return a, nil
		}
		return a, extractAndOpenEditor(pane.archivePath, internalPath, a.editor)
	}
	if entry.Size > maxOpenSize {
		a.mode = modeOpenConfirm
		a.openPath = path
		a.openSize = entry.Size
		return a, nil
	}
	return a, openEditor(a.editor, path)
}

func (a *App) handleBackspace() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	pane.exitVisual()

	// Exit archive mode if inside an archive.
	if pane.inArchive {
		if pane.archiveDir != "" {
			// Go up one subdirectory level within the archive.
			currentName := filepath.Base(pane.archiveDir)
			parent := filepath.Dir(pane.archiveDir)
			if parent == "." {
				parent = ""
			}
			pane.archiveDir = parent
			pane.Cursor = 0
			pane.Offset = 0
			a.reloadPane(a.active)
			// Try to position cursor on the directory we came from.
			for i, e := range pane.Entries {
				if e.Name == currentName {
					pane.Cursor = i
					break
				}
			}
			return a, nil
		}
		// Already at root: exit archive entirely.
		currentName := filepath.Base(pane.Path)
		pane.inArchive = false
		pane.archivePath = ""
		pane.archiveDir = ""
		parent := filepath.Dir(pane.Path)
		pane.Path = parent
		pane.Cursor = 0
		pane.Offset = 0
		a.reloadPane(a.active)
		// Try to position cursor on the archive we came from.
		for i, e := range pane.Entries {
			if e.Name == currentName {
				pane.Cursor = i
				break
			}
		}
		return a, nil
	}

	parent := filepath.Dir(pane.Path)
	if parent == pane.Path {
		return a, nil
	}
	// Prevent navigating above the remote mount root.
	if pane.remoteRoot != "" && pane.Path == pane.remoteRoot {
		return a, nil
	}
	// Find current dir in parent for cursor restoration.
	currentName := filepath.Base(pane.Path)
	pane.Path = parent
	pane.Cursor = 0
	pane.Offset = 0
	a.reloadPane(a.active)
	// Try to position cursor on the directory we came from.
	for i, e := range pane.Entries {
		if e.Name == currentName {
			pane.Cursor = i
			break
		}
	}
	return a, nil
}

func (a *App) handleYank() {
	pane := a.activePane()
	entries := pane.markedEntries()
	if len(entries) == 0 {
		return
	}
	items := make([]clipItem, len(entries))
	for i, e := range entries {
		if pane.inArchive && e.IsDir {
			continue // skip directories inside archives
		}
		var internalPath string
		if pane.inArchive {
			if pane.archiveDir != "" {
				internalPath = filepath.Join(pane.archiveDir, e.Name)
			} else {
				internalPath = e.Name
			}
			items[i] = clipItem{
				path:         pane.archivePath,
				name:         e.Name,
				archivePath:  pane.archivePath,
				archiveDir:   pane.archiveDir,
				internalName: internalPath,
			}
		} else {
			items[i] = clipItem{
				path: filepath.Join(pane.Path, e.Name),
				name: e.Name,
			}
		}
	}
	// Filter out skipped directories
	var filtered []clipItem
	for _, item := range items {
		if item.name != "" {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		a.setFlash("no files to yank (directories skipped)")
		return
	}
	a.clip = clipboard{items: filtered, action: clipCopy}
	if len(filtered) == 1 {
		if filtered[0].archivePath != "" {
			a.setFlash(fmt.Sprintf("yanked: %s (from %s)", filtered[0].name, filepath.Base(filtered[0].archivePath)))
		} else {
			a.setFlash(fmt.Sprintf("yanked: %s", filtered[0].name))
		}
	} else {
		a.setFlash(fmt.Sprintf("yanked: %d items", len(filtered)))
	}
	pane.exitVisual()
}

func (a *App) handleCut() {
	pane := a.activePane()
	if pane.inArchive {
		a.setFlash("cannot cut from inside an archive")
		return
	}
	entries := pane.markedEntries()
	if len(entries) == 0 {
		return
	}
	items := make([]clipItem, len(entries))
	for i, e := range entries {
		items[i] = clipItem{
			path: filepath.Join(pane.Path, e.Name),
			name: e.Name,
		}
	}
	a.clip = clipboard{items: items, action: clipCut}
	if len(items) == 1 {
		a.setFlash(fmt.Sprintf("cut: %s", items[0].name))
	} else {
		a.setFlash(fmt.Sprintf("cut: %d items", len(items)))
	}
	pane.exitVisual()
}

func (a *App) handlePaste() (tea.Model, tea.Cmd) {
	if a.clip.empty() {
		a.setFlash("nothing to paste")
		return a, nil
	}

	if a.activePane().inArchive {
		a.setFlash("cannot paste into archive")
		return a, nil
	}

	dstDir := a.panes[a.active].Path

	if a.clip.action == clipCut {
		a.mode = modeCutConfirm
		return a, nil
	}

	for _, item := range a.clip.items {
		if item.archivePath != "" {
			// Extract from archive to destination
			a.opMgr.ExtractFromArchive(item.archivePath, item.internalName, dstDir)
		} else {
			a.opMgr.Copy(item.path, dstDir)
		}
	}
	if len(a.clip.items) == 1 {
		item := a.clip.items[0]
		if item.archivePath != "" {
			a.setFlash(fmt.Sprintf("extracting %s from %s → %s", item.name, filepath.Base(item.archivePath), filepath.Base(dstDir)))
		} else {
			a.setFlash(fmt.Sprintf("copying %s → %s", item.name, filepath.Base(dstDir)))
		}
	} else {
		a.setFlash(fmt.Sprintf("copying %d items → %s", len(a.clip.items), filepath.Base(dstDir)))
	}
	return a, nil
}

func (a *App) handleDelete() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	if pane.inArchive {
		a.setFlash("cannot delete from inside an archive")
		return a, nil
	}
	entries := pane.markedEntries()
	if len(entries) == 0 {
		return a, nil
	}
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = filepath.Join(pane.Path, e.Name)
	}
	a.mode = modeDeleteConfirm
	a.deletePaths = paths
	return a, nil
}

func (a *App) handleDeleteConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "enter":
		var lastErr error
		deleted := 0
		for _, p := range a.deletePaths {
			if err := os.RemoveAll(p); err != nil {
				lastErr = err
			} else {
				deleted++
			}
		}
		a.mode = modeBrowse
		count := len(a.deletePaths)
		a.deletePaths = nil
		if lastErr != nil {
			a.setFlash(fmt.Sprintf("delete error (%d/%d ok): %v", deleted, count, lastErr))
		} else {
			if deleted == 1 {
				a.setFlash("deleted: 1 item")
			} else {
				a.setFlash(fmt.Sprintf("deleted: %d items", deleted))
			}
		}
		a.activePane().exitVisual()
		a.reloadPane(a.active)
		return a, nil

	case "n", "esc":
		a.mode = modeBrowse
		a.deletePaths = nil
		return a, nil
	}
	return a, nil
}

func (a *App) handleCutConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dstDir := a.panes[a.active].Path

	switch msg.String() {
	case "y", "enter":
		for _, item := range a.clip.items {
			a.opMgr.Move(item.path, dstDir)
		}
		if len(a.clip.items) == 1 {
			a.setFlash(fmt.Sprintf("moving %s → %s", a.clip.items[0].name, filepath.Base(dstDir)))
		} else {
			a.setFlash(fmt.Sprintf("moving %d items → %s", len(a.clip.items), filepath.Base(dstDir)))
		}
		a.clip = clipboard{}
		a.mode = modeBrowse
		return a, nil

	case "n", "esc":
		a.mode = modeBrowse
		return a, nil
	}
	return a, nil
}

func (a *App) handleRename() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	if pane.inArchive {
		a.setFlash("cannot rename inside archive")
		return a, nil
	}
	entry := pane.SelectedEntry()
	if entry == nil || entry.Name == ".." {
		return a, nil
	}
	a.mode = modeRename
	a.renameOldPath = filepath.Join(pane.Path, entry.Name)
	a.renameInput = newTextInput(entry.Name)
	return a, nil
}

func (a *App) handleRenameKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		newName := a.renameInput.string()
		if newName == "" {
			a.mode = modeBrowse
			return a, nil
		}
		dir := filepath.Dir(a.renameOldPath)
		newPath := filepath.Join(dir, newName)
		if newPath == a.renameOldPath {
			a.mode = modeBrowse
			return a, nil
		}
		err := os.Rename(a.renameOldPath, newPath)
		a.mode = modeBrowse
		if err != nil {
			a.setFlash(fmt.Sprintf("rename error: %v", err))
		} else {
			a.setFlash(fmt.Sprintf("renamed → %s", newName))
			a.reloadPane(a.active)
		}
		return a, nil

	case tea.KeyEscape:
		a.mode = modeBrowse
		return a, nil

	case tea.KeyBackspace:
		a.renameInput.deleteBack()
		return a, nil

	case tea.KeyLeft:
		a.renameInput.moveLeft()
		return a, nil

	case tea.KeyRight:
		a.renameInput.moveRight()
		return a, nil

	case tea.KeyHome, tea.KeyCtrlA:
		a.renameInput.moveStart()
		return a, nil

	case tea.KeyEnd, tea.KeyCtrlE:
		a.renameInput.moveEnd()
		return a, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		for _, r := range msg.Runes {
			a.renameInput.insert(r)
		}
	}

	return a, nil
}

func (a *App) handleMkdir() (tea.Model, tea.Cmd) {
	if a.activePane().inArchive {
		a.setFlash("cannot create directories inside archive")
		return a, nil
	}
	a.mode = modeMkdir
	a.mkdirInput = newTextInput("")
	return a, nil
}

func (a *App) handleMkdirKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		name := a.mkdirInput.string()
		if name == "" {
			a.mode = modeBrowse
			return a, nil
		}
		dir := filepath.Join(a.activePane().Path, name)
		err := os.MkdirAll(dir, 0o755) //nolint:mnd // standard dir perms
		a.mode = modeBrowse
		if err != nil {
			a.setFlash(fmt.Sprintf("mkdir error: %v", err))
		} else {
			a.setFlash(fmt.Sprintf("created: %s", name))
			a.reloadPane(a.active)
		}
		return a, nil

	case tea.KeyEscape:
		a.mode = modeBrowse
		return a, nil

	case tea.KeyBackspace:
		a.mkdirInput.deleteBack()
		return a, nil

	case tea.KeyLeft:
		a.mkdirInput.moveLeft()
		return a, nil

	case tea.KeyRight:
		a.mkdirInput.moveRight()
		return a, nil

	case tea.KeyHome, tea.KeyCtrlA:
		a.mkdirInput.moveStart()
		return a, nil

	case tea.KeyEnd, tea.KeyCtrlE:
		a.mkdirInput.moveEnd()
		return a, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		for _, r := range msg.Runes {
			a.mkdirInput.insert(r)
		}
	}

	return a, nil
}

func (a *App) handleOpenConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "enter":
		if a.openArchivePath != "" {
			// Extract and open from archive
			path := a.openArchivePath
			internal := a.openArchiveInternal
			a.mode = modeBrowse
			a.openArchivePath = ""
			a.openArchiveInternal = ""
			return a, extractAndOpenEditor(path, internal, a.editor)
		}
		path := a.openPath
		a.mode = modeBrowse
		a.openPath = ""
		return a, openEditor(a.editor, path)

	case "n", "esc":
		a.mode = modeBrowse
		a.openPath = ""
		a.openArchivePath = ""
		a.openArchiveInternal = ""
		return a, nil
	}
	return a, nil
}

func (a *App) handleTar() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	if pane.inArchive {
		a.setFlash("cannot tar from inside an archive")
		return a, nil
	}
	entries := pane.markedEntries()
	if len(entries) == 0 {
		return a, nil
	}
	a.mode = modeTarConfirm
	a.tarEntries = entries
	return a, nil
}

func (a *App) handleTarConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "enter":
		entries := a.tarEntries
		a.mode = modeBrowse
		a.tarEntries = nil

		pane := a.activePane()
		srcNames := make([]string, len(entries))
		for i, e := range entries {
			srcNames[i] = e.Name
		}

		var outputName string
		if len(srcNames) == 1 {
			outputName = srcNames[0] + ".tar.gz"
		} else {
			outputName = filepath.Base(pane.Path) + ".tar.gz"
		}

		a.opMgr.Tar(srcNames, pane.Path)

		if len(srcNames) == 1 {
			a.setFlash(fmt.Sprintf("tarring %s → %s", srcNames[0], outputName))
		} else {
			a.setFlash(fmt.Sprintf("tarring %d items → %s", len(srcNames), outputName))
		}
		pane.exitVisual()
		return a, nil

	case "n", "esc":
		a.mode = modeBrowse
		a.tarEntries = nil
		return a, nil
	}
	return a, nil
}

func (a *App) handleInfo() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	entry := pane.SelectedEntry()
	if entry == nil || entry.Name == ".." {
		return a, nil
	}
	path := filepath.Join(pane.Path, entry.Name)
	fi, err := os.Lstat(path)
	if err != nil {
		a.setFlash(fmt.Sprintf("info: %v", err))
		return a, nil
	}
	a.showInfo = true
	a.infoPath = path
	a.infoFi = fi
	a.infoMode = fi.Mode()
	a.infoCursor = 0
	a.infoSHA256 = ""
	a.infoSHA256Busy = false
	return a, nil
}

func (a *App) handlePreview() (tea.Model, tea.Cmd) {
	pane := a.activePane()
	entry := pane.SelectedEntry()
	if entry == nil || entry.Name == ".." {
		return a, nil
	}
	if entry.IsDir {
		return a, nil
	}

	// Archive preview: show listing of contents.
	if entry.IsArchive {
		path := filepath.Join(pane.Path, entry.Name)
		lines, err := loadArchivePreviewLines(path)
		if err != nil {
			a.setFlash(fmt.Sprintf("preview: %v", err))
			return a, nil
		}
		a.showPreview = true
		a.previewPath = path
		a.previewFi, _ = os.Stat(path)
		a.previewMode = previewArchive
		a.previewOffset = 0
		a.previewCol = 0
		a.previewLines = lines
		return a, nil
	}

	path := filepath.Join(pane.Path, entry.Name)
	a.loadPreview(path)
	return a, nil
}

func (a *App) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		a.searchQuery = a.searchInput.string()
		a.mode = modeBrowse
		return a, nil

	case tea.KeyEscape:
		a.mode = modeBrowse
		a.activePane().Cursor = a.searchOrigCursor
		return a, nil

	case tea.KeyBackspace:
		a.searchInput.deleteBack()
		a.runLiveSearch()
		return a, nil

	case tea.KeyLeft:
		a.searchInput.moveLeft()
		return a, nil

	case tea.KeyRight:
		a.searchInput.moveRight()
		return a, nil

	case tea.KeyHome, tea.KeyCtrlA:
		a.searchInput.moveStart()
		return a, nil

	case tea.KeyEnd, tea.KeyCtrlE:
		a.searchInput.moveEnd()
		return a, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		for _, r := range msg.Runes {
			a.searchInput.insert(r)
		}
		a.runLiveSearch()
	}

	return a, nil
}

// runLiveSearch jumps the cursor to the first entry matching the current
// search input, searching forward from the current position.
func (a *App) runLiveSearch() {
	q := a.searchInput.string()
	if q == "" {
		return
	}
	pane := a.activePane()
	if pane.Cursor > 0 && pane.Cursor < len(pane.Entries) {
		name := pane.Entries[pane.Cursor].Name
		if exactMatch(q, name) || fuzzyMatch(q, name) {
			return
		}
	}
	if idx := a.findMatch(q, pane.Cursor, true); idx >= 0 {
		pane.Cursor = idx
	}
}

// searchNext jumps to the next (or previous) match of the last search query.
func (a *App) searchNext(forward bool) {
	if a.searchQuery == "" {
		return
	}
	pane := a.activePane()
	if idx := a.findMatch(a.searchQuery, pane.Cursor, forward); idx >= 0 {
		pane.Cursor = idx
	} else {
		a.setFlash(fmt.Sprintf("no match: %s", a.searchQuery))
	}
}

// findMatch searches for query (case-insensitive substring) starting just
// after (forward) or before (!forward) the given index, wrapping around.
// The ".." pseudo-entry at index 0 is never matched. Returns -1 if no match.
// Exact substring matches are preferred; if none are found, fuzzy
// subsequence matching is used as a fallback (e.g. "gosu" → "go.sum").
func (a *App) findMatch(query string, from int, forward bool) int {
	if query == "" {
		return -1
	}
	pane := a.activePane()
	n := len(pane.Entries)
	if n <= 1 {
		return -1
	}
	for _, matchFn := range []func(string, string) bool{exactMatch, fuzzyMatch} {
		for i := 1; i < n; i++ {
			var idx int
			if forward {
				idx = (from + i) % n
			} else {
				idx = (from - i + n) % n
			}
			if idx == 0 {
				continue
			}
			if matchFn(query, pane.Entries[idx].Name) {
				return idx
			}
		}
	}
	return -1
}

// exactMatch returns true if name contains query as a case-insensitive
// substring.
func exactMatch(query, name string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(query))
}

// fuzzyMatch returns true if query characters appear in name as a
// case-insensitive subsequence (in order, not necessarily contiguous).
// e.g. "gosu" matches "go.sum".
func fuzzyMatch(query, name string) bool {
	q := strings.ToLower(query)
	n := strings.ToLower(name)
	qi := 0
	for ni := 0; ni < len(n) && qi < len(q); ni++ {
		if n[ni] == q[qi] {
			qi++
		}
	}
	return qi == len(q)
}

func (a *App) handleInfoOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "ctrl+c":
		a.showInfo = false

	case "left", "h":
		if a.infoCursor > 0 {
			a.infoCursor--
		}

	case "right", "l":
		if a.infoCursor < 8 {
			a.infoCursor++
		}

	case "0":
		a.infoCursor = 0

	case "$":
		a.infoCursor = 8

	case " ":
		a.togglePermBit(a.infoCursor)

	case "s":
		return a.computeInfoSHA256()

	case "enter":
		err := os.Chmod(a.infoPath, a.infoMode.Perm())
		a.showInfo = false
		if err != nil {
			a.setFlash(fmt.Sprintf("chmod: %v", err))
		} else {
			a.setFlash("permissions updated")
			a.reloadPane(a.active)
		}
	}
	return a, nil
}

func (a *App) activePane() *Pane { return a.panes[a.active] }

// resizeTermOverlays resizes any open embedded terminal overlay (fzf,
// lazygit) to the new terminal dimensions.
func (a *App) resizeTermOverlays() {
	w, h := termInnerSize(a.width, a.height)
	if a.lazySession != nil {
		a.lazySession.resize(w, h)
	}
	if a.fzfSession != nil {
		a.fzfSession.resize(w, h)
	}
}

// finishFzf closes an embedded fzf overlay and navigates to the selected
// path. fzf exits 0 when an item was accepted, 130 on esc/ctrl-c (cancel).
func (a *App) finishFzf(msg fzfDoneMsg) {
	s := a.fzfSession
	a.fzfSession = nil
	if msg.err != nil || s == nil || s.capture == nil {
		return
	}
	a.handleFzfResult(fzfResultMsg{
		path: fzfSelection(s.capture.String()),
		dir:  a.fzfDir,
	})
}

// forwardTermMouse sends a mouse event to an open embedded terminal overlay
// (fzf or lazygit), reporting whether it consumed the event.
func (a *App) forwardTermMouse(msg tea.MouseMsg) bool {
	if a.fzfSession != nil {
		a.handleTermMouse(a.fzfSession, msg)
		return true
	}
	if a.lazySession != nil {
		a.handleTermMouse(a.lazySession, msg)
		return true
	}
	return false
}

// forwardTermKey sends a key event to an open embedded terminal overlay
// (fzf or lazygit), reporting whether it consumed the event.
func (a *App) forwardTermKey(msg tea.KeyMsg) bool {
	if a.fzfSession != nil {
		a.handleTermKey(a.fzfSession, msg)
		return true
	}
	if a.lazySession != nil {
		a.handleTermKey(a.lazySession, msg)
		return true
	}
	return false
}

// QuitWithCD returns true if the user quit with alt+q (cd to active dir on exit).
func (a *App) QuitWithCD() bool { return a.quitWithCD }

// SetSend wires an external message sender (tea.Program.Send) so background
// goroutines, like the lazygit overlay's pty reader, can feed the event loop.
func (a *App) SetSend(send func(tea.Msg)) { a.send = send }

// ActiveDir returns the absolute path of the active pane's directory.
func (a *App) ActiveDir() string { return a.activePane().Path }

// SetRemoteRoot configures a pane as a remote mount with a display label
// and a navigation boundary (cannot go above root).
func (a *App) SetRemoteRoot(paneIdx int, displayPath, root string) {
	if paneIdx >= 0 && paneIdx < len(a.panes) && a.panes[paneIdx] != nil {
		a.panes[paneIdx].SetRemoteRoot(displayPath, root)
	}
}

func (a *App) reloadPane(idx int) {
	a.panes[idx].Reload()
	if a.panes[idx].showDUSizes {
		a.duNeedsRecompute[idx] = true
	}
}

// checkDirChanged returns true if the pane's directory mtime changed
// since the last reload, indicating external modification.
func (a *App) checkDirChanged(idx int) bool {
	pane := a.panes[idx]
	fi, err := os.Stat(pane.Path)
	if err != nil {
		return false
	}
	if pane.lastDirMod.IsZero() {
		pane.lastDirMod = fi.ModTime()
		return false
	}
	if fi.ModTime().After(pane.lastDirMod) {
		pane.lastDirMod = fi.ModTime()
		return true
	}
	return false
}

// toggleDUSizes enables/disables disk usage display for directories.
func (a *App) toggleDUSizes() (tea.Model, tea.Cmd) {
	val := !a.panes[0].showDUSizes
	a.panes[0].showDUSizes = val
	a.panes[1].showDUSizes = val
	if val {
		a.setFlash("du sizes: on")
		return a, tea.Batch(a.computeDU(0), a.computeDU(1))
	}
	a.setFlash("du sizes: off")
	return a, nil
}

// computeDU walks all directories in the pane and returns their sizes.
func (a *App) computeDU(idx int) tea.Cmd {
	pane := a.panes[idx]
	dir := pane.Path
	names := make([]string, 0)
	for _, e := range pane.Entries {
		if e.IsDir && e.Name != ".." {
			names = append(names, e.Name)
		}
	}
	return func() tea.Msg {
		sizes := make(map[string]int64, len(names))
		for _, name := range names {
			sizes[name] = model.DirSize(filepath.Join(dir, name))
		}
		return duResultMsg{paneIdx: idx, sizes: sizes}
	}
}

// gitPull runs git pull origin --recurse-submodules in the pane's current directory.
func (a *App) gitPull() (tea.Model, tea.Cmd) {
	if _, err := exec.LookPath("git"); err != nil {
		a.setFlash("git not found")
		return a, nil
	}
	p := a.activePane()
	if p.inArchive {
		a.setFlash("git pull: not available in archive")
		return a, nil
	}
	dir := p.Path
	a.setFlash(fmt.Sprintf("git pull %s...", filepath.Base(dir)))
	return a, func() tea.Msg {
		c := exec.Command("git", "pull", "origin", "--recurse-submodules") //nolint:gosec,noctx // fixed args
		c.Dir = dir
		out, err := c.CombinedOutput()
		return gitPullDoneMsg{dir: dir, out: strings.TrimSpace(string(out)), err: err}
	}
}

// openLazygit opens lazygit in a centered overlay (80% of the screen) backed
// by a pty and a virtual terminal, instead of suspending the TUI via
// tea.ExecProcess.
func (a *App) openLazygit() (tea.Model, tea.Cmd) {
	if _, err := exec.LookPath("lazygit"); err != nil {
		a.setFlash("lazygit not found")
		return a, nil
	}
	p := a.activePane()
	if p.inArchive {
		a.setFlash("lazygit: not available in archive")
		return a, nil
	}
	w, h := termInnerSize(a.width, a.height)
	c := exec.Command("lazygit") //nolint:gosec,noctx // fixed binary
	c.Dir = p.Path
	if os.Getenv("TERM") == "" {
		c.Env = append(os.Environ(), "TERM=xterm-256color")
	}
	s, err := newTermSession(c, w, h, a.send)
	if err != nil {
		a.setFlash(fmt.Sprintf("lazygit: %v", err))
		return a, nil
	}
	s.done = func(err error) tea.Msg { return lazygitDoneMsg{err: err} }
	a.lazySession = s
	s.start()
	return a, nil
}

// handleShell suspends the TUI and drops into $SHELL at the current directory.
func (a *App) handleShell() (tea.Model, tea.Cmd) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "sh"
	}
	msg := `\n  \033[36mfm\033[0m — type \033[1mexit\033[0m to return to fm\n\n`
	c := exec.Command(shell, "-c", "printf '"+msg+"'; exec "+shell+" -i") //nolint:gosec,noctx // shell path from $SHELL env var
	c.Dir = a.activePane().Path
	return a, tea.ExecProcess(c, func(_ error) tea.Msg {
		return shellDoneMsg{}
	})
}

// handleFzf opens an embedded fzf overlay for recursive file finding. The
// selected path is recovered from fzf's stdout stream when it exits 0.
func (a *App) handleFzf() (tea.Model, tea.Cmd) {
	if _, err := exec.LookPath("fzf"); err != nil {
		a.setFlash("fzf not found")
		return a, nil
	}
	p := a.activePane()
	dir := p.Path
	w, h := termInnerSize(a.width, a.height)
	c := exec.Command("sh", "-c", //nolint:gosec,noctx // fixed pipeline
		`(fd --type f --type d 2>/dev/null || find . \( -type f -o -type d \)) | fzf`)
	c.Dir = dir
	// termenv asks tmux for the terminal size via `tmux display-message -p`,
	// which fails with "no current client" when the pane has no attached
	// client (detached session, or an attach elsewhere); an empty TMUX makes
	// termenv fall back to the ioctl size instead.
	c.Env = append(os.Environ(), "TMUX=")
	s, err := newTermSession(c, w, h, a.send)
	if err != nil {
		a.setFlash(fmt.Sprintf("fzf: %v", err))
		return a, nil
	}
	s.capture = &bytes.Buffer{}
	s.done = func(err error) tea.Msg { return fzfDoneMsg{err: err} }
	a.fzfSession = s
	a.fzfDir = dir
	s.start()
	return a, nil
}

// handleFzfResult navigates the active pane to the fzf-selected path.
func (a *App) handleFzfResult(msg fzfResultMsg) {
	if msg.path == "" {
		return
	}
	pane := a.activePane()
	relPath := strings.TrimPrefix(msg.path, "./")
	absPath := filepath.Join(msg.dir, relPath)

	info, err := os.Stat(absPath)
	if err != nil {
		a.setFlash(fmt.Sprintf("fzf: %v", err))
		return
	}

	targetDir := msg.dir
	if !info.IsDir() {
		targetDir = filepath.Dir(absPath)
	}
	targetName := filepath.Base(absPath)

	pane.Path = targetDir
	pane.Cursor = 0
	pane.Offset = 0
	a.reloadPane(a.active)
	for i, e := range pane.Entries {
		if e.Name == targetName {
			pane.Cursor = i
			break
		}
	}
}

// cursorDown moves the cursor down by one.
func (p *Pane) cursorDown() {
	if p.Cursor < len(p.Entries)-1 {
		p.Cursor++
	}
	p.updateVisualSelection()
}

// cursorUp moves the cursor up by one.
func (p *Pane) cursorUp() {
	if p.Cursor > 0 {
		p.Cursor--
	}
	p.updateVisualSelection()
}

// cursorPageDown moves the cursor down by page (the visible list height).
func (p *Pane) cursorPageDown(page int) {
	p.Cursor = min(p.Cursor+page, len(p.Entries)-1)
	p.updateVisualSelection()
}

// cursorPageUp moves the cursor up by page (the visible list height).
func (p *Pane) cursorPageUp(page int) {
	p.Cursor = max(p.Cursor-page, 0)
	p.updateVisualSelection()
}

// --- Rendering ---

func (a *App) renderPane(idx, width, height int) string {
	pane := a.panes[idx]
	active := idx == a.active

	// Content dimensions (inside border + padding).
	// lipgloss Width(n)/Height(n) exclude the border, so the border is
	// added on top of these values. Padding(0,1) eats 2 cols from width.
	contentWidth := max(
		// horizontal padding only
		width-2, 1)
	contentHeight := max(
		// no vertical padding, border is external
		height, 1)

	content := pane.Render(a.styles, contentWidth, contentHeight, active)

	style := a.styles.InactivePane
	if active {
		style = a.styles.ActivePane
	}

	return style.Width(width).Height(height).Render(content)
}

func (a *App) renderStatus() string {
	var parts []string

	progress := a.renderProgress()
	if progress != "" {
		parts = append(parts, progress)
	} else if a.flash != "" {
		parts = append(parts, a.styles.Flash.Render(a.flash))
	}

	hints := lipgloss.NewStyle().Faint(true).Render(
		"j/k move  v visual  y yank  c cut  p paste  d del  r ren  a mkdir  t tar  i info  P preview  f fzf  / search  . hidden  D du  s shell  ←/→ pane  ? help  w ops  q quit")
	parts = append(parts, hints)

	status := strings.Join(parts, "  ")
	if a.width > 0 {
		status = lipgloss.NewStyle().MaxWidth(a.width).Render(status)
	}
	return a.styles.Status.Render(status)
}

func (a *App) renderProgress() string {
	allOps := a.opMgr.Operations()

	activeCount := 0
	var totalDone, totalTotal int64
	var firstName string

	for _, op := range allOps {
		if op.Status == ops.StatusRunning {
			activeCount++
			totalDone += op.DoneBytes()
			totalTotal += op.TotalBytes
			if firstName == "" {
				firstName = op.SrcName
			}
		}
	}

	if activeCount == 0 {
		return ""
	}

	ratio := 0.0
	if totalTotal > 0 {
		ratio = float64(totalDone) / float64(totalTotal)
	}

	pct := int(ratio * 100)
	bar := progressBar(ratio, 16, a.styles)

	if activeCount == 1 {
		return fmt.Sprintf("%s %s %s %d%%",
			a.styles.Progress.Render("⏳"),
			firstName, bar, pct)
	}

	return fmt.Sprintf("%s %s %s %d%% (%d ops)",
		a.styles.Progress.Render("⏳"),
		firstName, bar, pct, activeCount)
}

func (a *App) renderPrompt() string {
	if a.gitLeader {
		return a.styles.RenameLabel.Render(" g> (p=git pull  g=lazygit  esc=cancel)")
	}
	switch a.mode {
	case modeDeleteConfirm:
		count := len(a.deletePaths)
		var msg string
		if count == 1 {
			msg = fmt.Sprintf(" ⚠ Delete %q? [y/n]", filepath.Base(a.deletePaths[0]))
		} else {
			msg = fmt.Sprintf(" ⚠ Delete %d items? [y/n]", count)
		}
		return a.styles.Warning.Render(msg)

	case modeCutConfirm:
		dstDir := filepath.Base(a.panes[a.active].Path)
		var msg string
		if len(a.clip.items) == 1 {
			msg = fmt.Sprintf(" ⚠ Move %q → %s? [y/n]", a.clip.items[0].name, dstDir)
		} else {
			msg = fmt.Sprintf(" ⚠ Move %d items → %s? [y/n]", len(a.clip.items), dstDir)
		}
		return a.styles.Warning.Render(msg)

	case modeRename:
		input := a.renameInput.Render(a.styles.RenameCursor)
		return fmt.Sprintf(" %s %s  %s",
			a.styles.RenameLabel.Render("rename:"),
			input,
			a.styles.OverlayHint.Render("(enter=confirm, esc=cancel)"))

	case modeMkdir:
		input := a.mkdirInput.Render(a.styles.RenameCursor)
		return fmt.Sprintf(" %s %s  %s",
			a.styles.RenameLabel.Render("mkdir:"),
			input,
			a.styles.OverlayHint.Render("(enter=confirm, esc=cancel)"))

	case modeOpenConfirm:
		if a.openArchivePath != "" {
			msg := fmt.Sprintf(" ⚠ Extract and open large file %q (%s) from archive? [y/n]",
				filepath.Base(a.openArchiveInternal), model.HumanSize(a.openSize))
			return a.styles.Warning.Render(msg)
		}
		msg := fmt.Sprintf(" ⚠ Open large file %q (%s)? [y/n]",
			filepath.Base(a.openPath), model.HumanSize(a.openSize))
		return a.styles.Warning.Render(msg)

	case modeTarConfirm:
		var msg string
		if len(a.tarEntries) == 1 {
			var total int64
			for _, e := range a.tarEntries {
				total += e.Size
			}
			msg = fmt.Sprintf(" ⚠ Tar %q (%s)? [y/n]",
				a.tarEntries[0].Name, model.HumanSize(total))
		} else {
			msg = fmt.Sprintf(" ⚠ Tar %d items? [y/n]", len(a.tarEntries))
		}
		return a.styles.Warning.Render(msg)

	case modeSearch:
		input := a.searchInput.Render(a.styles.RenameCursor)
		return fmt.Sprintf(" %s %s  %s",
			a.styles.RenameLabel.Render("/"),
			input,
			a.styles.OverlayHint.Render("(enter=confirm, esc=cancel)"))

	case modeAIAsk:
		input := a.aiAskInput.Render(a.styles.RenameCursor)
		return fmt.Sprintf(" %s %s  %s",
			a.styles.RenameLabel.Render("ask:"),
			input,
			a.styles.OverlayHint.Render("(enter=ask, esc=cancel)"))

	case modeAI:
		return a.styles.OverlayHint.Render(
			" j/k move  :=ask  ctrl+d/u scroll answer  A/esc/q exit AI")

	default:
		if a.activePane().visualMode {
			count := len(a.activePane().Selected)
			return a.styles.RenameLabel.Render(
				fmt.Sprintf(" -- VISUAL -- %d selected (y/c/d to act, v to exit)", count))
		}
		return ""
	}
}

// --- Utilities ---

func (a *App) setFlash(msg string) {
	a.flash = msg
	a.flashTime = time.Now()
}

// shortLine collapses a command's output to a single line for flash display.
func shortLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	if s == "" {
		s = "command failed"
	}
	return s
}

func progressBar(ratio float64, width int, styles Styles) string {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := min(int(ratio*float64(width)), width)
	return styles.BarFull.Render(strings.Repeat("█", filled)) +
		styles.BarEmpty.Render(strings.Repeat("░", width-filled))
}

// --- Commands ---

func tickCmd() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func waitForOpDone(ch <-chan int) tea.Cmd {
	return func() tea.Msg {
		id := <-ch
		return opDoneMsg{id: id}
	}
}

// extractArchiveFile opens an archive file and extracts the content of the
// entry matching internalPath. It handles both .tar and .tar.gz archives.
func extractArchiveFile(archivePath, internalPath string) ([]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var reader io.ReadCloser = f

	// Handle gzip-compressed archives.
	lower := strings.ToLower(archivePath)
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
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		// Normalize the path (same as loadArchiveEntries)
		name := header.Name
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		for strings.HasPrefix(name, "/") {
			name = name[1:]
		}

		if name == internalPath && header.Typeflag == tar.TypeReg {
			content, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			return content, nil
		}
	}

	return nil, fmt.Errorf("%w: %s", errNotFoundInArchive, internalPath)
}

// extractAndOpenEditor extracts a file from an archive to a temp file and
// opens it in the editor. The temp file is not cleaned up (OS will reclaim).
func extractAndOpenEditor(archivePath, internalPath, editor string) tea.Cmd {
	content, err := extractArchiveFile(archivePath, internalPath)
	if err != nil {
		// We can't flash here directly, but the editor will fail.
		// The user will see an error when the editor tries to open.
		return func() tea.Msg {
			return editorDoneMsg{err: fmt.Errorf("extract from archive: %w", err)}
		}
	}

	// Preserve the original file extension for editor syntax highlighting.
	// os.CreateTemp replaces the last "*" with a random string, so putting
	// the extension after "*" ensures the final filename ends in .ext.
	ext := filepath.Ext(internalPath)
	pattern := "fm-archive-*"
	if ext != "" {
		pattern = "fm-archive-*" + ext
	}
	tmpFile, err := os.CreateTemp("", pattern)
	if err != nil {
		return func() tea.Msg {
			return editorDoneMsg{err: fmt.Errorf("create temp file: %w", err)}
		}
	}

	if _, err := tmpFile.Write(content); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return func() tea.Msg {
			return editorDoneMsg{err: fmt.Errorf("write temp file: %w", err)}
		}
	}
	tmpFile.Close()

	return openEditor(editor, tmpFile.Name())
}

func openEditor(editor, path string) tea.Cmd {
	ctx := context.Background()
	cmd := editor
	if strings.HasSuffix(path, ".db") || strings.HasSuffix(path, ".sqlite") {
		if _, err := exec.LookPath("sqlvim"); err == nil {
			cmd = "sqlvim"
		}
	}
	c := exec.CommandContext(ctx, cmd, path) //nolint:noctx // editor lifetime is user-controlled
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return editorDoneMsg{err: err}
	})
}
