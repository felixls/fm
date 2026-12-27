package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := GitRoot(deep); got != root {
		t.Errorf("GitRoot(%q) = %q, want %q", deep, got, root)
	}
	if got := GitRoot(t.TempDir()); got != "" {
		t.Errorf("GitRoot outside a repo = %q, want \"\"", got)
	}
}

func TestBuildProjectContext(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(root, ".git"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "internal", "sub"), 0o755))
	must(os.WriteFile(filepath.Join(root, "internal", "sub", "cache.go"), []byte("package sub"), 0o644))
	must(os.WriteFile(filepath.Join(root, "README.md"), []byte("# test readme"), 0o644))
	must(os.WriteFile(filepath.Join(root, "NOTES.md"), []byte("# other root doc"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	must(os.WriteFile(filepath.Join(root, "bin", "tool"), []byte("x"), 0o644))
	must(os.MkdirAll(filepath.Join(root, ".hidden"), 0o755))
	must(os.WriteFile(filepath.Join(root, ".hidden", "x.go"), []byte("y"), 0o644))

	got := BuildProjectContext(root)
	for _, want := range []string{
		"## Project layout",
		filepath.Join("internal", "sub", "cache.go"),
		"README.md",
		"# test readme",
		"NOTES.md",
		"# other root doc",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, skip := range []string{"bin/tool", ".hidden"} {
		if strings.Contains(got, skip) {
			t.Errorf("%q should be skipped:\n%s", skip, got)
		}
	}
	if BuildProjectContext("") != "" {
		t.Error("empty root should yield no context")
	}
}

func TestFindRelatedFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cachePath := filepath.Join(root, "cache.go")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(cachePath, []byte("func CacheIt()"), 0o644))
	must(os.WriteFile(filepath.Join(root, "other.go"), []byte("func Other()"), 0o644))

	got := FindRelatedFiles(root, "how does the cache work?", "")
	if !strings.Contains(got, "### cache.go") || !strings.Contains(got, "func CacheIt()") {
		t.Errorf("cache.go missing:\n%s", got)
	}
	if strings.Contains(got, "other.go") {
		t.Errorf("unrelated file included:\n%s", got)
	}

	// The subject file is already sent in full: it must not be duplicated.
	if FindRelatedFiles(root, "how does the cache work?", cachePath) != "" {
		t.Error("subject file should be excluded from related files")
	}

	// A stop-word-only question matches nothing.
	if FindRelatedFiles(root, "how does it work?", "") != "" {
		t.Error("stop-word-only question should match nothing")
	}
	if FindRelatedFiles("", "cache", "") != "" {
		t.Error("empty root should yield no related files")
	}
}
