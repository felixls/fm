package ui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/felixls/fm/internal/ai"
)

// fakeAIClient is a deterministic ai.Client for UI tests.
type fakeAIClient struct {
	mu    sync.Mutex
	calls int
	text  string
	last  ai.Request
}

func (f *fakeAIClient) ID() string { return "fake" }

func (f *fakeAIClient) Explain(_ context.Context, req ai.Request, onChunk func(string)) (string, error) {
	f.mu.Lock()
	f.calls++
	f.last = req
	f.mu.Unlock()
	for _, line := range strings.SplitAfter(f.text, "\n") {
		if line != "" {
			onChunk(line)
		}
	}
	return f.text, nil
}

func (f *fakeAIClient) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeAIClient) lastRequest() ai.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func newTestApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := New(dir, dir)
	app.width = 120
	app.height = 30
	return app, dir
}

// runBatch executes a command (possibly a tea batch) and returns the
// individual messages it produced.
func runBatch(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	m := cmd()
	if bm, ok := m.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range bm {
			if c != nil {
				out = append(out, c())
			}
		}
		return out
	}
	return []tea.Msg{m}
}

func TestAIStartExplainsAndCaches(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	fake := &fakeAIClient{text: "# a.go\n\nexplains stuff\n"}
	app.aiClient = fake
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	path := filepath.Join(dir, "a.go")
	cmd := app.aiStart(path, "")
	if cmd == nil {
		t.Fatal("aiStart returned nil")
	}

	// Drain: run the batch commands and collect the resulting messages.
	msgs := runBatch(t, cmd)
	var done aiDoneMsg
	var sawChunk bool
	for _, m := range msgs {
		switch v := m.(type) {
		case aiDoneMsg:
			done = v
		case aiChunkMsg:
			sawChunk = true
		}
	}
	if !sawChunk {
		t.Log("note: no chunk message observed (chunks may still be buffered)")
	}

	if done.err != nil {
		t.Fatalf("aiDoneMsg err: %v", done.err)
	}
	if done.text != fake.text {
		t.Errorf("done text = %q", done.text)
	}

	// Feed the done message through Update: it becomes a transcript turn.
	app.Update(done) //nolint:errcheck
	if len(app.aiTurns) != 1 || app.aiTurns[0].Answer != fake.text {
		t.Fatalf("turns = %+v", app.aiTurns)
	}
	if app.aiBusy {
		t.Error("still busy after done")
	}

	// Second explanation of the same file: cache hit, no new client call.
	cmd2 := app.aiStart(path, "")
	msgs2 := runBatch(t, cmd2)
	var done2 aiDoneMsg
	for _, m := range msgs2 {
		if v, ok := m.(aiDoneMsg); ok {
			done2 = v
		}
	}
	if done2.err != nil || done2.text != fake.text {
		t.Fatalf("cached result = %+v", done2)
	}
	if fake.callCount() != 1 {
		t.Errorf("client called %d times, want 1 (cache)", fake.callCount())
	}
}

func TestAICacheFollowsProjectRoot(t *testing.T) {
	st := t.TempDir()
	t.Setenv("XDG_STATE_HOME", st)

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "x"}
	app.aiActive = true
	app.aiCache = ai.NewCache(t.TempDir()) // pinned to some other project

	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if app.aiStart(filepath.Join(dir, "a.go"), "") == nil {
		t.Fatal("nil cmd")
	}
	if got, want := app.aiCache.Dir(),
		filepath.Join(st, "fm", strings.TrimPrefix(dir, "/"), ".fm", "ai"); got != want {
		t.Errorf("cache dir = %q, want %q", got, want)
	}

	// Moving to another project must move the cache with it.
	dir2 := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir2, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if app.aiStart(filepath.Join(dir2, "b.go"), "") == nil {
		t.Fatal("nil cmd")
	}
	if got, want := app.aiCache.Dir(),
		filepath.Join(st, "fm", strings.TrimPrefix(dir2, "/"), ".fm", "ai"); got != want {
		t.Errorf("cache dir = %q, want %q", got, want)
	}
}

