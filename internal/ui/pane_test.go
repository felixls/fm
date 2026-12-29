package ui

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felixls/fm/internal/model"
)

func TestPaneGitDecorationAndHeader(t *testing.T) {
	t.Parallel()

	p := NewPane(t.TempDir())
	p.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "mod.go"},
		{Name: "new.go"},
		{Name: "sub", IsDir: true},
		{Name: "clean.go"},
	}
	p.git = model.GitInfo{
		Repo:      true,
		Branch:    "main",
		Changed:   map[string]bool{"mod.go": true, "sub/x.go": true},
		Untracked: map[string]bool{"new.go": true},
		Dirty:     true,
	}
	p.gitKinds = gitEntryKinds(p.git, p.Entries[1:])

	out := p.Render(DefaultStyles(), 100, 10, true)
	for _, want := range []string{"mod.go *", "new.go ?", "sub */", "main", "✎"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered pane missing %q", want)
		}
	}
	if strings.Contains(out, "clean.go *") || strings.Contains(out, "clean.go ?") {
		t.Error("clean file got a git marker")
	}

	// A clean, synced repo: the header shows the check mark and nothing in
	// the listing is marked.
	p.git = model.GitInfo{Repo: true, Branch: "main"}
	p.gitKinds = gitEntryKinds(p.git, p.Entries[1:])
	out = p.Render(DefaultStyles(), 100, 10, true)
	if !strings.Contains(out, "✓") {
		t.Error("clean header missing the ✓ mark")
	}
	if strings.Contains(out, " *") || strings.Contains(out, " ?") {
		t.Error("clean listing carries git markers")
	}
}

func TestPaneReloadProbesChildRepos(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	child := filepath.Join(parent, "repo")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", child, "init", "-q").CombinedOutput() //nolint:noctx // fixed args
	if err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.Mkdir(filepath.Join(parent, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}

	p := NewPane(parent)
	p.Reload()

	if len(p.gitChildren) != 1 {
		t.Fatalf("gitChildren = %v, want exactly the repo child", p.gitChildren)
	}
	if _, ok := p.gitChildren["repo"]; !ok {
		t.Error("repo child missing from gitChildren")
	}
	if _, ok := p.gitChildren["plain"]; ok {
		t.Error("non-repo child probed")
	}
}

func TestPaneGitChildrenDecoration(t *testing.T) {
	t.Parallel()

	p := NewPane(t.TempDir())
	p.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "dirtyproj", IsDir: true},
		{Name: "syncedproj", IsDir: true},
		{Name: "behindproj", IsDir: true},
		{Name: "plain", IsDir: true},
	}
	p.gitChildren = map[string]model.RepoState{
		"dirtyproj":  {Dirty: true},
		"syncedproj": {},
		"behindproj": {Behind: 2},
	}
	// A nested repo root must not inherit the parent repo's subtree state.
	p.git = model.GitInfo{Repo: true, Changed: map[string]bool{"plain/x.go": true}}
	p.gitKinds = gitEntryKinds(p.git, p.Entries[1:])

	out := p.Render(DefaultStyles(), 100, 10, true)
	for _, want := range []string{"dirtyproj *", "behindproj ⇅", "plain *", "syncedproj/"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered pane missing %q", want)
		}
	}
	if strings.Contains(out, "syncedproj *") || strings.Contains(out, "syncedproj ?") {
		t.Error("synced child dir got a marker")
	}
}

