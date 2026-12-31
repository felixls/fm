package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	ansi "github.com/charmbracelet/x/ansi"
	"github.com/felixls/fm/internal/ai"
	"github.com/felixls/fm/internal/model"
)

// aiDebounce delays re-explanation after cursor movement so fast
// j/k traversal doesn't spawn a request per keystroke.
const aiDebounce = 400 * time.Millisecond

// aiOverviewQuestion is the default prompt when the subject is a directory
// (e.g. pressing A over ".."): a whole-project overview.
const aiOverviewQuestion = "Give a concise overview of this project: what it does, " +
	"how the code is organized, and the role of the main files and directories."

// --- AI messages ---

type aiChunkMsg struct {
	gen  int
	text string
}

type aiChunksDoneMsg struct{ gen int }

type aiDoneMsg struct {
	gen      int
	path     string
	question string
	text     string
	err      error
}

// --- AI mode keys ---

// handleAIToggle turns the AI panel on for the entry under the cursor, or
// off when it is already active.
func (a *App) handleAIToggle() (tea.Model, tea.Cmd) {
	if a.aiActive {
		a.exitAI()
		return a, nil
	}

	if a.aiClient == nil && a.aiClientErr == nil {
		a.aiClient, a.aiClientErr = ai.FromEnv()
	}
	if a.aiClient == nil {
		a.setFlash("ai: " + shortLine(a.aiClientErr.Error()))
		return a, nil
	}

	entry := a.activePane().SelectedEntry()
	if entry == nil {
		return a, nil
	}
	a.aiActive = true
	a.mode = modeAI
	a.aiScroll = 0
	a.active = 0 // AI mode navigates the left pane only
	return a, a.aiStart(a.aiSubjectPath(), "")
}

// exitAI leaves AI mode, cancelling any in-flight request.
func (a *App) exitAI() {
	a.aiActive = false
	a.mode = modeBrowse
	a.aiScroll = 0
	a.aiPending = ""
	a.aiBusy = false
	if a.aiCancel != nil {
		a.aiCancel()
		a.aiCancel = nil
	}
}

// handleAIKey dispatches keys while the AI panel is open. AI-specific keys
// are handled here; everything else falls through to browse-mode handling
// on the left pane, re-explaining the selection when it changes.
func (a *App) handleAIKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return a, tea.Quit

	case "A", "esc", "q":
		a.exitAI()
		return a, nil

	case ":":
		a.mode = modeAIAsk
		a.aiAskInput = newTextInput("")
		return a, nil

	case "ctrl+d":
		a.aiFollow = false
		a.aiScroll += max(a.aiLineCount/2, 1)
		return a, nil

	case "ctrl+u":
		a.aiFollow = false
		a.aiScroll = max(a.aiScroll-max(a.aiLineCount/2, 1), 0)
		return a, nil

	case "tab", "shift+tab", "h", "left", "l", "right":
		// The right pane is the AI panel: pane switching is a no-op and
		// navigation always happens in the left pane.
		a.active = 0
		return a, nil
	}

	m, cmd := a.handleBrowseKey(msg)
	app, ok := m.(*App)
	if ok && app.aiActive && app.mode == modeAI {
		app.aiScheduleExplain()
	}
	return m, cmd
}

// handleAIAskKey handles the question prompt (modeAIAsk).
func (a *App) handleAIAskKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		q := strings.TrimSpace(a.aiAskInput.string())
		a.mode = modeAI
		if q == "" || a.aiBusy {
			return a, nil
		}
		return a, a.aiStart(a.aiSubject, q)

	case tea.KeyEscape:
		a.mode = modeAI
		return a, nil

	case tea.KeyBackspace:
		a.aiAskInput.deleteBack()
		return a, nil

	case tea.KeyLeft:
		a.aiAskInput.moveLeft()
		return a, nil

	case tea.KeyRight:
		a.aiAskInput.moveRight()
		return a, nil

	case tea.KeyHome, tea.KeyCtrlA:
		a.aiAskInput.moveStart()
		return a, nil

	case tea.KeyEnd, tea.KeyCtrlE:
		a.aiAskInput.moveEnd()
		return a, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		for _, r := range msg.Runes {
			a.aiAskInput.insert(r)
		}
	}
	return a, nil
}

