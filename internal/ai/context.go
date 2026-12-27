package ai

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/felixls/fm/internal/model"
)

// Content limits for what gets sent to the backend.
const (
	// MaxFileBytes caps the content of a single file.
	MaxFileBytes = 64 * 1024
	// MaxDirBytes caps the total file content included in a directory context.
	MaxDirBytes = 192 * 1024
	// MaxGitDiffBytes caps the uncommitted-changes diff included in context.
	MaxGitDiffBytes = 32 * 1024
	// MaxProjectTreeEntries caps the number of paths in the project layout.
	MaxProjectTreeEntries = 500
	// MaxReadmeBytes caps the README.md content included as project overview.
	MaxReadmeBytes = 16 * 1024
	// MaxRelatedBytes caps the total content of question-related files.
	MaxRelatedBytes = 96 * 1024
	// MaxBatchBytes caps the file content of one batched session: a
	// directory whose files overflow MaxDirBytes is explained in several
	// sessions of at most this much content each, then consolidated.
	MaxBatchBytes = 128 * 1024
	// MaxListingEntries caps the directory listing: a directory holding
	// thousands of files would otherwise blow the context on names alone.
	MaxListingEntries = 500
	// binaryProbeBytes is how much of a file FingerprintDir reads to tell
	// binary from text (binary entries never reach the context).
	binaryProbeBytes = 8 * 1024
)

// DirContext is the shared context for a directory: its listing, the content
// of its text files, and an analysis-ready diff of uncommitted git changes.
// The Fingerprint changes whenever any of that changes, so consumers can
// cheaply decide whether a cached context is still valid.
type DirContext struct {
	Dir         string
	Fingerprint string
	Text        string
}

// FingerprintDir returns a cheap fingerprint of the directory state: entry
// names, sizes, mtimes and the git working-tree state — but only of entries
// that reach the context: hidden, archive, over-MaxFileBytes and binary
// entries are name-only in listings, so their changes must not invalidate
// cached explanations (a growing log or a touched -shm file would otherwise
// churn the key constantly). It stats files and reads an 8 KiB head only
// (no full content) and is safe to call on every cursor move.
func FingerprintDir(dir string) string {
	h := sha256.New()
	entries, err := model.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(h, "err:%v", err) //nolint:nilerr // hash write
		return hex.EncodeToString(h.Sum(nil))
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") || e.IsArchive || e.Size > MaxFileBytes {
			continue
		}
		// Binary files never contribute content, so their churn (a SQLite
		// -shm file touched on every write, for instance) must not churn the
		// fingerprint either.
		if data, err := readFileHead(filepath.Join(dir, e.Name), binaryProbeBytes); err == nil && isBinaryBytes(data) {
			continue
		}
		fmt.Fprintf(h, "%s|%d|%s\n", e.Name, e.Size, e.ModTime.Format(time.RFC3339Nano)) //nolint:errcheck // hash write
	}
	fmt.Fprintf(h, "git:%s\n", gitOutput(dir, "status", "--porcelain")) //nolint:errcheck // hash write
	return hex.EncodeToString(h.Sum(nil))
}

// BuildDirContext builds the full textual context for a directory. Files
// larger than MaxFileBytes appear in the listing by name only: their content
// (even just the head) would otherwise eat the whole directory budget.
func BuildDirContext(dir string) *DirContext {
	dc := &DirContext{
		Dir:         dir,
		Fingerprint: FingerprintDir(dir),
	}

	var sb strings.Builder
	writeListingHeader(&sb, dir)

	entries, err := model.ReadDir(dir)
	if err != nil {
		dc.Text = sb.String()
		return dc
	}

	writeListingEntries(&sb, entries)
	if hasDocs(entries) {
		// The directory documents itself: skip the file dump — the docs,
		// the listing and the project tree carry the context.
		sb.WriteString("\n(the directory is documented by its own docs; file contents omitted)\n")
	} else {
		skippedHuge := false
		budget := MaxDirBytes
		sb.WriteString("\n## File contents\n")

		for _, e := range entries {
			if e.IsDir || strings.HasPrefix(e.Name, ".") || e.IsArchive {
				continue
			}
			if e.Size > MaxFileBytes {
				// Huge files (logs, dumps, datasets) stay in the listing by name
				// only; reading even their head would eat the whole directory budget.
				skippedHuge = true
				continue
			}
			if budget <= 0 {
				sb.WriteString("... (more files omitted, budget exhausted)\n")
				break
			}
			path := filepath.Join(dir, e.Name)
			content, ok := readFileCapped(path, budget)
			if !ok {
				continue
			}
			fmt.Fprintf(&sb, "\n### %s\n```\n%s\n```\n", e.Name, content) //nolint:errcheck // fmt
			budget -= len(content)
		}
		if skippedHuge {
			fmt.Fprintf(&sb, "... (files over %s are listed by name only, content omitted)\n", model.HumanSize(MaxFileBytes)) //nolint:errcheck // fmt
		}
	}

	gitSection := gitDiffSection(dir)
	if gitSection != "" {
		sb.WriteString("\n## Uncommitted git changes\n")
		sb.WriteString(gitSection)
	}

	dc.Text = sb.String()
	return dc
}