func TestLoadGitInfoKindsAggregatesDirs(t *testing.T) {
	t.Parallel()

	git := model.GitInfo{
		Repo:    true,
		Changed: map[string]bool{"sub/deep/x.go": true},
	}
	entries := []model.Entry{{Name: "sub", IsDir: true}, {Name: "other", IsDir: true}}
	kinds := gitEntryKinds(git, entries)
	if kinds["sub"] != 1 {
		t.Errorf("sub kind = %d, want 1 (subtree change)", kinds["sub"])
	}
	if _, ok := kinds["other"]; ok {
		t.Error("other dir should stay clean")
	}

	// Inside a subdirectory the porcelain paths stay repo-root-relative;
	// gitEntryKinds must rebuild the frame via git.Prefix.
	prefixed := model.GitInfo{
		Repo:    true,
		Prefix:  "x/",
		Changed: map[string]bool{"x/sub/deep.go": true, "x/deep.go": true},
	}
	pk := gitEntryKinds(prefixed, []model.Entry{{Name: "sub", IsDir: true}, {Name: "deep.go"}, {Name: "other.go"}})
	if pk["sub"] != 1 {
		t.Errorf("prefixed sub kind = %d, want 1", pk["sub"])
	}
	if pk["deep.go"] != 1 {
		t.Errorf("prefixed deep.go kind = %d, want 1", pk["deep.go"])
	}
	if _, ok := pk["other.go"]; ok {
		t.Error("prefixed other.go should stay clean")
	}
}

func addEntry(t *testing.T, tw *tar.Writer, name, content string) {
	t.Helper()
	addEntryWithDir(t, tw, name, content, false)
}

func addDirEntry(t *testing.T, tw *tar.Writer, name string) {
	t.Helper()
	addEntryWithDir(t, tw, name, "", true)
}

func addEntryWithDir(t *testing.T, tw *tar.Writer, name, content string, isDir bool) {
	t.Helper()
	header := &tar.Header{
		Name: name,
		Mode: 0o644,
		Size: int64(len(content)),
	}
	if isDir {
		header.Typeflag = tar.TypeDir
		header.Mode = 0o755
	} else {
		header.Size = int64(len(content))
	}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if !isDir {
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadArchiveEntries(t *testing.T) {
	// Create a temp tar.gz file.
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "test.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Add entries: a file, a directory, and another file.
	entries := []struct {
		name    string
		isDir   bool
		content string
	}{
		{"readme.txt", false, "hello world"},
		{"src", true, ""},
		{"main.go", false, "package main"},
		{"utils.go", false, "package utils"},
	}

	for _, e := range entries {
		header := &tar.Header{
			Name: e.name,
			Mode: 0o644,
		}
		if e.isDir {
			header.Typeflag = tar.TypeDir
			header.Mode = 0o755
		} else {
			header.Size = int64(len(e.content))
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if !e.isDir {
			if _, err := tw.Write([]byte(e.content)); err != nil {
				t.Fatal(err)
			}
		}
	}

	tw.Close()
	gw.Close()
	f.Close()

	// Load and verify.
	loaded, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries error: %v", err)
	}

	if len(loaded) != 4 {
		t.Fatalf("expected 4 entries, got %d", len(loaded))
	}

	// Directories should come first.
	if !loaded[0].IsDir || loaded[0].Name != "src" {
		t.Errorf("expected 'src' directory first, got %q (isDir=%v)", loaded[0].Name, loaded[0].IsDir)
	}

	// Files should be sorted alphabetically.
	fileNames := []string{loaded[1].Name, loaded[2].Name, loaded[3].Name}
	expected := []string{"main.go", "readme.txt", "utils.go"}
	for i, got := range fileNames {
		if got != expected[i] {
			t.Errorf("expected file %d to be %q, got %q", i, expected[i], got)
		}
	}
}

func TestLoadArchiveEntriesEmpty(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "empty.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	tw.Close()
	gw.Close()
	f.Close()

	loaded, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries error: %v", err)
	}

	if len(loaded) != 0 {
		t.Errorf("expected 0 entries for empty archive, got %d", len(loaded))
	}
}

func TestLoadArchiveEntriesPathTraversal(t *testing.T) {
	// Create a tar with path traversal entries.
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "traversal.tar")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)

	// Add entries with path traversal.
	addEntry(t, tw, "safe.txt", "hello")
	addEntry(t, tw, "../etc/passwd", "1234567890")
	addEntry(t, tw, "normal.txt", "world")
	tw.Close()
	f.Close()

	loaded, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries error: %v", err)
	}

	if len(loaded) != 2 {
		t.Errorf("expected 2 safe entries, got %d: %v", len(loaded), loaded)
	}
	for _, e := range loaded {
		if e.Name == "passwd" {
			t.Error("path traversal entry '../etc/passwd' should have been filtered out")
		}
	}
}