// handleAIMsg processes streaming AI messages (chunks, channel close, and
// completed explanations). Stale messages from cancelled or superseded
// requests are dropped via the generation counter.
func (a *App) handleAIMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case aiChunkMsg:
		if v.gen == a.aiGen {
			a.aiAnswer.WriteString(v.text)
			// Tool status lines ("> 🧠 name…") surface in the panel title so
			// memory activity stays visible while the request runs.
			if name, ok := aiToolName(v.text); ok {
				a.aiToolLabel = name
			}
		}
		return a, a.aiStreamCmd()

	case aiChunksDoneMsg:
		if v.gen == a.aiGen {
			a.aiChunkCh = nil
		}
		return a, nil

	case aiDoneMsg:
		if v.gen != a.aiGen {
			return a, nil
		}
		a.aiBusy = false
		a.aiCancel = nil
		if v.err != nil {
			a.setFlash("✗ ai: " + shortLine(v.err.Error()))
			return a, nil
		}
		if a.aiToolLabel != "" {
			a.setFlash("🧠 " + a.aiToolLabel)
			a.aiToolLabel = ""
		}
		if v.question == "" {
			a.aiTurns = nil
		}
		a.aiTurns = append(a.aiTurns, ai.Turn{Question: v.question, Answer: v.text})
		return a, nil
	}
	return a, nil
}

// aiPendingCmd starts the debounced explanation once the pending path has
// been stable for aiDebounce and no request is in flight.
func (a *App) aiPendingCmd() tea.Cmd {
	if !a.aiActive || a.aiBusy || a.aiPending == "" ||
		time.Since(a.aiPendingAt) < aiDebounce {
		return nil
	}
	p := a.aiPending
	a.aiPending = ""
	return a.aiStart(p, "")
}

// aiSubjectPath resolves the entry under the cursor to the path the AI panel
// should explain. For ".." the subject is the pane's current directory:
// entering a directory parks the cursor on "..", and explaining the directory
// you came from reads as a stale answer — from the user's point of view ".."
// means "where I am now". Inside an archive ".." keeps SelectedPath's empty
// string (exit-archive signal).
func (a *App) aiSubjectPath() string {
	pane := a.activePane()
	if e := pane.SelectedEntry(); e != nil && e.Name == ".." && !pane.inArchive {
		return pane.Path
	}
	return pane.SelectedPath()
}

// aiScheduleExplain queues a debounced explanation when the cursor lands on
// a different entry than the one being explained.
func (a *App) aiScheduleExplain() {
	entry := a.activePane().SelectedEntry()
	if entry == nil {
		return
	}
	path := a.aiSubjectPath()
	if path == "" || path == a.aiSubject || path == a.aiPending {
		return
	}
	a.aiPending = path
	a.aiPendingAt = time.Now()
}

// --- AI request lifecycle ---