func TestAIAskAppendsTurn(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	fake := &fakeAIClient{text: "answer!"}
	app.aiClient = fake
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true
	app.aiSubject = filepath.Join(dir, "a.go")
	app.aiTurns = []ai.Turn{{Answer: "initial doc"}}

	cmd := app.aiStart(app.aiSubject, "why?")
	if cmd == nil {
		t.Fatal("nil cmd")
	}
	msgs := runBatch(t, cmd)
	var done aiDoneMsg
	for _, m := range msgs {
		if v, ok := m.(aiDoneMsg); ok {
			done = v
		}
	}
	app.Update(done) //nolint:errcheck

	if len(app.aiTurns) != 2 {
		t.Fatalf("turns = %+v, want appended question turn", app.aiTurns)
	}
	if app.aiTurns[1].Question != "why?" || app.aiTurns[1].Answer != "answer!" {
		t.Errorf("turn = %+v", app.aiTurns[1])
	}
}

func TestAITranscriptLinesRender(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(t)
	app.aiTurns = []ai.Turn{
		{Answer: "# Doc\n\nbody"},
		{Question: "why?", Answer: "**because**"},
	}
	lines := app.aiTranscriptLines(60)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Doc") || !strings.Contains(joined, "Q: why?") {
		t.Errorf("transcript render = %q", joined)
	}
}

func TestAIKeyHandling(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "x"}
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true
	app.mode = modeAI
	app.aiSubject = filepath.Join(dir, "a.go")

	// ":" enters ask mode.
	m, _ := app.handleAIKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{':'}})
	if m.(*App).mode != modeAIAsk {
		t.Fatalf("mode = %v, want modeAIAsk", m.(*App).mode)
	}

	// Typing + enter submits a question.
	a := m.(*App)
	a.handleAIAskKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}) //nolint:errcheck
	if a.aiAskInput.string() != "q" {
		t.Fatalf("input = %q", a.aiAskInput.string())
	}

	// "A" exits AI mode.
	m2, _ := a.handleAIKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if m2.(*App).aiActive || m2.(*App).mode != modeBrowse {
		t.Error("A should exit AI mode")
	}
}

func TestAIScheduleExplainDebounce(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiActive = true
	app.aiSubject = filepath.Join(dir, "a.go")
	app.reloadPane(0)

	// Cursor on a.go (same as subject): nothing scheduled.
	for i, e := range app.panes[0].Entries {
		if e.Name == "a.go" {
			app.panes[0].Cursor = i
		}
	}
	app.aiScheduleExplain()
	if app.aiPending != "" {
		t.Errorf("pending = %q, want empty", app.aiPending)
	}

	// Move cursor to the ".." entry: it schedules the directory the cursor
	// is in (the current directory), not its parent and not nothing.
	app.panes[0].Cursor = 0
	app.aiScheduleExplain()
	if app.aiPending != dir {
		t.Errorf("pending = %q, want %q", app.aiPending, dir)
	}
}

func TestRenderAIPane(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(t)
	app.aiActive = true
	app.aiSubject = "/some/dir/a.go"
	app.aiTurns = []ai.Turn{{Answer: "# Doc\nhello"}}

	out := app.renderAIPane(60, 20)
	if !strings.Contains(out, "a.go") {
		t.Error("pane title missing subject")
	}
	if !strings.Contains(out, "Doc") {
		t.Error("pane content missing transcript")
	}
	if app.aiLineCount == 0 {
		t.Error("aiLineCount not set")
	}
}

func TestRenderAIPaneScrollsToWholeAnswer(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(t)
	app.aiActive = true
	app.aiSubject = "/some/dir/a.go"
	var sb strings.Builder
	for i := range 200 {
		sb.WriteString("line " + strconv.Itoa(i) + " of the answer\n")
	}
	app.aiTurns = []ai.Turn{{Answer: sb.String()}}

	out := app.renderAIPane(60, 20)
	if !strings.Contains(out, "line 0 of") {
		t.Error("first view should show the top of the answer")
	}
	if app.aiLineCount < 200 {
		t.Fatalf("aiLineCount = %d, want >= 200", app.aiLineCount)
	}
	app.handleAIKey(tea.KeyMsg{Type: tea.KeyCtrlD}) //nolint:errcheck
	app.handleAIKey(tea.KeyMsg{Type: tea.KeyCtrlD}) //nolint:errcheck
	out = app.renderAIPane(60, 20)
	if !strings.Contains(out, "line 199 of") {
		t.Error("last line not reachable by scrolling")
	}
}