// hasDocs reports whether the directory carries describing documents (a
// README or any markdown file): those make a file-content dump redundant.
func hasDocs(entries []model.Entry) bool {
	for _, e := range entries {
		if e.IsDir || strings.HasPrefix(e.Name, ".") {
			continue
		}
		n := strings.ToLower(e.Name)
		if strings.HasPrefix(n, "readme") ||
			strings.HasSuffix(n, ".md") || strings.HasSuffix(n, ".markdown") {
			return true
		}
	}
	return false
}

// DirHasDocs reports whether dir carries describing documents (a README or
// any markdown file) among its top-level entries.
func DirHasDocs(dir string) bool {
	entries, err := model.ReadDir(dir)
	if err != nil {
		return false
	}
	return hasDocs(entries)
}

// writeListingHeader opens the directory listing section.
func writeListingHeader(sb *strings.Builder, dir string) {
	sb.WriteString("## Directory listing (")
	sb.WriteString(dir)
	sb.WriteString(")\n")
}

// writeListingEntries appends one listing line per visible entry, capped at
// MaxListingEntries with an omitted-entries note: names alone must not eat
// the context.
func writeListingEntries(sb *strings.Builder, entries []model.Entry) {
	visible := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name, ".") {
			visible++
		}
	}
	listed := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") || listed == MaxListingEntries {
			continue
		}
		kind := "file"
		if e.IsDir {
			kind = "dir"
		}
		fmt.Fprintf(sb, "- %s  %s (%s)\n", e.Name, kind, model.HumanSize(e.Size)) //nolint:errcheck // fmt
		listed++
	}
	if omitted := visible - listed; omitted > 0 {
		fmt.Fprintf(sb, "... (%d more entries omitted)\n", omitted) //nolint:errcheck // fmt
	}
}

// FileBatch is one session-sized slice of a directory's includable files.
type FileBatch struct {
	// Names are the file names the batch covers, in directory order.
	Names []string
	// Text holds the batch's files as "### name" fenced sections.
	Text string
}

// DirBatches groups the directory's own files (visible, non-archive, no
// larger than MaxFileBytes, readable text) into batches whose combined
// content stays within MaxBatchBytes: the current directory is read in batch
// sessions while the sub-directory map comes from the project layout (paths
// only). A directory that fits in one batch returns a single batch.
func DirBatches(dir string) []FileBatch {
	entries, err := model.ReadDir(dir)
	if err != nil {
		return nil
	}
	var batches []FileBatch
	var batch FileBatch
	for _, e := range entries {
		if e.IsDir || strings.HasPrefix(e.Name, ".") || e.IsArchive || e.Size > MaxFileBytes {
			continue
		}
		content, ok := readFileCapped(filepath.Join(dir, e.Name), MaxFileBytes)
		if !ok {
			continue
		}
		section := fmt.Sprintf("\n### %s\n```\n%s\n```\n", e.Name, content) //nolint:errcheck // fmt
		if len(batch.Names) > 0 && len(batch.Text)+len(section) > MaxBatchBytes {
			batches = append(batches, batch)
			batch = FileBatch{}
		}
		batch.Names = append(batch.Names, e.Name)
		batch.Text += section
	}
	if len(batch.Names) > 0 {
		batches = append(batches, batch)
	}
	return batches
}

// DirListing returns the directory's listing (names, kinds, sizes) without
// file contents — the background a consolidation session needs once the
// batches have covered the files.
func DirListing(dir string) string {
	var sb strings.Builder
	writeListingHeader(&sb, dir)
	entries, err := model.ReadDir(dir)
	if err != nil {
		return sb.String()
	}
	writeListingEntries(&sb, entries)
	return sb.String()
}

// readFileCapped reads path up to limit bytes, reporting whether the file
// was readable text worth including.
func readFileCapped(path string, limit int) (string, bool) {
	data, err := readFileHead(path, limit)
	if err != nil {
		return "", false
	}
	if isBinaryBytes(data) {
		return "", false
	}
	return string(data), true
}

// readFileHead reads the first limit bytes of path.
func readFileHead(path string, limit int) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // path built from ReadDir entries
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(limit)))
}

// isBinaryBytes mirrors model.IsBinary for an in-memory buffer: null bytes
// or invalid UTF-8 mark the content as binary.
func isBinaryBytes(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

// gitDiffSection returns the uncommitted-changes diff for dir, or "" when
// there is no git repo or the tree is clean.
func gitDiffSection(dir string) string {
	status := gitOutput(dir, "status", "--porcelain")
	if status == "" {
		return ""
	}
	diff := gitOutput(dir, "diff", "HEAD")
	if diff == "" {
		diff = gitOutput(dir, "diff")
	}

	var sb strings.Builder
	sb.WriteString("```\n")
	sb.WriteString(status)
	sb.WriteString("\n")
	if diff != "" {
		if len(diff) > MaxGitDiffBytes {
			diff = diff[:MaxGitDiffBytes] + "\n... (diff truncated)"
		}
		sb.WriteString(diff)
		sb.WriteString("\n")
	}
	sb.WriteString("```\n")
	return sb.String()
}

// gitOutput runs `git -C dir <args...>` and returns trimmed stdout, or "".
func gitOutput(dir string, args ...string) string {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec,noctx // local git query
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if cmd.Run() != nil {
		return ""
	}
	return strings.TrimSpace(stdout.String())
}

// projectSkipDirs are directory names skipped when walking the project tree
// (besides every dot-directory such as .git and .fm).
var projectSkipDirs = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	"bin":          true,
	"dist":         true,
}