// aiStart begins explaining path (or asking question about it). It returns
// the commands that stream chunks and deliver the final result.
func (a *App) aiStart(path, question string) tea.Cmd {
	if path == "" || a.aiClient == nil {
		return nil
	}
	asked := question != ""
	// Directory subjects (e.g. ".." → the parent directory) get the
	// project-overview prompt unless a question was asked.
	if !asked {
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			question = aiOverviewQuestion
		}
	}
	if a.aiCancel != nil {
		a.aiCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.aiCancel = cancel
	a.aiGen++
	a.aiBusy = true
	a.aiSubject = path
	a.aiQuestion = question
	a.aiToolLabel = ""
	a.aiAnswer.Reset()
	a.aiScroll = 0
	// Only an asked question follows the panel to the newest content; the
	// automatic explanation always starts at the top.
	a.aiFollow = asked
	if !asked {
		// New subject (file OR directory — directories get the overview
		// prompt substituted above): start a fresh transcript instead of
		// appending to the previous subject's.
		a.aiTurns = nil
	}

	history := append([]ai.Turn(nil), a.aiTurns...) //nolint:gocritic // snapshot for the goroutine
	client := a.aiClient
	// The cache follows the project being explained: moving between projects
	// must not keep reading and writing the first project's tree, and entries
	// left at an older cache location are migrated once.
	cacheDir := ai.CacheDirFor(path)
	if a.aiCache == nil || a.aiCache.Dir() != cacheDir {
		a.aiCache = ai.NewCache(cacheDir)
	}
	a.aiCache.MigrateFrom(ai.LegacyCacheDirFor(path))
	cache := a.aiCache
	gen := a.aiGen
	ch := make(chan string, 256)
	a.aiChunkCh = ch

	return tea.Batch(
		func() tea.Msg {
			text, err := a.aiRun(ctx, client, cache, path, question, history, func(s string) {
				select {
				case ch <- s:
				case <-ctx.Done():
				}
			})
			close(ch)
			return aiDoneMsg{gen: gen, path: path, question: question, text: text, err: err}
		},
		a.aiStreamCmd(),
	)
}

// aiStreamCmd returns one chunk from the streaming channel, re-arming
// itself on every aiChunkMsg.
func (a *App) aiStreamCmd() tea.Cmd {
	ch := a.aiChunkCh
	if ch == nil {
		return nil
	}
	gen := a.aiGen
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return aiChunksDoneMsg{gen: gen}
		}
		return aiChunkMsg{gen: gen, text: s}
	}
}

// aiRun gathers context, consults the cache, and calls the backend. It runs
// off the UI loop, so it only touches its captured arguments.
func (a *App) aiRun(ctx context.Context, client ai.Client, cache *ai.Cache,
	path, question string, history []ai.Turn, onChunk func(string),
) (string, error) {
	// The wire replay of the Q&A is capped; the transcript keeps showing all.
	history = ai.TrimHistory(history)
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if fi.IsDir() {
		// Directory subject: the context covers the directory itself.
		dir = path
	}
	dirFP := ai.FingerprintDir(dir)

	fileFP := ""
	var content string
	if !fi.IsDir() {
		if ffi, ferr := os.Stat(path); ferr == nil {
			fileFP = fmt.Sprintf("%d-%d", ffi.Size(), ffi.ModTime().UnixNano())
		}
		if isBin, _ := model.IsBinary(path); !isBin {
			if data, rerr := os.ReadFile(path); rerr == nil { //nolint:gosec // user-selected file
				content = string(data[:min(len(data), ai.MaxFileBytes)])
			}
		}
	}

	key := ai.CacheKey(client.ID(), dirFP, fileFP, question)
	if cached, ok := cache.Get(key); ok {
		return cached, nil
	}

	// Project-wide context: where everything lives (plus the README) and
	// any files whose names match the question, so questions about other
	// parts of the project still receive the relevant code.
	root := ai.GitRoot(dir)
	project := ai.BuildProjectContext(root)
	related := ai.FindRelatedFiles(root, question, path)

	// A directory whose files overflow a single session is explained in
	// batches (one session per file group) and consolidated afterwards; a
	// file subject never batches — the file is the subject, the directory
	// is background.
	if fi.IsDir() {
		if batches := a.ensureDirBatches(dir); len(batches) > 1 {
			return aiRunBatched(ctx, client, cache, key, dirFP, path, question, history,
				content, project, related, dir, batches, onChunk)
		}
	}

	// For a file subject the directory stays background: its listing plus
	// the question-related files below. Dumping every sibling's content
	// would dwarf the file being explained.
	dirCtx := a.ensureDirCtx(dir).Text
	if !fi.IsDir() {
		dirCtx = ai.DirListing(dir)
	}

	req := ai.Request{
		Question:   question,
		History:    history,
		Path:       path,
		Content:    content,
		DirContext: dirCtx,
		Project:    project,
		Related:    related,
		Cwd:        dir,
		Memento:    ai.MementoNote(),
	}
	text, err := client.Explain(ctx, req, onChunk)
	if err != nil {
		return text, err
	}
	cache.Set(key, text)
	return text, nil
}

