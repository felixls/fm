package model

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// newGitRepo creates a temp git repo with one committed file.
func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...) //nolint:gosec,noctx // fixed args
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-qm", "initial")
	return dir
}

func TestLoadGitInfo(t *testing.T) {
	t.Parallel()

	dir := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "u.txt"), []byte("u\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	info := LoadGitInfo(dir)
	if !info.Repo {
		t.Fatal("Repo = false, want true")
	}
	if info.Branch == "" {
		t.Error("Branch is empty")
	}
	if info.Ahead != 0 || info.Behind != 0 {
		t.Errorf("Ahead/Behind = %d/%d without an upstream, want 0/0", info.Ahead, info.Behind)
	}
	if !info.Dirty {
		t.Error("Dirty = false with a modified and an untracked file")
	}
	if !info.Changed["a.txt"] {
		t.Errorf("Changed = %v, want a.txt", info.Changed)
	}
	if !info.Untracked["sub/u.txt"] {
		t.Errorf("Untracked = %v, want sub/u.txt", info.Untracked)
	}
}

func TestLoadRepoState(t *testing.T) {
	t.Parallel()

	dir := newGitRepo(t)
	st, ok := LoadRepoState(dir)
	if !ok || st.Dirty || st.Ahead != 0 || st.Behind != 0 {
		t.Fatalf("clean repo state = %+v ok=%v, want clean and synced", st, ok)
	}

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = LoadRepoState(dir)
	if !st.Dirty {
		t.Error("Dirty = false after editing a tracked file")
	}

	// With an upstream, a local commit must be reported as ahead.
	bare := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", bare).CombinedOutput(); err != nil { //nolint:noctx // fixed args
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...) //nolint:gosec,noctx // fixed args
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("remote", "add", "origin", bare)
	run("push", "-q", "-u", "origin", "HEAD")
	run("commit", "-qam", "second")
	st, _ = LoadRepoState(dir)
	if st.Ahead != 1 {
		t.Errorf("Ahead = %d, want 1", st.Ahead)
	}

	if _, ok := LoadRepoState(t.TempDir()); ok {
		t.Error("ok = true outside a git work tree")
	}
}

func TestLoadGitInfoSubdirFrame(t *testing.T) {
	t.Parallel()

	dir := newGitRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...) //nolint:gosec,noctx // fixed args
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("add", "sub/a.txt")
	run("commit", "-qm", "sub")
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	info := LoadGitInfo(filepath.Join(dir, "sub"))
	if info.Prefix != "sub/" {
		t.Errorf("Prefix = %q, want \"sub/\"", info.Prefix)
	}
	// porcelain reports repo-root-relative paths: a subdirectory load must
	// keep them that way and expose the prefix instead.
	if !info.Changed["sub/a.txt"] {
		t.Errorf("Changed = %v, want root-relative sub/a.txt", info.Changed)
	}
}

func TestLoadGitInfoNoRepo(t *testing.T) {
	t.Parallel()

	info := LoadGitInfo(t.TempDir())
	if info.Repo {
		t.Error("Repo = true outside a git work tree")
	}
}
