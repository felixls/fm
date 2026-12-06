// Package ops provides concurrent file copy and move operations with
// progress tracking. Each operation runs in its own goroutine and
// reports progress via atomic counters that the UI can poll.
package ops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var errNotFoundInArchive = errors.New("file not found in archive")

// OpType distinguishes copy from move operations.
type OpType int

const (
	// OpCopy copies files without removing the source.
	OpCopy OpType = iota
	// OpMove moves files, removing the source on success.
	OpMove
	// OpTar archives files or directories into a .tar.gz.
	OpTar
)

func (t OpType) String() string {
	switch t {
	case OpMove:
		return "move"
	case OpTar:
		return "tar"
	}
	return "copy"
}

// OpStatus represents the lifecycle state of an operation.
type OpStatus int

const (
	// StatusRunning means the operation is in progress.
	StatusRunning OpStatus = iota
	// StatusDone means the operation completed successfully.
	StatusDone
	// StatusError means the operation failed.
	StatusError
	// StatusCancelled means the operation was cancelled by the user.
	StatusCancelled
)

// Operation tracks a single copy or move operation.
type Operation struct {
	ID         int
	Type       OpType
	SrcName    string
	DstName    string
	SrcPath    string
	DstPath    string
	Status     OpStatus
	TotalBytes int64
	TotalFiles int
	Err        string
	StartTime  time.Time
	EndTime    time.Time

	cancel context.CancelFunc

	doneBytes atomic.Int64
	doneFiles atomic.Int64
}

// DoneBytes returns the number of bytes copied so far.
func (o *Operation) DoneBytes() int64 { return o.doneBytes.Load() }

// DoneFiles returns the number of files copied so far.
func (o *Operation) DoneFiles() int { return int(o.doneFiles.Load()) }

// Ratio returns the completion ratio between 0 and 1.
func (o *Operation) Ratio() float64 {
	if o.TotalBytes > 0 {
		return float64(o.DoneBytes()) / float64(o.TotalBytes)
	}
	if o.TotalFiles > 0 {
		return float64(o.DoneFiles()) / float64(o.TotalFiles)
	}
	return 0
}

// Manager coordinates concurrent file operations and tracks progress.
type Manager struct {
	mu     sync.Mutex
	ops    []*Operation
	nextID int
	done   chan int
}

// NewManager creates a new operation manager.
func NewManager() *Manager {
	return &Manager{
		ops:  make([]*Operation, 0),
		done: make(chan int, 256),
	}
}

// Done returns a channel that receives operation IDs when they finish.
func (m *Manager) Done() <-chan int { return m.done }

// Copy starts a concurrent copy operation from srcPath into dstDir.
// The destination filename is auto-renamed if a collision occurs.
// Returns the operation for tracking.
func (m *Manager) Copy(srcPath, dstDir string) *Operation {
	return m.start(OpCopy, srcPath, dstDir)
}

// Move starts a concurrent move operation from srcPath into dstDir.
// The destination filename is auto-renamed if a collision occurs.
// Returns the operation for tracking.
func (m *Manager) Move(srcPath, dstDir string) *Operation {
	return m.start(OpMove, srcPath, dstDir)
}

// ExtractFromArchive extracts a single file from an archive to dstDir.
// The internalPath is the full path inside the archive (e.g. "src/main.go").
// The destination filename is auto-renamed if a collision occurs.
// Returns the operation for tracking.
func (m *Manager) ExtractFromArchive(archivePath, internalPath, dstDir string) *Operation {
	var total int64

	f, err := os.Open(archivePath)
	if err == nil {
		var reader io.ReadCloser = f

		lower := strings.ToLower(archivePath)
		if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
			gr, err := gzip.NewReader(f)
			if err == nil {
				reader = gr
				defer gr.Close()
			}
		}

		tr := tar.NewReader(reader)
		for {
			header, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				break
			}

			// Normalize the path
			name := header.Name
			for strings.HasPrefix(name, "./") {
				name = name[2:]
			}
			for strings.HasPrefix(name, "/") {
				name = name[1:]
			}

			if name == internalPath && header.Typeflag == tar.TypeReg {
				total = header.Size
				break
			}
		}
		f.Close()
	}

	outputName := filepath.Base(internalPath)
	outputPath := uniquePath(filepath.Join(dstDir, outputName))

	m.mu.Lock()
	m.nextID++
	ctx, cancel := context.WithCancel(context.Background())
	op := &Operation{
		ID:         m.nextID,
		Type:       OpCopy,
		SrcName:    outputName,
		DstName:    outputName,
		SrcPath:    filepath.Join(archivePath, internalPath),
		DstPath:    outputPath,
		Status:     StatusRunning,
		TotalBytes: total,
		StartTime:  time.Now(),
		cancel:     cancel,
	}
	m.ops = append(m.ops, op)
	m.mu.Unlock()

	go m.runExtract(ctx, op, archivePath, internalPath, dstDir)

	return op
}

