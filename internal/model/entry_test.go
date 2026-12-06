package model

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestHumanSize(t *testing.T) {
	tests := []struct {
		input int64
		want  string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{1048576, "1.0 MiB"},
		{1073741824, "1.0 GiB"},
		{1099511627776, "1.0 TiB"},
		{-1, "0 B"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := HumanSize(tt.input)
			if got != tt.want {
				t.Errorf("HumanSize(%d) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestReadDir(t *testing.T) {
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("world"), 0o644)
	_ = os.Mkdir(filepath.Join(dir, "subdir"), 0o755)

	entries, err := ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir error: %v", err)
	}

	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}

	// Directories first, then files alphabetically.
	if !entries[0].IsDir {
		t.Errorf("expected first entry to be a directory, got %q", entries[0].Name)
	}
	if entries[0].Name != "subdir" {
		t.Errorf("expected subdir first, got %q", entries[0].Name)
	}
	if entries[1].Name != "a.txt" {
		t.Errorf("expected a.txt second, got %q", entries[1].Name)
	}
	if entries[2].Name != "b.txt" {
		t.Errorf("expected b.txt third, got %q", entries[2].Name)
	}
}

func TestReadDirNonexistent(t *testing.T) {
	_, err := ReadDir("/nonexistent/path/that/should/not/exist")
	if err == nil {
		t.Error("expected error for nonexistent path")
	}
}

func TestIsArchiveFile(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"archive.tar", true},
		{"archive.tar.gz", true},
		{"archive.tgz", true},
		{"ARCHIVE.TAR.GZ", true},
		{"data.tar", true},
		{"backup.tgz", true},
		{"file.txt", false},
		{"file.zip", false},
		{".tar", true},
		{"archive.tar.bak", false},
		{"tar.gz", false}, // .gz not a tar
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsArchiveFile(tt.name)
			if got != tt.want {
				t.Errorf("IsArchiveFile(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestDetectArchiveType(t *testing.T) {
	// Create a temp tar.gz file for testing.
	tmpDir := t.TempDir()

	// Create a real tar.gz file.
	tarGzPath := filepath.Join(tmpDir, "test.tar.gz")
	f, err := os.Create(tarGzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	// Add a dummy file entry.
	err = tw.WriteHeader(&tar.Header{
		Name: "dummy.txt",
		Size: int64(len("hello")),
		Mode: 0o644,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gw.Close()
	f.Close()

	// Create a real tar file (uncompressed).
	tarPath := filepath.Join(tmpDir, "test.tar")
	f2, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	tw2 := tar.NewWriter(f2)
	err = tw2.WriteHeader(&tar.Header{
		Name: "dummy2.txt",
		Size: int64(len("world")),
		Mode: 0o644,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tw2.Write([]byte("world")); err != nil {
		t.Fatal(err)
	}
	tw2.Close()
	f2.Close()

	// Create a non-archive file.
	nonArchivePath := filepath.Join(tmpDir, "notarchive.txt")
	if err := os.WriteFile(nonArchivePath, []byte("hello world"), 0o644); err != nil { //nolint:gosec // standard file perms
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{"tar.gz file", tarGzPath, "tar.gz", false},
		{"tar file", tarPath, "tar", false},
		{"non-archive", nonArchivePath, "", false},
		{"nonexistent", "/no/such/file.tar", "tar", false}, // fast path via extension, no error since we don't open
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DetectArchiveType(tt.path)
			if (err != nil) != tt.wantErr {
				t.Errorf("DetectArchiveType(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("DetectArchiveType(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestReadDirArchiveFlag(t *testing.T) {
	dir := t.TempDir()

	// Create various files.
	_ = os.WriteFile(filepath.Join(dir, "archive.tar"), []byte("data"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "archive.tar.gz"), []byte("data"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "archive.tgz"), []byte("data"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "normal.txt"), []byte("data"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "script.sh"), []byte("#!/bin/sh\necho hi"), 0o755)

	entries, err := ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir error: %v", err)
	}

	for _, e := range entries {
		switch e.Name {
		case "archive.tar", "archive.tar.gz", "archive.tgz":
			if !e.IsArchive {
				t.Errorf("expected IsArchive=true for %q", e.Name)
			}
		case "normal.txt", "script.sh":
			if e.IsArchive {
				t.Errorf("expected IsArchive=false for %q", e.Name)
			}
		}
	}
}