// aiRunBatched explains a directory whose files do not fit a single session:
// one backend call per batch of files — answers cached individually, so a
// re-run only recomputes what changed — then a consolidation call merging the
// partial answers into the final explanation. Batch progress streams through
// onChunk so the panel shows work happening; the consolidation answer is what
// gets cached and turned into a transcript entry. It runs off the UI loop, so
// it only touches its captured arguments.
func aiRunBatched(ctx context.Context, client ai.Client, cache *ai.Cache,
	key, dirFP, path, question string, history []ai.Turn,
	content, project, related, dir string,
	batches []ai.FileBatch, onChunk func(string),
) (string, error) {
	listing := ai.DirListing(dir)

	var partials strings.Builder
	for i, b := range batches {
		header := fmt.Sprintf("## Partial answer — batch %d/%d (%s)\n",
			i+1, len(batches), strings.Join(b.Names, ", "))
		bkey := ai.CacheKey(client.ID(), dirFP,
			"batch"+strconv.Itoa(i)+":"+strings.Join(b.Names, ","), question)
		ons, cached := cache.Get(bkey)
		onChunk(header)
		if cached {
			onChunk(ons + "\n\n")
		} else {
			breq := ai.Request{
				Question:   question,
				History:    history,
				Path:       path,
				DirContext: listing + "\n## File contents\n" + b.Text,
				Project:    project,
				Cwd:        dir,
			}
			var err error
			ons, err = client.Explain(ctx, breq, onChunk)
			if err != nil {
				return "", err
			}
			cache.Set(bkey, ons)
			onChunk("\n\n")
		}
		partials.WriteString(header)
		partials.WriteString(ons)
		partials.WriteString("\n\n")
	}

	// The consolidation session has its own budget: trim the partial answers
	// if the batches produced more text than a directory context would.
	parts := []byte(partials.String())
	if len(parts) > ai.MaxDirBytes {
		parts = append(parts[:ai.MaxDirBytes], "\n... (partial answers truncated)\n"...)
	}

	creq := ai.Request{
		Question:   question,
		History:    history,
		Path:       path,
		Content:    content,
		DirContext: listing,
		Project:    project,
		Related:    related,
		Partials:   strings.TrimSpace(string(parts)),
		Cwd:        dir,
		Memento:    ai.MementoNote(),
	}
	text, err := client.Explain(ctx, creq, onChunk)
	if err != nil {
		return text, err
	}
	cache.Set(key, text)
	return text, nil
}

// ensureDirCtx returns the (re)built directory context for dir, reusing the
// cached one while its fingerprint is unchanged. Called from aiRun only.
func (a *App) ensureDirCtx(dir string) *ai.DirContext {
	if a.aiDirCtx != nil && a.aiDirCtx.Dir == dir &&
		a.aiDirCtx.Fingerprint == ai.FingerprintDir(dir) {
		return a.aiDirCtx
	}
	a.aiDirCtx = ai.BuildDirContext(dir)
	return a.aiDirCtx
}

// ensureDirBatches returns the batch plan for dir, reusing the memoized one
// while its fingerprint is unchanged: navigating or re-explaining must not
// re-read the directory's files on every request. A directory that documents
// itself yields no batches — its docs, listing and the project tree carry the
// context. Called from aiRun only.
func (a *App) ensureDirBatches(dir string) []ai.FileBatch {
	fp := ai.FingerprintDir(dir)
	if a.aiBatches != nil && a.aiBatchesDir == dir && a.aiBatchesFP == fp {
		return a.aiBatches
	}
	a.aiBatchesDir = dir
	a.aiBatchesFP = fp
	if ai.DirHasDocs(dir) {
		a.aiBatches = nil
		return nil
	}
	a.aiBatches = ai.DirBatches(dir)
	return a.aiBatches
}