// Tar starts a concurrent tar operation that archives srcNames from
// parentDir into a .tar.gz alongside them. The output filename is
// auto-renamed if a collision occurs. Returns the operation for tracking.
func (m *Manager) Tar(srcNames []string, parentDir string) *Operation {
	var total int64
	for _, name := range srcNames {
		total += dirSize(filepath.Join(parentDir, name))
	}

	var outputName string
	if len(srcNames) == 1 {
		outputName = srcNames[0] + ".tar.gz"
	} else {
		outputName = filepath.Base(parentDir) + ".tar.gz"
	}
	outputPath := uniquePath(filepath.Join(parentDir, outputName))
	outputName = filepath.Base(outputPath)

	m.mu.Lock()
	m.nextID++
	ctx, cancel := context.WithCancel(context.Background())
	op := &Operation{
		ID:         m.nextID,
		Type:       OpTar,
		SrcName:    outputName,
		DstName:    outputName,
		DstPath:    outputPath,
		Status:     StatusRunning,
		TotalBytes: total,
		StartTime:  time.Now(),
		cancel:     cancel,
	}
	m.ops = append(m.ops, op)
	m.mu.Unlock()

	go m.runTar(ctx, op, srcNames, parentDir)

	return op
}

func (m *Manager) start(typ OpType, srcPath, dstDir string) *Operation {
	srcName := filepath.Base(srcPath)
	dstPath := uniquePath(filepath.Join(dstDir, srcName))
	dstName := filepath.Base(dstPath)

	m.mu.Lock()
	m.nextID++
	ctx, cancel := context.WithCancel(context.Background())
	op := &Operation{
		ID:        m.nextID,
		Type:      typ,
		SrcName:   srcName,
		DstName:   dstName,
		SrcPath:   srcPath,
		DstPath:   dstPath,
		Status:    StatusRunning,
		StartTime: time.Now(),
		cancel:    cancel,
	}
	m.ops = append(m.ops, op)
	m.mu.Unlock()

	go m.run(ctx, op)

	return op
}

// run executes the operation in a background goroutine.
func (m *Manager) run(ctx context.Context, op *Operation) {
	info, err := os.Stat(op.SrcPath)
	if err != nil {
		op.fail(err)
		m.signalDone(op.ID)
		return
	}

	// For move, try instant rename first (works within the same filesystem).
	if op.Type == OpMove {
		if err := os.Rename(op.SrcPath, op.DstPath); err == nil {
			op.TotalBytes = info.Size()
			op.doneBytes.Store(info.Size())
			op.TotalFiles = 1
			op.doneFiles.Store(1)
			op.complete()
			m.signalDone(op.ID)
			return
		}
		// Fall through to copy + delete for cross-device moves.
	}

	// Phase 1: count total size and files.
	totalBytes, totalFiles := countPath(op.SrcPath)
	op.TotalBytes = totalBytes
	op.TotalFiles = totalFiles

	// Phase 2: copy the tree.
	var copiedBytes int64
	var copiedFiles int

	err = copyTree(ctx, op.SrcPath, op.DstPath,
		func(n int64) {
			copiedBytes += n
			op.doneBytes.Store(copiedBytes)
		},
		func() {
			copiedFiles++
			op.doneFiles.Store(int64(copiedFiles))
		},
	)

	switch {
	case ctx.Err() != nil:
		_ = os.RemoveAll(op.DstPath)
		op.cancelled()
	case err != nil:
		op.fail(err)
	default:
		if op.Type == OpMove {
			_ = os.RemoveAll(op.SrcPath)
		}
		op.complete()
	}
	m.signalDone(op.ID)
}

func (o *Operation) complete() {
	o.Status = StatusDone
	o.EndTime = time.Now()
}