func TestAIAskSpaceInput(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiActive = true
	app.aiSubject = filepath.Join(dir, "a.go")

	// bubbletea reports a lone space as KeySpace, not KeyRunes.
	app.handleAIAskKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}) //nolint:errcheck
	app.handleAIAskKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")}) //nolint:errcheck
	if got := app.aiAskInput.string(); got != " w" {
		t.Errorf("ask input = %q, want %q", got, " w")
	}
}

func TestAITabKeepsLeftFocus(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(t)
	app.aiActive = true
	app.mode = modeAI
	app.active = 1                                // stale focus on the hidden right pane
	app.handleAIKey(tea.KeyMsg{Type: tea.KeyTab}) //nolint:errcheck
	if app.active != 0 {
		t.Errorf("active = %d, want 0 (AI panel replaces right pane)", app.active)
	}
	if app.mode != modeAI {
		t.Errorf("mode = %v, want modeAI", app.mode)
	}
}

func TestAIMouseWheelScrollsPanel(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(t)
	app.aiActive = true
	app.aiScroll = 3
	app.handleMouse(tea.MouseMsg{Button: tea.MouseButtonWheelUp}) //nolint:errcheck
	if app.aiScroll != 2 {
		t.Errorf("aiScroll = %d, want 2", app.aiScroll)
	}
	app.handleMouse(tea.MouseMsg{Button: tea.MouseButtonWheelDown}) //nolint:errcheck
	if app.aiScroll != 3 {
		t.Errorf("aiScroll = %d, want 3", app.aiScroll)
	}
}

func TestAIOverDotDotExplainsCurrentDirectory(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	client := &fakeAIClient{text: "overview"}
	app.aiClient = client
	app.aiCache = ai.NewCache(t.TempDir())
	app.reloadPane(0)

	// Cursor on ".." (first entry): A must explain the current directory,
	// not its parent.
	app.panes[0].Cursor = 0
	m, cmd := app.handleAIToggle()
	app = m.(*App)
	if !app.aiActive {
		t.Fatal("AI mode not active")
	}
	want := dir
	if app.aiSubject != want {
		t.Errorf("subject = %q, want %q", app.aiSubject, want)
	}

	msgs := runBatch(t, cmd)
	var done aiDoneMsg
	for _, msg := range msgs {
		if v, ok := msg.(aiDoneMsg); ok {
			done = v
		}
	}
	app.Update(done) //nolint:errcheck

	if client.callCount() != 1 {
		t.Errorf("calls = %d, want 1", client.callCount())
	}
	if done.err != nil {
		t.Fatalf("aiDoneMsg err: %v", done.err)
	}
	if len(app.aiTurns) != 1 || app.aiTurns[0].Question != aiOverviewQuestion {
		t.Errorf("turns = %+v, want overview question", app.aiTurns)
	}
}

func TestAIAskShowsQuestionAndScrollsToIt(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "answer!"}
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true
	app.aiSubject = filepath.Join(dir, "a.go")
	app.aiTurns = []ai.Turn{{Answer: strings.Repeat("# old explanation\n\n", 40)}}

	// Ask a question: the panel must follow to the new Q + answer.
	app.aiAskInput = newTextInput("why?")
	m, cmd := app.handleAIAskKey(tea.KeyMsg{Type: tea.KeyEnter})
	app = m.(*App)
	if !app.aiFollow {
		t.Error("ask should enable follow-scroll")
	}
	for _, msg := range runBatch(t, cmd) {
		app.Update(msg) //nolint:errcheck
	}

	out := app.renderAIPane(60, 12)
	if !strings.Contains(out, "Q: why?") {
		t.Error("question not visible after ask")
	}
	if !strings.Contains(out, "answer!") {
		t.Error("answer not visible after ask")
	}

	// Manual scrolling releases the follow.
	app.handleAIKey(tea.KeyMsg{Type: tea.KeyCtrlD}) //nolint:errcheck
	if app.aiFollow {
		t.Error("manual scroll should release follow")
	}
}

