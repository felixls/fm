package ai

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheKeyStable(t *testing.T) {
	t.Parallel()

	ab := CacheKey("a", "b")
	if ab != CacheKey("a", "b") {
		t.Error("same parts produced different keys")
	}
	if ab == CacheKey("ab") {
		t.Error("part boundary collision")
	}
	if CacheKey("a", "bc") == CacheKey("ab", "c") {
		t.Error("part shift collision")
	}
}

func TestCacheMemoryAndDisk(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	c := NewCache(dir)

	if _, ok := c.Get("k1"); ok {
		t.Error("unexpected hit on empty cache")
	}
	c.Set("k1", "value1")

	if v, ok := c.Get("k1"); !ok || v != "value1" {
		t.Errorf("Get = %q, %v", v, ok)
	}

	// Disk persistence: a fresh in-memory cache sees the same value.
	c2 := NewCache(dir)
	if v, ok := c2.Get("k1"); !ok || v != "value1" {
		t.Errorf("disk Get = %q, %v", v, ok)
	}

	// Files land as <key>.md inside the cache dir.
	if _, err := os.Stat(filepath.Join(dir, "k1.md")); err != nil {
		t.Errorf("expected cache file: %v", err)
	}
}

func TestCacheCorruptFileTolerated(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "k2.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewCache(dir)
	if v, ok := c.Get("k2"); !ok || v != "x" {
		t.Errorf("Get = %q, %v", v, ok)
	}
	// Missing file is a miss, not an error.
	if _, ok := c.Get("nope"); ok {
		t.Error("unexpected hit for missing file")
	}
}