// aiToolName extracts the tool name from a streamed tool-status chunk of
// the form "\n> 🧠 name…\n" (see OpenAIClient.Explain).
func aiToolName(s string) (string, bool) {
	i := strings.Index(s, "🧠 ")
	if i < 0 {
		return "", false
	}
	rest := s[i+len("🧠 "):]
	if j := strings.Index(rest, "…"); j >= 0 {
		rest = rest[:j]
	}
	rest = strings.TrimSpace(rest)
	return rest, rest != ""
}

// --- AI rendering ---

// renderAIPane renders the AI panel that replaces the right pane.
func (a *App) renderAIPane(width, height int) string {
	contentWidth := max(width-2, 1)
	contentHeight := max(height, 1)

	body := make([]string, 0, contentHeight)

	title := "AI"
	if a.aiSubject != "" {
		title = "AI — " + filepath.Base(a.aiSubject)
	}
	if a.aiBusy {
		if a.aiToolLabel != "" {
			title += "  🧠 " + a.aiToolLabel
		} else {
			title += "  ⏳ thinking"
		}
	}
	body = append(body, a.styles.OverlayTitle.Render(
		ansi.Truncate(title, contentWidth, "…")))

	lines := a.aiTranscriptLines(contentWidth)
	// Drop trailing empty lines (the transcript ends with a newline) so the
	// last content line stays reachable at the bottom of the scroll range;
	// otherwise scrolling to the end shows a blank padding line.
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	a.aiLineCount = len(lines)

	bodyHeight := contentHeight - 1
	if a.aiFollow {
		// Bottom-fill the pane so the asked question and the streaming
		// answer stay in view (a window starting at the final line would
		// show one line plus empty padding).
		a.aiScroll = max(len(lines)-bodyHeight, 0)
	}
	// Cap manual scrolling at the bottom-filled position (pager behaviour):
	// the last page is full instead of one line plus empty padding, and the
	// final content line is always reachable.
	if a.aiScroll > len(lines)-bodyHeight {
		a.aiScroll = max(len(lines)-bodyHeight, 0)
	}

	end := min(a.aiScroll+bodyHeight, len(lines))
	for _, l := range lines[a.aiScroll:end] {
		// Truncate defensively: lipgloss re-wraps lines wider than the pane,
		// which would push the box taller than the screen.
		body = append(body, ansi.Truncate(l, contentWidth, "…"))
	}
	for i := end - a.aiScroll; i < bodyHeight; i++ {
		body = append(body, strings.Repeat(" ", contentWidth))
	}

	// Join without a trailing newline: a trailing "\n" would make lipgloss
	// count one extra (empty) line and grow the pane past the screen.
	return a.styles.ActivePane.Width(width).Height(height).Render(
		strings.Join(body, "\n"))
}

// aiTranscriptLines renders the Q&A transcript plus any in-flight streamed
// answer into markdown lines.
func (a *App) aiTranscriptLines(width int) []string {
	var sb strings.Builder

	for i, t := range a.aiTurns {
		if i > 0 {
			sb.WriteString("\n")
		}
		// The directory overview prompt is implicit: never render it as a
		// question the user typed.
		if t.Question != "" && t.Question != aiOverviewQuestion {
			sb.WriteString("**Q: " + t.Question + "**\n\n")
		}
		sb.WriteString(t.Answer)
		sb.WriteString("\n")
	}

	// In-flight request: show the question and a thinking placeholder
	// immediately; streamed chunks replace the placeholder as they arrive.
	if a.aiBusy {
		if a.aiQuestion != "" && a.aiQuestion != aiOverviewQuestion {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString("**Q: " + a.aiQuestion + "**\n\n")
		}
		if a.aiAnswer.Len() > 0 {
			sb.WriteString(a.aiAnswer.String())
		} else {
			sb.WriteString("⏳ thinking…")
		}
	}

	if sb.Len() == 0 {
		sb.WriteString("no explanation yet — press : to ask a question")
	}

	return renderMarkdownLines(sb.String(), width)
}