func TestAIAutoExplainDoesNotFollowScroll(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "x"}
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	app.aiStart(filepath.Join(dir, "a.go"), "")
	if app.aiFollow {
		t.Error("auto-explain should not follow-scroll")
	}
	if app.aiScroll != 0 {
		t.Errorf("aiScroll = %d, want 0", app.aiScroll)
	}
}

func TestAINewDirectorySubjectClearsTranscript(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "overview!"}
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true
	// A previous subject left a transcript behind.
	app.aiSubject = filepath.Join(dir, "a.go")
	app.aiTurns = []ai.Turn{{Question: "old?", Answer: "old answer"}}

	// Moving onto a directory explains it with the overview prompt; the
	// old transcript must not survive as an appended block.
	cmd := app.aiStart(dir, "")
	if cmd == nil {
		t.Fatal("nil cmd")
	}
	for _, m := range runBatch(t, cmd) {
		app.Update(m) //nolint:errcheck
	}

	if len(app.aiTurns) != 1 || app.aiTurns[0].Question != aiOverviewQuestion {
		t.Errorf("turns = %+v, want only the fresh overview", app.aiTurns)
	}
	out := strings.Join(app.aiTranscriptLines(60), "\n")
	if strings.Contains(out, "old answer") {
		t.Error("previous transcript leaked into the directory view")
	}
}

func TestAIDirectoryOverviewHasNoQHeading(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiClient = &fakeAIClient{text: "overview!"}
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	cmd := app.aiStart(dir, "")
	if cmd == nil {
		t.Fatal("nil cmd")
	}

	// While thinking, the implicit overview prompt must not render as Q.
	busyOut := strings.Join(app.aiTranscriptLines(60), "\n")
	if strings.Contains(busyOut, "Q:") {
		t.Errorf("busy render shows a question: %q", busyOut)
	}

	for _, m := range runBatch(t, cmd) {
		app.Update(m) //nolint:errcheck
	}
	doneOut := strings.Join(app.aiTranscriptLines(60), "\n")
	if strings.Contains(doneOut, "Q:") {
		t.Errorf("done render shows a question: %q", doneOut)
	}
	if !strings.Contains(doneOut, "overview!") {
		t.Errorf("answer missing: %q", doneOut)
	}

	// An actually-asked question about the directory still shows its Q.
	app.aiAskInput = newTextInput("why?")
	m2, cmd2 := app.handleAIAskKey(tea.KeyMsg{Type: tea.KeyEnter})
	app = m2.(*App)
	for _, msg := range runBatch(t, cmd2) {
		app.Update(msg) //nolint:errcheck
	}
	askOut := strings.Join(app.aiTranscriptLines(60), "\n")
	if !strings.Contains(askOut, "Q: why?") {
		t.Errorf("asked question missing: %q", askOut)
	}
}