func TestFingerprintDirIgnoresNameOnlyEntries(t *testing.T) {
	t.Parallel()

	// A huge log grows constantly but never reaches the context (over
	// MaxFileBytes it is listed by name only), so it must not churn the
	// fingerprint — and with it the cache key — on every append.
	dir := t.TempDir()
	huge := filepath.Join(dir, "huge.log")
	if err := os.WriteFile(huge, bytes.Repeat([]byte("x"), MaxFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	small := filepath.Join(dir, "small.txt")
	if err := os.WriteFile(small, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := FingerprintDir(dir)
	if err := os.WriteFile(huge, bytes.Repeat([]byte("x"), 2*MaxFileBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := FingerprintDir(dir); got != before {
		t.Error("name-only entries must not change the fingerprint")
	}
	if err := os.WriteFile(small, []byte("ab"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := FingerprintDir(dir); got == before {
		t.Error("context-relevant changes must change the fingerprint")
	}
	// A SQLite-style binary file churns on every write but never reaches the
	// context: its changes must leave the fingerprint alone.
	bin := filepath.Join(dir, "data.db")
	if err := os.WriteFile(bin, []byte{0, 1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	withBin := FingerprintDir(dir)
	if err := os.WriteFile(bin, []byte{0, 9, 9, 9, 9}, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := FingerprintDir(dir); got != withBin {
		t.Error("binary entries must not change the fingerprint")
	}
}

func TestCacheDirForGitRoot(t *testing.T) {
	st := t.TempDir()
	t.Setenv("XDG_STATE_HOME", st)

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got := CacheDirFor(deep)
	want := filepath.Join(st, "fm", strings.TrimPrefix(root, "/"), ".fm", "ai")
	if got != want {
		t.Errorf("CacheDirFor = %q, want %q", got, want)
	}

	// Cache files land inside the mirrored state tree, never inside the
	// project.
	c := NewCache(got)
	c.Set("k", "v")
	if _, err := os.Stat(filepath.Join(got, "k.md")); err != nil {
		t.Errorf("cache file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".fm")); !os.IsNotExist(err) {
		t.Errorf("unexpected .fm inside project: %v", err)
	}
}

func TestCacheDirForNoGit(t *testing.T) {
	st := t.TempDir()
	t.Setenv("XDG_STATE_HOME", st)

	dir := t.TempDir()
	got := CacheDirFor(dir)
	want := filepath.Join(st, "fm", strings.TrimPrefix(dir, "/"), ".fm", "ai")
	if got != want {
		t.Errorf("CacheDirFor = %q, want %q", got, want)
	}
}

func TestCacheMigrateFrom(t *testing.T) {
	t.Parallel()

	legacy := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacy, "k1.md"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "skip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewCache(t.TempDir())

	c.MigrateFrom(legacy)

	if v, ok := c.Get("k1"); !ok || v != "old" {
		t.Errorf("Get = %q, %v", v, ok)
	}
	fresh := NewCache(c.Dir())
	if v, ok := fresh.Get("k1"); !ok || v != "old" {
		t.Errorf("migrated disk Get = %q, %v", v, ok)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy dir not removed: %v", err)
	}
	// A second run over a gone legacy dir is a no-op.
	c.MigrateFrom(legacy)
}

func TestFingerprintDirChanges(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f1, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	before := FingerprintDir(dir)

	f2 := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(f2, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	after := FingerprintDir(dir)

	if before == after {
		t.Error("fingerprint did not change after adding a file")
	}

	// Hidden files must not affect the fingerprint.
	h := filepath.Join(dir, ".hidden")
	if err := os.WriteFile(h, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if FingerprintDir(dir) != after {
		t.Error("hidden file changed the fingerprint")
	}
}

func TestBuildDirContext(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "img.png"), []byte{0, 1, 2, 0}, 0o600); err != nil {
		t.Fatal(err)
	}

	dc := BuildDirContext(dir)
	if dc.Dir != dir {
		t.Errorf("Dir = %q", dc.Dir)
	}
	if dc.Fingerprint == "" {
		t.Error("empty fingerprint")
	}
	for _, want := range []string{"Directory listing", "main.go", "package main", "img.png"} {
		if !strings.Contains(dc.Text, want) {
			t.Errorf("context missing %q", want)
		}
	}
	// Binary file must be listed but not dumped.
	if strings.Contains(dc.Text, "img.png\n```") {
		t.Error("binary content included")
	}
}

func TestBuildDirContextSkipsHugeFileContents(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "huge.log"), bytes.Repeat([]byte("x"), MaxFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("hello context"), 0o644); err != nil {
		t.Fatal(err)
	}

	dc := BuildDirContext(dir)
	if !strings.Contains(dc.Text, "huge.log") {
		t.Error("huge file missing from the listing")
	}
	if strings.Contains(dc.Text, "### huge.log") {
		t.Error("huge file content should be omitted")
	}
	if !strings.Contains(dc.Text, "hello context") {
		t.Error("small file content missing")
	}
	if !strings.Contains(dc.Text, "content omitted") {
		t.Error("missing note about omitted huge files")
	}
}

func TestBuildDirContextDocGate(t *testing.T) {
	t.Parallel()

	// A documented directory skips the file dump: its docs describe it.
	docDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docDir, "README.md"), []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "code.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dc := BuildDirContext(docDir)
	if strings.Contains(dc.Text, "## File contents") {
		t.Error("documented directory should not dump file contents")
	}
	if !strings.Contains(dc.Text, "code.go") {
		t.Error("documented directory listing should still name the files")
	}
	if !DirHasDocs(docDir) {
		t.Error("DirHasDocs should see the README")
	}

	// An undocumented directory gets its contents.
	rawDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "code.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dc2 := BuildDirContext(rawDir)
	if !strings.Contains(dc2.Text, "package b") {
		t.Error("undocumented directory should include file contents")
	}
	if DirHasDocs(rawDir) {
		t.Error("DirHasDocs should not see docs")
	}
}

func TestBuildDirContextListingCap(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for i := range MaxListingEntries + 100 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d.go", i)),
			[]byte("package a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dc := BuildDirContext(dir)
	if !strings.Contains(dc.Text, "more entries omitted") {
		t.Error("missing omitted-entries note")
	}
	if !strings.Contains(dc.Text, "f0499.go  file") {
		t.Error("listing should keep the first MaxListingEntries entries")
	}
	if strings.Contains(dc.Text, "f0599.go  file") {
		t.Error("listing should cap at MaxListingEntries")
	}
}

func TestDirBatches(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Four 40 KiB files plus a tiny one overflow MaxBatchBytes (128 KiB):
	// the first three fit one batch, the rest start a second.
	big := bytes.Repeat([]byte("x"), 40*1024)
	for _, name := range []string{"b.go", "c.go", "d.go", "e.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), big, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.log"), bytes.Repeat([]byte("x"), MaxFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// A subdirectory holds a file: batches must skip it (the tree carries it).
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "f.go"), big, 0o600); err != nil {
		t.Fatal(err)
	}

	batches := DirBatches(dir)
	if len(batches) != 2 {
		t.Fatalf("len(batches) = %d, want 2", len(batches))
	}
	var names []string
	for i, b := range batches {
		if len(b.Text) > MaxBatchBytes {
			t.Errorf("batch %d over budget: %d bytes", i, len(b.Text))
		}
		if len(b.Names) == 0 {
			t.Errorf("batch %d has no names", i)
		}
		names = append(names, b.Names...)
	}
	// huge.log stays out: over MaxFileBytes, name-only in listings.
	// Subdirectories are NOT walked: the tree carries the map, batches only
	// cover the current directory's own files.
	if strings.Contains(strings.Join(names, ","), "sub/") {
		t.Error("sub-directory files should not be batched")
	}
	want := "b.go,c.go,d.go,e.go"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("batch names = %q, want %q", got, want)
	}

	listing := DirListing(dir)
	if !strings.Contains(listing, "huge.log") {
		t.Error("listing missing the huge file")
	}
	if strings.Contains(listing, "```") {
		t.Error("listing should carry no file contents")
	}
}