func (o *Operation) fail(err error) {
	o.Status = StatusError
	o.Err = err.Error()
	o.EndTime = time.Now()
}

func (o *Operation) cancelled() {
	o.Status = StatusCancelled
	o.Err = "cancelled by user"
	o.EndTime = time.Now()
}

func (m *Manager) signalDone(id int) {
	select {
	case m.done <- id:
	default:
	}
}

// Operations returns a snapshot of all operations.
func (m *Manager) Operations() []*Operation {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]*Operation, len(m.ops))
	copy(result, m.ops)
	return result
}

// GetOp returns the operation with the given ID, or nil.
func (m *Manager) GetOp(id int) *Operation {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, op := range m.ops {
		if op.ID == id {
			return op
		}
	}
	return nil
}

// ActiveCount returns the number of currently running operations.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, op := range m.ops {
		if op.Status == StatusRunning {
			count++
		}
	}
	return count
}

// Cancel cancels the running operation with the given ID. Returns false if
// the operation doesn't exist or is already finished.
func (m *Manager) Cancel(id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, op := range m.ops {
		if op.ID == id && op.Status == StatusRunning {
			op.cancel()
			return true
		}
	}
	return false
}

// ClearFinished removes completed and errored operations from the list.
func (m *Manager) ClearFinished() {
	m.mu.Lock()
	defer m.mu.Unlock()
	filtered := m.ops[:0]
	for _, op := range m.ops {
		if op.Status == StatusRunning {
			filtered = append(filtered, op)
		}
	}
	m.ops = filtered
}

// countPath walks path and returns the total size of all files and the
// total number of filesystem entries (files + directories, excluding root).
func countPath(path string) (int64, int) {
	var totalBytes int64
	var totalEntries int
	_ = filepath.Walk(path, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries and continue walking
		}
		if p == path {
			return nil
		}
		if !info.IsDir() {
			totalBytes += info.Size()
		}
		totalEntries++
		return nil
	})
	return totalBytes, max(totalEntries, 1)
}

// copyTree recursively copies src to dst, preserving symlinks, exact file
// modes, and ownership (when running as root). It invokes onBytes for each
// chunk written and onFile for each file completed. It respects ctx
// cancellation.
func copyTree(ctx context.Context, src, dst string, onBytes func(int64), onFile func()) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		onFile()
		return nil
	}

	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode()); err != nil {
			return err
		}
		if err := preserveAttrs(dst, info); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := copyTree(ctx,
				filepath.Join(src, entry.Name()),
				filepath.Join(dst, entry.Name()),
				onBytes, onFile,
			); err != nil {
				return err
			}
		}
		onFile()
		return nil
	}

	return copyFile(ctx, src, dst, info, onBytes, onFile)
}

// preserveAttrs applies the source file's ownership and exact mode to dst.
// Chown is only attempted when running as root and is best-effort; Chmod is
// done after Chown because chown clears setuid/setgid bits on regular files.
func preserveAttrs(dst string, info os.FileInfo) error {
	if os.Geteuid() == 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			_ = os.Chown(dst, int(stat.Uid), int(stat.Gid)) //nolint:errcheck // best-effort ownership
		}
	}
	return os.Chmod(dst, info.Mode())
}

// copyFile copies a single file, invoking onBytes for each chunk written
// and onFile when the file is complete. It respects ctx cancellation.
func copyFile(ctx context.Context, src, dst string, info os.FileInfo, onBytes func(int64), onFile func()) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer dstFile.Close()

	if err := preserveAttrs(dst, info); err != nil {
		return err
	}

	buf := make([]byte, 64*1024) //nolint:mnd // standard copy buffer
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := srcFile.Read(buf)
		if n > 0 {
			if _, writeErr := dstFile.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			onBytes(int64(n))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}

	onFile()
	return nil
}

// uniquePath returns path if no file exists there, otherwise appends
// " (1)", " (2)", etc. before the extension until a free name is found.
func uniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	dir := filepath.Dir(path)
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	base := name[:len(name)-len(ext)]

	for i := 1; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// dirSize returns the total size of all regular files under path.
