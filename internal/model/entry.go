// Package model defines the data structures used by fm.
//
// The Entry type represents a single filesystem entry (file or directory)
// with its name, size, and modification time. ReadDir reads a directory
// and returns sorted entries.
package model

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Entry represents a single filesystem entry.
type Entry struct {
	Name      string
	IsDir     bool
	IsArchive bool
	Size      int64
	Mode      os.FileMode
	ModTime   time.Time
}

// ReadDir reads the directory at path and returns sorted entries.
// Directories are listed first (alphabetically), then files (alphabetically).
// Hidden files (dotfiles) are included.
func ReadDir(path string) ([]Entry, error) {
	dirEntries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	result := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		info, err := de.Info()
		if err != nil {
			continue
		}
		isDir := de.IsDir()

		// Follow symlinks: if a symlink points to a directory, treat it as one.
		if de.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(path, de.Name())); err == nil {
				isDir = st.IsDir()
			}
		}

		result = append(result, Entry{
			Name:      de.Name(),
			IsDir:     isDir,
			IsArchive: !isDir && IsArchiveFile(de.Name()),
			Size:      info.Size(),
			Mode:      info.Mode(),
			ModTime:   info.ModTime(),
		})
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].IsDir != result[j].IsDir {
			return result[i].IsDir
		}
		return result[i].Name < result[j].Name
	})

	return result, nil
}

// EntryInfo returns the fs.FileInfo for path, or nil on error.
func EntryInfo(path string) fs.FileInfo {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return info
}

// HumanSize converts a byte count to a human-readable string using binary units.
func HumanSize(b int64) string {
	const unit = 1024
	if b < 0 {
		return "0 B"
	}
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	suffix := "KMGTPE"
	if exp >= len(suffix) {
		exp = len(suffix) - 1
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), suffix[exp])
}

// DirSize walks path and returns the total size of all regular files.
func DirSize(path string) int64 {
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries
		}
		if !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// IsArchiveFile returns true if the given filename looks like a tar archive
// (ends with .tar, .tar.gz, or .tgz, case-insensitive).
func IsArchiveFile(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".tgz") || strings.HasSuffix(n, ".tar")
}

// DetectArchiveType returns the archive type for the file at path:
// "tar" for uncompressed tar, "tar.gz" for gzip-compressed tar, or "" if not an archive.
func DetectArchiveType(path string) (string, error) {
	// Fast path: check extension.
	if IsArchiveFile(filepath.Base(path)) {
		lower := strings.ToLower(path)
		if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
			return "tar.gz", nil
		}
		return "tar", nil
	}

	// Slow path: check magic bytes.
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Check for gzip magic bytes (0x1f 0x8b).
	var buf [2]byte
	if _, err := f.Read(buf[:]); err != nil {
		return "", nil
	}
	if buf[0] == 0x1f && buf[1] == 0x8b {
		// Could be gzip; verify it contains a tar.
		gr, err := gzip.NewReader(f)
		if err != nil {
			return "", nil
		}
		defer gr.Close()
		tr := tar.NewReader(gr)
		if _, err := tr.Next(); err == nil {
			return "tar.gz", nil
		}
		return "", nil
	}

	// Check for tar magic bytes at offset 257: "ustar" or "tar".
	if _, err := f.Seek(257, 0); err != nil {
		return "", nil
	}
	if _, err := f.Read(buf[:]); err != nil {
		return "", nil
	}
	if string(buf[:]) == "Tc" || string(buf[:]) == "us" {
		return "tar", nil
	}

	return "", nil
}

// IsBinary reads the first 8KB of path and returns true if the content
// appears to be binary (contains null bytes or invalid UTF-8).
func IsBinary(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	buf := make([]byte, 8192) //nolint:mnd // standard sniff size
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	buf = buf[:n]

	if slices.Contains(buf, 0) {
		return true, nil
	}
	return !utf8.Valid(buf), nil
}