func TestLoadArchiveEntriesTarUncompressed(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "test.tar")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)

	header := &tar.Header{
		Name: "data.txt",
		Mode: 0o644,
		Size: int64(len("test data")),
	}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("test data")); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	f.Close()

	loaded, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries error: %v", err)
	}

	if len(loaded) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(loaded))
	}
	if loaded[0].Name != "data.txt" {
		t.Errorf("expected 'data.txt', got %q", loaded[0].Name)
	}
}

func TestPaneSelectedPathInArchive(t *testing.T) {
	pane := NewPane("/some/dir")
	pane.inArchive = true
	pane.archivePath = "/some/dir/archive.tar.gz"

	// Simulate entries.
	pane.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "file1.txt", IsDir: false, Size: 100},
		{Name: "subdir", IsDir: true},
	}

	pane.Cursor = 0
	if got := pane.SelectedPath(); got != "" {
		t.Errorf("cursor on '..', expected empty path for archive exit, got %q", got)
	}

	pane.Cursor = 1
	if got := pane.SelectedPath(); got != "/some/dir/archive.tar.gz/file1.txt" {
		t.Errorf("expected archive-resolved path, got %q", got)
	}
}

func TestPaneSelectedPathNotInArchive(t *testing.T) {
	pane := NewPane("/some/dir")
	pane.inArchive = false

	pane.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "file1.txt", IsDir: false, Size: 100},
	}

	pane.Cursor = 0
	if got := pane.SelectedPath(); got != "/some" {
		t.Errorf("expected parent dir, got %q", got)
	}

	pane.Cursor = 1
	if got := pane.SelectedPath(); got != "/some/dir/file1.txt" {
		t.Errorf("expected full path, got %q", got)
	}
}

func TestLoadArchiveEntriesWithPrefix(t *testing.T) {
	// Create a temp tar.gz with nested directories.
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "nested.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Add entries: readme.txt, src/, src/main.go, src/utils/, src/utils/helper.go
	addEntry(t, tw, "readme.txt", "hello world")
	addDirEntry(t, tw, "src")
	addEntry(t, tw, "src/main.go", "package main")
	addDirEntry(t, tw, "src/utils")
	addEntry(t, tw, "src/utils/helper.go", "package utils")

	tw.Close()
	gw.Close()
	f.Close()

	// Test with empty prefix (root of archive).
	rootEntries, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries(\"\") error: %v", err)
	}
	if len(rootEntries) != 2 {
		t.Fatalf("expected 2 root entries, got %d: %v", len(rootEntries), rootEntries)
	}
	// Should have: src/ (dir), readme.txt
	if !rootEntries[0].IsDir || rootEntries[0].Name != "src" {
		t.Errorf("expected 'src' dir first, got %q (isDir=%v)", rootEntries[0].Name, rootEntries[0].IsDir)
	}

	// Test with prefix "src".
	srcEntries, err := loadArchiveEntries(archivePath, "src")
	if err != nil {
		t.Fatalf("loadArchiveEntries(\"src\") error: %v", err)
	}
	if len(srcEntries) != 2 {
		t.Fatalf("expected 2 entries in src/, got %d: %v", len(srcEntries), srcEntries)
	}
	// Should have: utils/ (dir), main.go
	if !srcEntries[0].IsDir || srcEntries[0].Name != "utils" {
		t.Errorf("expected 'utils' dir first, got %q (isDir=%v)", srcEntries[0].Name, srcEntries[0].IsDir)
	}

	// Test with prefix "src/utils".
	utilsEntries, err := loadArchiveEntries(archivePath, "src/utils")
	if err != nil {
		t.Fatalf("loadArchiveEntries(\"src/utils\") error: %v", err)
	}
	if len(utilsEntries) != 1 {
		t.Fatalf("expected 1 entry in src/utils/, got %d: %v", len(utilsEntries), utilsEntries)
	}
	if utilsEntries[0].Name != "helper.go" {
		t.Errorf("expected 'helper.go', got %q", utilsEntries[0].Name)
	}
}