func TestAIFileSubjectUsesListingAsDirectoryBackground(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t) // dir already contains a.go
	if err := os.WriteFile(filepath.Join(dir, "sibling.go"),
		[]byte("package sibling\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fakeAIClient{text: "explained\n"}
	app.aiClient = fake
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	cmd := app.aiStart(filepath.Join(dir, "a.go"), "")
	if cmd == nil {
		t.Fatal("aiStart returned nil command")
	}
	for _, msg := range runBatch(t, cmd) {
		app.Update(msg) //nolint:errcheck
	}

	last := fake.lastRequest()
	if !strings.Contains(last.DirContext, "sibling.go") {
		t.Error("file subject directory background should list siblings")
	}
	if strings.Contains(last.DirContext, "## File contents") {
		t.Error("file subject should not dump sibling file contents")
	}
}

func TestAIQuestionGetsProjectAndRelatedContext(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	fake := &fakeAIClient{text: "answer!"}
	app.aiClient = fake
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	// Make the temp dir a repo containing a cache.go the question can match.
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache.go"), []byte("cache thing!"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := app.aiStart(filepath.Join(dir, "a.go"), "how does the cache work?")
	if cmd == nil {
		t.Fatal("nil cmd")
	}
	for _, m := range runBatch(t, cmd) {
		app.Update(m) //nolint:errcheck
	}

	req := fake.lastRequest()
	if !strings.Contains(req.Related, "cache.go") || !strings.Contains(req.Related, "cache thing!") {
		t.Errorf("related context missing cache.go:\n%s", req.Related)
	}
	if !strings.Contains(req.Project, "## Project layout") || !strings.Contains(req.Project, "cache.go") {
		t.Errorf("project layout missing cache.go:\n%s", req.Project)
	}
}

func TestAIBatchedConsolidation(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	// Four 40 KiB files overflow MaxBatchBytes: two batch sessions plus the
	// consolidation session.
	big := bytes.Repeat([]byte("x"), 40*1024)
	for _, name := range []string{"b.go", "c.go", "d.go", "e.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), big, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeAIClient{text: "consolidated\n"}
	app.aiClient = fake
	app.aiCache = ai.NewCache(t.TempDir())
	app.aiActive = true

	cmd := app.aiStart(dir, "")
	if cmd == nil {
		t.Fatal("aiStart returned nil")
	}
	msgs := runBatch(t, cmd)
	var done aiDoneMsg
	for _, m := range msgs {
		if v, ok := m.(aiDoneMsg); ok {
			done = v
		}
	}
	if done.err != nil {
		t.Fatalf("aiDoneMsg err: %v", done.err)
	}
	if got := fake.callCount(); got != 3 {
		t.Errorf("calls = %d, want 3 (2 batches + consolidation)", got)
	}
	last := fake.lastRequest()
	if !strings.Contains(last.Partials, "## Partial answer") {
		t.Error("consolidation request missing partial answers")
	}
	if !strings.Contains(last.Partials, "batch 1/2") || !strings.Contains(last.Partials, "batch 2/2") {
		t.Errorf("partial answers missing batch headers:\n%s", last.Partials)
	}
	if done.text != "consolidated\n" {
		t.Errorf("done text = %q, want the consolidated answer", done.text)
	}
}

func TestAIDirBatchesCached(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	big := bytes.Repeat([]byte("x"), 40*1024)
	for _, name := range []string{"b.go", "c.go", "d.go", "e.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), big, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	first := app.ensureDirBatches(dir)
	if len(first) != 2 {
		t.Fatalf("len(first) = %d, want 2", len(first))
	}
	second := app.ensureDirBatches(dir)
	if len(second) != 2 {
		t.Fatalf("len(second) = %d, want 2", len(second))
	}
	if &first[0] != &second[0] {
		t.Error("batch plan rebuilt while the fingerprint is unchanged")
	}

	if err := os.WriteFile(filepath.Join(dir, "f.go"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	third := app.ensureDirBatches(dir)
	var names []string
	for _, b := range third {
		names = append(names, b.Names...)
	}
	if !strings.Contains(strings.Join(names, ","), "f.go") {
		t.Error("changed directory should rebuild the batch plan")
	}
}

func TestAIToolName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"\n> 🧠 memory_add…\n", "memory_add", true},
		{"> 🧠 memory_search…", "memory_search", true},
		{"plain answer text", "", false},
		{"> 🧠 …", "", false},
	}
	for _, tt := range tests {
		got, ok := aiToolName(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("aiToolName(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestAIToolLabelFlashesOnDone(t *testing.T) {
	t.Parallel()

	app, dir := newTestApp(t)
	app.aiActive = true
	app.aiGen = 1
	app.aiBusy = true

	// A tool status chunk sets the label; the completion flashes it and
	// clears it.
	_, _ = app.handleAIMsg(aiChunkMsg{gen: 1, text: "\n> 🧠 memory_add…\n"})
	if app.aiToolLabel != "memory_add" {
		t.Fatalf("aiToolLabel = %q, want memory_add", app.aiToolLabel)
	}
	_, _ = app.handleAIMsg(aiDoneMsg{gen: 1, path: filepath.Join(dir, "a.go"), text: "answer"})
	if app.flash != "🧠 memory_add" {
		t.Errorf("flash = %q, want the tool confirmation", app.flash)
	}
	if app.aiToolLabel != "" {
		t.Errorf("aiToolLabel not cleared: %q", app.aiToolLabel)
	}
}
