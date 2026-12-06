package ops

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCopy(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	_ = os.WriteFile(filepath.Join(srcDir, "file.txt"), []byte("hello world"), 0o644)

	mgr := NewManager()
	op := mgr.Copy(filepath.Join(srcDir, "file.txt"), dstDir)

	waitForOp(t, mgr, op.ID)

	if op.Status != StatusDone {
		t.Fatalf("expected StatusDone, got %d (err: %s)", op.Status, op.Err)
	}

	data, err := os.ReadFile(filepath.Join(dstDir, "file.txt"))
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("expected 'hello world', got %q", string(data))
	}

	// Source should still exist for copy.
	if _, err := os.Stat(filepath.Join(srcDir, "file.txt")); err != nil {
		t.Error("source file should still exist after copy")
	}
}

func TestMoveSameFilesystem(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	_ = os.WriteFile(filepath.Join(srcDir, "move.txt"), []byte("move me"), 0o644)

	mgr := NewManager()
	op := mgr.Move(filepath.Join(srcDir, "move.txt"), dstDir)

	waitForOp(t, mgr, op.ID)

	if op.Status != StatusDone {
		t.Fatalf("expected StatusDone, got %d (err: %s)", op.Status, op.Err)
	}

	// Source should be gone.
	if _, err := os.Stat(filepath.Join(srcDir, "move.txt")); !os.IsNotExist(err) {
		t.Error("source file should not exist after move")
	}

	data, err := os.ReadFile(filepath.Join(dstDir, "move.txt"))
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(data) != "move me" {
		t.Errorf("expected 'move me', got %q", string(data))
	}
}

func TestCopyDirectory(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	_ = os.Mkdir(filepath.Join(srcDir, "subdir"), 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "subdir", "a.txt"), []byte("aaa"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "subdir", "b.txt"), []byte("bbb"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "root.txt"), []byte("root"), 0o644)

	mgr := NewManager()
	op := mgr.Copy(srcDir, dstDir)

	waitForOp(t, mgr, op.ID)

	if op.Status != StatusDone {
		t.Fatalf("expected StatusDone, got %d (err: %s)", op.Status, op.Err)
	}

	// Copy of srcDir lands at dstDir/<basename(srcDir)>/...
	copiedRoot := filepath.Join(dstDir, filepath.Base(srcDir))

	for _, rel := range []string{"subdir/a.txt", "subdir/b.txt", "root.txt"} {
		if _, err := os.Stat(filepath.Join(copiedRoot, rel)); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}
}

func TestCopyPreservesSymlinks(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	_ = os.WriteFile(filepath.Join(srcDir, "target.txt"), []byte("data"), 0o644)
	_ = os.Symlink("target.txt", filepath.Join(srcDir, "link.txt"))
	_ = os.Symlink("nonexistent", filepath.Join(srcDir, "broken.txt")) // broken symlink

	mgr := NewManager()
	op := mgr.Copy(srcDir, dstDir)

	waitForOp(t, mgr, op.ID)

	if op.Status != StatusDone {
		t.Fatalf("expected StatusDone, got %d (err: %s)", op.Status, op.Err)
	}

	copiedRoot := filepath.Join(dstDir, filepath.Base(srcDir))

	for _, name := range []string{"link.txt", "broken.txt"} {
		got, err := os.Readlink(filepath.Join(copiedRoot, name))
		if err != nil {
			t.Fatalf("%s: expected symlink: %v", name, err)
		}
		want := "target.txt"
		if name == "broken.txt" {
			want = "nonexistent"
		}
		if got != want {
			t.Errorf("%s: expected target %q, got %q", name, want, got)
		}
	}

	// The link must not have been dereferenced into a regular file copy.
	if info, err := os.Lstat(filepath.Join(copiedRoot, "link.txt")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("link.txt should be a symlink, not a regular file")
	}
}

func TestCopyPreservesMode(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// Restrictive umask: creation-time modes would be masked to 0600/0700,
	// so the copy must be fixed up with an explicit Chmod.
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	secret := filepath.Join(srcDir, "secret.txt")
	_ = os.WriteFile(secret, []byte("s"), 0o600)
	if err := os.Chmod(secret, 0o640); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager()
	op := mgr.Copy(srcDir, dstDir)

	waitForOp(t, mgr, op.ID)

	if op.Status != StatusDone {
		t.Fatalf("expected StatusDone, got %d (err: %s)", op.Status, op.Err)
	}

	info, err := os.Stat(filepath.Join(dstDir, filepath.Base(srcDir), "secret.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("expected mode 0640, got %o", info.Mode().Perm())
	}
}

func TestUniquePath(t *testing.T) {
	dir := t.TempDir()

	// No collision → same path.
	p1 := filepath.Join(dir, "file.txt")
	_ = os.WriteFile(p1, []byte("x"), 0o644)

	// Collision → auto-rename.
	result := uniquePath(p1)
	expected := filepath.Join(dir, "file (1).txt")
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}

	// Create the (1) file too, next should be (2).
	_ = os.WriteFile(expected, []byte("x"), 0o644)
	result2 := uniquePath(p1)
	expected2 := filepath.Join(dir, "file (2).txt")
	if result2 != expected2 {
		t.Errorf("expected %q, got %q", expected2, result2)
	}
}

func TestActiveCount(t *testing.T) {
	mgr := NewManager()
	if mgr.ActiveCount() != 0 {
		t.Error("expected 0 active ops initially")
	}
}

// waitForOp blocks until the operation with the given ID completes or times out.
func waitForOp(t *testing.T, mgr *Manager, opID int) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatal("timed out waiting for operation")
		case id := <-mgr.Done():
			if id == opID {
				return
			}
		case <-time.After(10 * time.Millisecond):
			op := mgr.GetOp(opID)
			if op != nil && op.Status != StatusRunning {
				return
			}
		}
	}
}