func TestLoadArchiveEntriesDeeplyNested(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "deep.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Create deep nesting: dir1/dir2/dir3/file.txt
	addDirEntry(t, tw, "dir1")
	addDirEntry(t, tw, "dir1/dir2")
	addDirEntry(t, tw, "dir1/dir2/dir3")
	addEntry(t, tw, "dir1/dir2/dir3/file.txt", "deep content")

	tw.Close()
	gw.Close()
	f.Close()

	// Root: dir1/
	rootEntries, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("root load error: %v", err)
	}
	if len(rootEntries) != 1 || rootEntries[0].Name != "dir1" {
		t.Fatalf("expected [dir1], got %v", rootEntries)
	}

	// dir1: dir2/
	dir1Entries, err := loadArchiveEntries(archivePath, "dir1")
	if err != nil {
		t.Fatalf("dir1 load error: %v", err)
	}
	if len(dir1Entries) != 1 || dir1Entries[0].Name != "dir2" {
		t.Fatalf("expected [dir2], got %v", dir1Entries)
	}

	// dir1/dir2: dir3/
	dir2Entries, err := loadArchiveEntries(archivePath, "dir1/dir2")
	if err != nil {
		t.Fatalf("dir2 load error: %v", err)
	}
	if len(dir2Entries) != 1 || dir2Entries[0].Name != "dir3" {
		t.Fatalf("expected [dir3], got %v", dir2Entries)
	}

	// dir1/dir2/dir3: file.txt
	dir3Entries, err := loadArchiveEntries(archivePath, "dir1/dir2/dir3")
	if err != nil {
		t.Fatalf("dir3 load error: %v", err)
	}
	if len(dir3Entries) != 1 || dir3Entries[0].Name != "file.txt" {
		t.Fatalf("expected [file.txt], got %v", dir3Entries)
	}
}

func TestLoadArchiveEntriesWithDotPrefix(t *testing.T) {
	// Create a tar with entries that have "./" prefix in their paths.
	// This simulates archives created on macOS (which use ./ prefix) or
	// Windows (which may use leading /).
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "dotprefix.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Add entries with various prefixes.
	addEntry(t, tw, "./readme.txt", "hello world")
	addDirEntry(t, tw, "./src")
	addEntry(t, tw, "./src/main.go", "package main")
	addEntry(t, tw, "./utils.go", "package utils")

	// Also add entries with leading "/" (Windows-style tar).
	addEntry(t, tw, "/another.txt", "from windows")
	addDirEntry(t, tw, "/win")
	addEntry(t, tw, "/win/app.go", "package main")

	tw.Close()
	gw.Close()
	f.Close()

	// Load and verify.
	loaded, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("loadArchiveEntries error: %v", err)
	}

	// Should have 5 entries at root: 2 dirs (src, win) + 3 files.
	// Nested files (./src/main.go, /win/app.go) correctly don't appear at root.
	if len(loaded) != 5 {
		t.Fatalf("expected 5 entries, got %d: %v", len(loaded), loaded)
	}

	// Directories should come first.
	if !loaded[0].IsDir || loaded[0].Name != "src" {
		t.Errorf("expected 'src' dir first, got %q (isDir=%v)", loaded[0].Name, loaded[0].IsDir)
	}
	if !loaded[1].IsDir || loaded[1].Name != "win" {
		t.Errorf("expected 'win' dir second, got %q (isDir=%v)", loaded[1].Name, loaded[1].IsDir)
	}

	// Files should be sorted alphabetically.
	fileNames := []string{loaded[2].Name, loaded[3].Name, loaded[4].Name}
	expectedFiles := []string{"another.txt", "readme.txt", "utils.go"}
	for i, got := range fileNames {
		if got != expectedFiles[i] {
			t.Errorf("expected file %d to be %q, got %q", i, expectedFiles[i], got)
		}
	}

	// Test prefix filtering with "./" prefixed entries.
	srcEntries, err := loadArchiveEntries(archivePath, "src")
	if err != nil {
		t.Fatalf("loadArchiveEntries(\"src\") error: %v", err)
	}
	if len(srcEntries) != 1 || srcEntries[0].Name != "main.go" {
		t.Errorf("expected [main.go] in src/, got %v", srcEntries)
	}

	// Test prefix filtering with leading "/" prefixed entries.
	winEntries, err := loadArchiveEntries(archivePath, "win")
	if err != nil {
		t.Fatalf("loadArchiveEntries(\"win\") error: %v", err)
	}
	if len(winEntries) != 1 || winEntries[0].Name != "app.go" {
		t.Errorf("expected [app.go] in win/, got %v", winEntries)
	}
}