func dirSize(path string) int64 {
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

// runExtract extracts a single file from an archive to dstDir.
// Progress is tracked via op's done-bytes counter.
// Respects ctx cancellation.
func (m *Manager) runExtract(ctx context.Context, op *Operation, archivePath, internalPath, dstDir string) {
	f, err := os.Open(archivePath)
	if err != nil {
		op.fail(err)
		m.signalDone(op.ID)
		return
	}
	defer f.Close()

	var reader io.ReadCloser = f

	// Handle gzip-compressed archives.
	lower := strings.ToLower(archivePath)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		gr, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			op.fail(fmt.Errorf("gzip: %w", err))
			m.signalDone(op.ID)
			return
		}
		reader = gr
		defer gr.Close()
	}

	tr := tar.NewReader(reader)
	for {
		if ctx.Err() != nil {
			op.cancelled()
			m.signalDone(op.ID)
			return
		}

		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			op.fail(err)
			m.signalDone(op.ID)
			return
		}

		// Normalize the path (same as loadArchiveEntries)
		name := header.Name
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		for strings.HasPrefix(name, "/") {
			name = name[1:]
		}

		if name == internalPath && header.Typeflag == tar.TypeReg {
			// Create destination file
			dstPath := uniquePath(filepath.Join(dstDir, filepath.Base(internalPath)))
			op.DstPath = dstPath
			op.DstName = filepath.Base(dstPath)

			dstFile, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, header.FileInfo().Mode())
			if err != nil {
				op.fail(err)
				m.signalDone(op.ID)
				return
			}

			buf := make([]byte, 64*1024) //nolint:mnd // standard copy buffer
			var copiedBytes int64
			for {
				if ctx.Err() != nil {
					dstFile.Close()
					_ = os.Remove(dstPath)
					op.cancelled()
					m.signalDone(op.ID)
					return
				}
				n, readErr := tr.Read(buf)
				if n > 0 {
					if _, writeErr := dstFile.Write(buf[:n]); writeErr != nil {
						dstFile.Close()
						op.fail(writeErr)
						m.signalDone(op.ID)
						return
					}
					copiedBytes += int64(n)
					op.doneBytes.Store(copiedBytes)
				}
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					dstFile.Close()
					op.fail(readErr)
					m.signalDone(op.ID)
					return
				}
			}
			dstFile.Close()
			op.complete()
			m.signalDone(op.ID)
			return
		}
	}

	// File not found in archive
	op.fail(fmt.Errorf("%w: %s", errNotFoundInArchive, internalPath))
	m.signalDone(op.ID)
}

// runTar walks all srcNames inside parentDir and writes a .tar.gz to
// op.DstPath. Progress is tracked via op's done-bytes counter.
// Respects ctx cancellation.
func (m *Manager) runTar(ctx context.Context, op *Operation, srcNames []string, parentDir string) {
	outputPath := op.DstPath

	f, err := os.Create(outputPath)
	if err != nil {
		op.fail(err)
		m.signalDone(op.ID)
		return
	}

	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	// Root-scoped file access so symlinks cannot escape parentDir mid-walk.
	root, err := os.OpenRoot(parentDir)
	if err != nil {
		op.fail(err)
		m.signalDone(op.ID)
		return
	}

	walkFn := func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		rel, err := filepath.Rel(parentDir, path)
		if err != nil {
			return err
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)

		if err := tw.WriteHeader(header); err != nil {
			return err
		}

		if !info.Mode().IsRegular() {
			return nil
		}

		file, err := root.Open(rel)
		if err != nil {
			return err
		}

		buf := make([]byte, 64*1024) //nolint:mnd // standard copy buffer
		for {
			if ctx.Err() != nil {
				file.Close()
				return ctx.Err()
			}
			n, readErr := file.Read(buf)
			if n > 0 {
				if _, werr := tw.Write(buf[:n]); werr != nil {
					file.Close()
					return werr
				}
				op.doneBytes.Add(int64(n))
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				file.Close()
				return readErr
			}
		}
		file.Close()
		return nil
	}

	var walkErr error
	for _, name := range srcNames {
		walkErr = filepath.Walk(filepath.Join(parentDir, name), walkFn)
		if walkErr != nil {
			break
		}
	}

	tw.Close()
	gw.Close()
	f.Close()

	switch {
	case ctx.Err() != nil:
		_ = os.Remove(outputPath)
		op.cancelled()
	case walkErr != nil:
		_ = os.Remove(outputPath)
		op.fail(walkErr)
	default:
		info, err := os.Stat(outputPath)
		if err != nil {
			op.fail(err)
		} else {
			op.doneBytes.Store(info.Size())
			op.complete()
		}
	}
	m.signalDone(op.ID)
}
