package ui

import (
	"os"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Standard SHA256 test vectors.
const (
	emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	abcSHA256   = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
)

func TestHashFileSHA256(t *testing.T) {
	dir := t.TempDir()

	emptyPath := dir + "/empty"
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := hashFileSHA256(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != emptySHA256 {
		t.Errorf("empty file: got %s, want %s", got, emptySHA256)
	}

	abcPath := dir + "/abc"
	if err := os.WriteFile(abcPath, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = hashFileSHA256(abcPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != abcSHA256 {
		t.Errorf("abc file: got %s, want %s", got, abcSHA256)
	}
}

func TestHashFileSHASymlink(t *testing.T) {
	dir := t.TempDir()
	target := dir + "/abc"
	if err := os.WriteFile(target, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := dir + "/link"
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	got, err := hashFileSHA256(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != abcSHA256 {
		t.Errorf("symlink: got %s, want %s (target hash)", got, abcSHA256)
	}
}

func TestHashFileSHAError(t *testing.T) {
	if _, err := hashFileSHA256(t.TempDir() + "/nonexistent"); err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestHashDirSHA256(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/sub/b.txt", []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/a.txt", []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Deterministic: the same tree hashes the same every time.
	h1, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Errorf("digest not deterministic: %q != %q", h1, h2)
	}
	if len(h1) != 64 {
		t.Errorf("digest %q is not 64 hex chars", h1)
	}

	// Content change alters the digest.
	if err := os.WriteFile(dir+"/a.txt", []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	h3, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Error("digest should change when file content changes")
	}

	// Name change alters the digest.
	if err := os.Rename(dir+"/a.txt", dir+"/a2.txt"); err != nil {
		t.Fatal(err)
	}
	h4, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h4 == h3 {
		t.Error("digest should change when a file is renamed")
	}

	// Two empty trees hash identically: the digest covers content, not location.
	e1, err := hashDirSHA256(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e2, err := hashDirSHA256(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if e1 != e2 {
		t.Errorf("empty dirs: %q != %q", e1, e2)
	}
	if e1 == h1 {
		t.Error("empty dir digest should differ from a non-empty tree")
	}
}

func TestHashDirSHA256Symlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/f", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	// Self-referential link: hashing must not follow it (no infinite loop).
	if err := os.Symlink(".", dir+"/self"); err != nil {
		t.Fatal(err)
	}

	h1, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatalf("tree with self-symlink should hash without error: %v", err)
	}
	h2, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Errorf("digest not deterministic: %q != %q", h1, h2)
	}

	// Changing the link target string alters the digest (the target's
	// content is irrelevant; only the stored target is hashed).
	if err := os.Remove(dir + "/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	h3, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Error("digest should change when a symlink target changes")
	}
}

// openInfo points the app at path as if the info overlay were open on it.
func openInfo(a *App, path string) {
	fi, err := os.Lstat(path)
	if err != nil {
		panic(err)
	}
	a.showInfo = true
	a.infoPath = path
	a.infoFi = fi
	a.infoMode = fi.Mode()
	a.infoCursor = 0
	a.infoSHA256 = ""
	a.infoSHA256Busy = false
}

func TestInfoSHA256Key(t *testing.T) {
	app := New(t.TempDir(), t.TempDir())
	path := t.TempDir() + "/abc"
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	openInfo(app, path)

	_, cmd := app.handleInfoOverlayKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if cmd == nil {
		t.Fatal("expected a cmd after pressing s")
	}
	if !app.infoSHA256Busy {
		t.Error("infoSHA256Busy should be true while hashing")
	}
	if got := app.infoSHA256Value(); got != "calculating ..." {
		t.Errorf("infoSHA256Value = %q, want %q", got, "calculating ...")
	}

	// A second press while busy must not restart the computation.
	_, cmd2 := app.handleInfoOverlayKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if cmd2 != nil {
		t.Error("expected no cmd while already hashing")
	}

	msg, ok := cmd().(sha256ResultMsg)
	if !ok {
		t.Fatalf("cmd returned %T, want sha256ResultMsg", msg)
	}
	if msg.err != nil {
		t.Fatalf("hash error: %v", msg.err)
	}
	if msg.path != path {
		t.Errorf("msg.path = %q, want %q", msg.path, path)
	}
	if msg.hash != abcSHA256 {
		t.Errorf("msg.hash = %q, want %q", msg.hash, abcSHA256)
	}

	m, _ := app.Update(msg)
	app2 := m.(*App)
	if app2.infoSHA256Busy {
		t.Error("infoSHA256Busy should be false after result")
	}
	if app2.infoSHA256 != abcSHA256 {
		t.Errorf("infoSHA256 = %q, want %q", app2.infoSHA256, abcSHA256)
	}
	if got := app2.infoSHA256Value(); got != abcSHA256 {
		t.Errorf("infoSHA256Value = %q, want %q", got, abcSHA256)
	}
}

func TestInfoSHA256Dir(t *testing.T) {
	app := New(t.TempDir(), t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a.txt", []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	openInfo(app, dir)

	_, cmd := app.handleInfoOverlayKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if cmd == nil {
		t.Fatal("expected a cmd after pressing s on a directory")
	}
	if !app.infoSHA256Busy {
		t.Error("infoSHA256Busy should be true while hashing")
	}
	if got := app.infoSHA256Value(); got != "calculating ..." {
		t.Errorf("infoSHA256Value = %q, want %q", got, "calculating ...")
	}

	msg, ok := cmd().(sha256ResultMsg)
	if !ok {
		t.Fatalf("cmd returned %T, want sha256ResultMsg", msg)
	}
	if msg.err != nil {
		t.Fatalf("hash error: %v", msg.err)
	}
	want, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if msg.hash != want {
		t.Errorf("msg.hash = %q, want tree digest %q", msg.hash, want)
	}
}

func TestInfoSHA256SymlinkToDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a.txt", []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := t.TempDir() + "/link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	got, err := hashInfoTarget(link, fi)
	if err != nil {
		t.Fatal(err)
	}
	want, err := hashDirSHA256(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("symlink-to-dir hash = %q, want target tree digest %q", got, want)
	}
}

func TestInfoSHA256RejectsSpecial(t *testing.T) {
	app := New(t.TempDir(), t.TempDir())
	fifo := t.TempDir() + "/pipe"
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	openInfo(app, fifo)

	_, cmd := app.handleInfoOverlayKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if cmd != nil {
		t.Error("expected no cmd for a special file")
	}
	if app.infoSHA256Busy {
		t.Error("infoSHA256Busy should stay false for a special file")
	}
	if !strings.Contains(app.flash, "unsupported file type") {
		t.Errorf("flash = %q, want it to mention 'unsupported file type'", app.flash)
	}
}

func TestBuildInfoContentSHA256Row(t *testing.T) {
	app := New(t.TempDir(), t.TempDir())
	path := t.TempDir() + "/abc"
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}

	openInfo(app, path)
	out := app.buildInfoContent()
	if !strings.Contains(out, "SHA256") {
		t.Error("file info should include a SHA256 row")
	}
	if !strings.Contains(out, "not computed") {
		t.Error("SHA256 row should show 'not computed' before hashing")
	}
	if !strings.Contains(out, "s=sha256") {
		t.Error("hint should mention s=sha256 for files")
	}

	app.infoSHA256 = abcSHA256
	out = app.buildInfoContent()
	if !strings.Contains(out, abcSHA256) {
		t.Error("SHA256 row should show the computed hash")
	}

	// Directories get the row too: they hash as a content tree.
	openInfo(app, t.TempDir())
	out = app.buildInfoContent()
	if !strings.Contains(out, "not computed") {
		t.Error("directory info should include a SHA256 row")
	}
	if !strings.Contains(out, "s=sha256") {
		t.Error("hint should mention s=sha256 for directories")
	}
}