func TestPaneSelectedPathInArchiveSubdir(t *testing.T) {
	pane := NewPane("/some/dir")
	pane.inArchive = true
	pane.archivePath = "/some/dir/archive.tar.gz"
	pane.archiveDir = "src/utils"

	pane.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "helper.go", IsDir: false, Size: 100},
	}

	// SelectedPath for ".." should be empty (exit archive)
	pane.Cursor = 0
	if got := pane.SelectedPath(); got != "" {
		t.Errorf("cursor on '..', expected empty path, got %q", got)
	}

	// SelectedPath for "helper.go" should include the archiveDir
	pane.Cursor = 1
	expected := "/some/dir/archive.tar.gz/src/utils/helper.go"
	if got := pane.SelectedPath(); got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestHandleEnterResetsArchiveDir(t *testing.T) {
	// Create a pane that is NOT in an archive but has a stale archiveDir
	// (simulating the bug where archiveDir is not reset when entering a new archive).
	pane := NewPane("/some/dir")
	pane.inArchive = false
	pane.archiveDir = "stale/path" // non-empty, should be reset
	pane.archivePath = ""
	pane.Cursor = 0

	// Set up entries with an archive entry at cursor position.
	// Entry 0 is always ".." but we're testing entering an archive entry.
	// We'll set cursor to 1 to point to the archive.
	pane.Entries = []model.Entry{
		{Name: "..", IsDir: true},
		{Name: "archive.tar.gz", IsArchive: true},
		{Name: "readme.txt", IsDir: false, Size: 100},
	}
	pane.Cursor = 1

	// Create an App with this pane as active.
	a := &App{
		panes:  [2]*Pane{pane},
		active: 0,
		width:  80,
		height: 24,
	}

	// Call handleEnter.
	_, _ = a.handleEnter()

	// Verify that archiveDir was reset to empty string.
	if pane.archiveDir != "" {
		t.Errorf("expected archiveDir to be reset to '', got %q", pane.archiveDir)
	}
	if !pane.inArchive {
		t.Error("expected inArchive to be true after entering an archive")
	}
	if pane.archivePath == "" {
		t.Error("expected archivePath to be set after entering an archive")
	}
}