// BuildProjectContext returns repo-wide context: a capped tree of
// repo-relative paths (a map of where everything lives) plus README.md as
// the project overview. root == "" (outside a repository) yields "".
func BuildProjectContext(root string) string {
	if root == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Project layout (")
	sb.WriteString(root)
	sb.WriteString(")\n")

	count := 0
	truncated := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best effort: skip unreadable entries
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || projectSkipDirs[name]) {
				return fs.SkipDir
			}
			return nil
		}
		if count >= MaxProjectTreeEntries {
			truncated = true
			return fs.SkipAll
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil //nolint:nilerr // best effort: skip unrelatable paths
		}
		fmt.Fprintf(&sb, "%s\n", rel) //nolint:errcheck // fmt
		count++
		return nil
	})
	if truncated {
		fmt.Fprintf(&sb, "... (%d+ more files omitted)\n", count) //nolint:errcheck // fmt
	}

	if docs := readRootDocs(root); docs != "" {
		sb.WriteString(docs)
	}
	return sb.String()
}

// readRootDocs returns the project root's describing documents — README
// first, then any other markdown — as fenced sections capped at
// MaxReadmeBytes in total.
func readRootDocs(root string) string {
	entries, err := model.ReadDir(root)
	if err != nil {
		return ""
	}
	var order []string
	for _, e := range entries {
		if e.IsDir || strings.HasPrefix(e.Name, ".") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(e.Name), "readme") {
			order = append(order, e.Name)
		}
	}
	for _, e := range entries {
		if e.IsDir || strings.HasPrefix(e.Name, ".") {
			continue
		}
		n := strings.ToLower(e.Name)
		if !strings.HasPrefix(n, "readme") &&
			(strings.HasSuffix(n, ".md") || strings.HasSuffix(n, ".markdown")) {
			order = append(order, e.Name)
		}
	}
	var sb strings.Builder
	budget := MaxReadmeBytes
	for _, name := range order {
		content, ok := readFileCapped(filepath.Join(root, name), min(MaxReadmeBytes, budget))
		if !ok {
			continue
		}
		fmt.Fprintf(&sb, "\n## %s\n```\n%s\n```\n", name, content) //nolint:errcheck // fmt
		budget -= len(content)
		if budget <= 0 {
			break
		}
	}
	return sb.String()
}

// questionStopWords are common words skipped when matching question tokens
// against file names.
var questionStopWords = map[string]bool{
	"how": true, "what": true, "why": true, "when": true, "where": true,
	"which": true, "who": true, "does": true, "do": true, "did": true,
	"is": true, "are": true, "was": true, "were": true, "be": true,
	"the": true, "a": true, "an": true, "and": true, "or": true,
	"of": true, "to": true, "in": true, "on": true, "for": true,
	"with": true, "from": true, "by": true, "at": true, "this": true,
	"that": true, "these": true, "those": true, "it": true, "its": true,
	"you": true, "your": true, "about": true, "into": true,
}

// FindRelatedFiles returns the content of project files whose names match
// words from the question, so questions about other parts of the project
// (e.g. "how does the cache work?") still receive the relevant code even
// when the cursor stands elsewhere. exclude (usually the subject file,
// already sent in full) is skipped; "" when nothing matches.
func FindRelatedFiles(root, question, exclude string) string {
	if root == "" {
		return ""
	}
	tokens := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(question),
		func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
		if len(w) >= 4 && !questionStopWords[w] {
			tokens[w] = true
		}
	}
	if len(tokens) == 0 {
		return ""
	}

	var sb strings.Builder
	budget := MaxRelatedBytes
	header := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best effort: skip unreadable entries
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || projectSkipDirs[name]) {
				return fs.SkipDir
			}
			return nil
		}
		if p == exclude {
			return nil
		}
		base := strings.ToLower(d.Name())
		hit := false
		for tok := range tokens {
			if strings.Contains(base, tok) {
				hit = true
				break
			}
		}
		if !hit || budget <= 0 {
			return nil
		}
		content, ok := readFileCapped(p, min(MaxFileBytes, budget))
		if !ok {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			rel = d.Name()
		}
		if !header {
			sb.WriteString("## Files related to the question\n")
			header = true
		}
		fmt.Fprintf(&sb, "\n### %s\n```\n%s\n```\n", rel, content) //nolint:errcheck // fmt
		budget -= len(content)
		return nil
	})
	return sb.String()
}