func TestPaneArchiveDirNavigation(t *testing.T) {
	pane := NewPane("/some/dir")
	pane.inArchive = true
	pane.archivePath = "/some/dir/archive.tar.gz"

	// Simulate entering a subdirectory.
	if pane.archiveDir != "" {
		t.Errorf("expected empty archiveDir initially, got %q", pane.archiveDir)
	}

	// Enter "src".
	if pane.archiveDir == "" {
		pane.archiveDir = "src"
	} else {
		pane.archiveDir = filepath.Join(pane.archiveDir, "src")
	}
	if pane.archiveDir != "src" {
		t.Errorf("after entering 'src', expected 'src', got %q", pane.archiveDir)
	}

	// Enter "src/utils".
	if pane.archiveDir == "" {
		pane.archiveDir = "utils"
	} else {
		pane.archiveDir = filepath.Join(pane.archiveDir, "utils")
	}
	if pane.archiveDir != "src/utils" {
		t.Errorf("after entering 'utils', expected 'src/utils', got %q", pane.archiveDir)
	}

	// Go up one level (backspace from src/utils → src).
	parent := filepath.Dir(pane.archiveDir)
	if parent == "." {
		parent = ""
	}
	pane.archiveDir = parent
	if pane.archiveDir != "src" {
		t.Errorf("after going up, expected 'src', got %q", pane.archiveDir)
	}

	// Go up again (backspace from src → root).
	parent = filepath.Dir(pane.archiveDir)
	if parent == "." {
		parent = ""
	}
	pane.archiveDir = parent
	if pane.archiveDir != "" {
		t.Errorf("after going up to root, expected '', got %q", pane.archiveDir)
	}

	// Go up from root (backspace exits archive).
	pane.inArchive = false
	pane.archivePath = ""
	pane.archiveDir = ""
	parentDir := filepath.Dir(pane.Path)
	pane.Path = parentDir
	if pane.inArchive {
		t.Error("expected inArchive to be false after exiting")
	}
}

// TestLoadArchiveEntriesWithTrailingSlashes verifies that directories with
// trailing slashes (as real tar archives store them) are correctly filtered.
func TestLoadArchiveEntriesWithTrailingSlashes(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "realistic.tar.gz")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Create entries WITH trailing slashes (how real tar archives store dirs).
	// This mimics `tar -cvf` output like: internal/ops/manager.go
	addEntryWithDir(t, tw, "internal/", "", true)     // dir with trailing /
	addEntryWithDir(t, tw, "internal/ops/", "", true) // subdir with trailing /
	addEntry(t, tw, "internal/ops/manager.go", "pkg")
	addEntryWithDir(t, tw, "internal/ui/", "", true) // subdir with trailing /
	addEntry(t, tw, "internal/ui/app.go", "pkg")
	addEntry(t, tw, "README.md", "readme")

	tw.Close()
	gw.Close()
	f.Close()

	// Root level: should show internal/ (dir) and README.md (file)
	rootEntries, err := loadArchiveEntries(archivePath, "")
	if err != nil {
		t.Fatalf("root load error: %v", err)
	}
	if len(rootEntries) != 2 {
		t.Fatalf("expected 2 root entries, got %d: %v", len(rootEntries), rootEntries)
	}
	if !rootEntries[0].IsDir || rootEntries[0].Name != "internal" {
		t.Errorf("expected 'internal' dir first, got %q (isDir=%v)", rootEntries[0].Name, rootEntries[0].IsDir)
	}
	if rootEntries[1].Name != "README.md" {
		t.Errorf("expected README.md, got %q", rootEntries[1].Name)
	}

	// Inside internal/: should show ops/ (dir) and ui/ (dir)
	internalEntries, err := loadArchiveEntries(archivePath, "internal")
	if err != nil {
		t.Fatalf("internal load error: %v", err)
	}
	if len(internalEntries) != 2 {
		t.Fatalf("expected 2 entries in internal/, got %d: %v", len(internalEntries), internalEntries)
	}
	if !internalEntries[0].IsDir || internalEntries[0].Name != "ops" {
		t.Errorf("expected 'ops' dir first, got %q (isDir=%v)", internalEntries[0].Name, internalEntries[0].IsDir)
	}
	if !internalEntries[1].IsDir || internalEntries[1].Name != "ui" {
		t.Errorf("expected 'ui' dir, got %q (isDir=%v)", internalEntries[1].Name, internalEntries[1].IsDir)
	}

	// Inside internal/ops/: should show manager.go (file)
	opsEntries, err := loadArchiveEntries(archivePath, "internal/ops")
	if err != nil {
		t.Fatalf("internal/ops load error: %v", err)
	}
	if len(opsEntries) != 1 {
		t.Fatalf("expected 1 entry in internal/ops/, got %d: %v", len(opsEntries), opsEntries)
	}
	if opsEntries[0].Name != "manager.go" {
		t.Errorf("expected 'manager.go', got %q", opsEntries[0].Name)
	}
}
