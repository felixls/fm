package ui

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/felixls/fm/internal/model"
)

// Pane represents one of the two file list panes.
type Pane struct {
	Path    string
	Entries []model.Entry
	Cursor  int // index into Entries; 0 is always ".."
	Offset  int // scroll offset for the visible window

	// Archive browsing state
	inArchive   bool
	archivePath string // full path to the .tar/.tar.gz file when inside an archive
	archiveDir  string // current subdirectory path within the archive (e.g. "src" or "subdir/nested")

	// Remote mount support
	displayPath       string // label shown in header (e.g. "myhost:/root/subdir")
	displayPrefix     string // if non-empty, prefix for displayPath (e.g. "myhost:")
	remoteRootDisplay string // if non-empty, the remote root path for display (e.g. "/root")
	remoteRoot        string // if non-empty, navigation cannot go above this path (local mount point)

	visualMode   bool
	visualAnchor int
	Selected     map[int]bool
	loadErr      string

	showHidden  bool
	showDUSizes bool
	DUSizes     map[string]int64
	lastDirMod  time.Time

	// Git working-tree state for this pane's directory, reloaded with it:
	// the listing decoration and the branch/sync header suffix.
	git         model.GitInfo
	gitKinds    map[string]int             // entry name -> 1 changed, 2 untracked
	gitChildren map[string]model.RepoState // child dirs that are repo roots
}

// NewPane creates a pane rooted at the given path.
func NewPane(path string) *Pane {
	return &Pane{Path: path, displayPath: path, showHidden: true}
}

// SetRemoteRoot configures the pane as a remote mount with a display label
// and a navigation boundary (cannot go above root).
func (p *Pane) SetRemoteRoot(displayPath, root string) {
	p.remoteRoot = root
	// Extract prefix (e.g. "myhost:" from "myhost:/root")
	if slashIdx := strings.Index(displayPath, "/"); slashIdx >= 0 {
		p.displayPrefix = displayPath[:slashIdx]
		p.remoteRootDisplay = displayPath[slashIdx:] // e.g. "/root"
	}
	p.syncDisplayPath()
}

// syncDisplayPath recomputes displayPath from the current Path.
// For local panes it mirrors Path; for remote panes it builds
// the label from the prefix and the relative position inside the mount.
func (p *Pane) syncDisplayPath() {
	if p.displayPrefix != "" {
		// Remote pane: compute relative path from mount point.
		rootDisplay := strings.TrimSuffix(p.remoteRootDisplay, "/")
		if p.Path == p.remoteRoot {
			p.displayPath = p.displayPrefix + rootDisplay
			if rootDisplay == "" {
				p.displayPath += "/"
			}
		} else {
			relative, err := filepath.Rel(p.remoteRoot, p.Path)
			if err == nil && relative != "." {
				if rootDisplay == "" {
					p.displayPath = p.displayPrefix + "/" + relative
				} else {
					p.displayPath = p.displayPrefix + rootDisplay + "/" + relative
				}
			} else {
				p.displayPath = p.displayPrefix + rootDisplay
				if rootDisplay == "" {
					p.displayPath += "/"
				}
			}
		}
	} else {
		// Local pane: displayPath mirrors Path.
		p.displayPath = p.Path
	}
}

// Reload re-reads the directory contents and preserves the cursor if possible.
func (p *Pane) Reload() {
	p.syncDisplayPath()
	p.exitVisual()

	var entries []model.Entry
	var err error

	if p.inArchive {
		entries, err = loadArchiveEntries(p.archivePath, p.archiveDir)
	} else {
		entries, err = model.ReadDir(p.Path)
	}

	if err != nil {
		p.loadErr = err.Error()
		p.Entries = nil
		return
	}
	p.loadErr = ""

	// Filter hidden files (dotfiles) when showHidden is off.
	if !p.showHidden {
		filtered := entries[:0]
		for _, e := range entries {
			if !strings.HasPrefix(e.Name, ".") {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}

	// Prepend ".." pseudo-entry for parent navigation.
	// Hide it when at the remote mount root (cannot go above).
	atRemoteRoot := p.remoteRoot != "" && p.Path == p.remoteRoot

	// Working-tree decoration; skipped inside archives.
	p.git, p.gitKinds = model.GitInfo{}, nil
	p.gitChildren = map[string]model.RepoState{}
	if !p.inArchive {
		p.git = model.LoadGitInfo(p.Path)
		p.gitKinds = gitEntryKinds(p.git, entries)
		// Child directories that are repo roots show their own state
		// (synced vs. changed), not the parent repo's subtree state.
		for _, e := range entries {
			if !e.IsDir {
				continue
			}
			child := filepath.Join(p.Path, e.Name)
			if _, err := os.Stat(filepath.Join(child, ".git")); err != nil {
				continue
			}
			if st, ok := model.LoadRepoState(child); ok {
				p.gitChildren[e.Name] = st
			}
		}
	}
	if atRemoteRoot {
		p.Entries = entries
	} else {
		p.Entries = append([]model.Entry{{Name: "..", IsDir: true}}, entries...)
	}

	// Record directory mtime for change detection.
	if !p.inArchive {
		if fi, err := os.Stat(p.Path); err == nil {
			p.lastDirMod = fi.ModTime()
		}
	}

	if p.Cursor >= len(p.Entries) {
		p.Cursor = max(len(p.Entries)-1, 0)
	}
	if p.Offset > p.Cursor {
		p.Offset = p.Cursor
	}
}

// SelectedEntry returns the entry under the cursor, or nil.
func (p *Pane) SelectedEntry() *model.Entry {
	if p.Cursor < 0 || p.Cursor >= len(p.Entries) {
		return nil
	}
	return &p.Entries[p.Cursor]
}

// SelectedPath returns the full path of the entry under the cursor.
// For "..", it returns the parent directory (or empty string when inside an archive).
// When browsing inside an archive, the path resolves to the archive file path.
func (p *Pane) SelectedPath() string {
	entry := p.SelectedEntry()
	if entry == nil {
		return ""
	}
	if entry.Name == ".." {
		if p.inArchive {
			return "" // special signal: exit archive
		}
		return filepath.Dir(p.Path)
	}
	if p.inArchive {
		if p.archiveDir != "" {
			return filepath.Join(p.archivePath, p.archiveDir, entry.Name)
		}
		return filepath.Join(p.archivePath, entry.Name)
	}
	return filepath.Join(p.Path, entry.Name)
}

// toggleVisual enters or exits visual selection mode.
func (p *Pane) toggleVisual() {
	if p.visualMode {
		p.exitVisual()
		return
	}
	p.visualMode = true
	p.visualAnchor = p.Cursor
	p.updateVisualSelection()
}

// exitVisual leaves visual mode and clears all selections.
func (p *Pane) exitVisual() {
	p.visualMode = false
	p.Selected = nil
}

// updateVisualSelection recomputes the selected set as the inclusive range
// between the anchor and the cursor.
func (p *Pane) updateVisualSelection() {
	if !p.visualMode {
		return
	}
	p.Selected = make(map[int]bool)
	lo := min(p.visualAnchor, p.Cursor)
	hi := max(p.visualAnchor, p.Cursor)
	for i := lo; i <= hi; i++ {
		if i > 0 && i < len(p.Entries) {
			p.Selected[i] = true
		}
	}
}

// markedEntries returns entries selected via visual mode. If no visual
// selection is active, returns the single entry under the cursor.
// The ".." pseudo-entry is never included.
func (p *Pane) markedEntries() []model.Entry {
	if len(p.Selected) > 0 {
		var result []model.Entry
		for i := range p.Entries {
			if p.Selected[i] {
				result = append(result, p.Entries[i])
			}
		}
		return result
	}
	if e := p.SelectedEntry(); e != nil && e.Name != ".." {
		return []model.Entry{*e}
	}
	return nil
}

// ensureVisible adjusts the scroll offset so the cursor row is visible.
func (p *Pane) ensureVisible(height int) {
	if p.Cursor < p.Offset {
		p.Offset = p.Cursor
	}
	if p.Cursor >= p.Offset+height {
		p.Offset = p.Cursor - height + 1
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
}

// Render produces the pane content string for the given content dimensions
// (inside borders and padding).
func (p *Pane) Render(styles Styles, contentWidth, contentHeight int, active bool) string {
	if contentHeight < 3 {
		return strings.Repeat(" ", contentWidth)
	}

	// Header: directory path (use displayPath for remote mounts).
	pathStyle := styles.PathInactive
	if active {
		pathStyle = styles.PathActive
	}
	suffix := p.gitHeaderSuffix()
	headerW := contentWidth - lipgloss.Width(suffix)
	header := truncatePath(p.displayPath, headerW)
	if p.inArchive {
		header = "📦 " + filepath.Base(p.archivePath)
		if p.archiveDir != "" {
			header += "/" + p.archiveDir
		}
	}
	headerLine := padRender(pathStyle, header, headerW)
	if suffix != "" {
		headerLine += styles.GitHeader.Render(suffix)
	}

	// Separator.
	sepLine := styles.Separator.Render(strings.Repeat("─", contentWidth))

	// File list.
	listHeight := contentHeight - 2 // header + separator
	p.ensureVisible(listHeight)

	var lines []string
	lines = append(lines, headerLine, sepLine)

	if p.loadErr != "" {
		errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#E74C3C"))
		lines = append(lines, padRender(errStyle, "Error: "+p.loadErr, contentWidth))
		for len(lines) < contentHeight {
			lines = append(lines, strings.Repeat(" ", contentWidth))
		}
		return strings.Join(lines, "\n")
	}

	visibleCount := max(min(listHeight, len(p.Entries)-p.Offset), 0)

	// Compute fixed size column width across all visible entries.
	sizeColW := 0
	for i := range visibleCount {
		idx := p.Offset + i
		if idx >= len(p.Entries) {
			break
		}
		sw := lipgloss.Width(p.entrySizeStr(p.Entries[idx]))
		if sw > sizeColW {
			sizeColW = sw
		}
	}

	for i := range visibleCount {
		idx := p.Offset + i
		if idx >= len(p.Entries) {
			break
		}
		lines = append(lines, p.renderEntry(styles, p.Entries[idx], idx, contentWidth, sizeColW, active))
	}

	for len(lines) < contentHeight {
		lines = append(lines, strings.Repeat(" ", contentWidth))
	}

	return strings.Join(lines, "\n")
}

// renderEntry renders a single file list row.
func (p *Pane) renderEntry(styles Styles, entry model.Entry, idx, width, sizeColW int, active bool) string {
	isCursor := idx == p.Cursor && active
	visSelected := p.Selected[idx]

	// Cursor / selection indicator.
	cursorChar := " "
	if isCursor {
		cursorChar = ">"
	} else if visSelected {
		cursorChar = "*"
	}

	// Name with icon prefix, git decoration and directory suffix.
	icon := fileIcon(entry)
	marker, gitStyle := p.gitDecoration(entry, styles)
	name := icon + " " + entry.Name + marker
	if entry.IsDir && entry.Name != ".." {
		name += "/"
	}

	// Size string.
	sizeStr := p.entrySizeStr(entry)

	// Width calculations (visual widths).
	cursorW := 1
	nameW := lipgloss.Width(name)
	separatorW := 2 // space after cursor + space before size

	maxNameW := max(
		// -1 for minimum gap
		width-cursorW-separatorW-sizeColW-1, 4)
	if nameW > maxNameW {
		name = truncateRunes(name, maxNameW)
		nameW = lipgloss.Width(name)
	}

	padLen := width - cursorW - nameW - sizeColW - separatorW

	// Apply per-element styles.
	nameStyle := styles.FileName
	if entry.IsDir {
		nameStyle = styles.DirName
	}
	if entry.IsArchive {
		nameStyle = styles.ArchiveName
	}
	if !entry.IsDir && !entry.IsArchive && entry.Mode&0o111 != 0 {
		nameStyle = styles.ExecName
	}
	if entry.Mode&os.ModeSymlink != 0 {
		nameStyle = styles.SymlinkName
	}
	if entry.Name == ".." {
		nameStyle = styles.ParentEntry
	}
	if gitStyle != nil {
		// The working-tree state outranks the type color: a changed or
		// untracked entry must read as such at a glance.
		nameStyle = *gitStyle
	}

	styledCursor := " "
	if isCursor || visSelected {
		styledCursor = styles.Cursor.Render(cursorChar)
	}

	styledName := nameStyle.Render(name)
	styledSize := styles.Size.Render(sizeStr)

	if isCursor || visSelected {
		styledName = styles.CursorName.Render(name)
		styledSize = styles.CursorSize.Render(sizeStr)
	}

	// Right-align size within its column.
	sizePad := max(sizeColW-lipgloss.Width(sizeStr), 0)

	row := fmt.Sprintf("%s %s%s%s%s",
		styledCursor, styledName, strings.Repeat(" ", padLen),
		strings.Repeat(" ", sizePad), styledSize)

	return row
}

// gitDecoration returns the listing marker and name color for an entry
// against the pane's git state: changed entries get "*", untracked ones
// "?", and directories of a clean repo turn green.
func (p *Pane) gitDecoration(entry model.Entry, styles Styles) (string, *lipgloss.Style) {
	if entry.Name == ".." {
		return "", nil
	}
	if entry.IsDir {
		// A nested repo root speaks for itself: orange when it has changes
		// or is out of sync, green when clean and synced.
		if st, ok := p.gitChildren[entry.Name]; ok {
			switch {
			case st.Dirty:
				return " *", &styles.GitDirtyName
			case st.Ahead > 0 || st.Behind > 0:
				return " ⇅", &styles.GitDirtyName
			default:
				return "", &styles.GitCleanName
			}
		}
	}
	if !p.git.Repo {
		return "", nil
	}
	switch p.gitKinds[entry.Name] {
	case 1:
		return " *", &styles.GitDirtyName
	case 2:
		return " ?", &styles.GitUntrackedName
	default:
		if entry.IsDir {
			return "", &styles.GitCleanName
		}
	}
	return "", nil
}

// gitHeaderSuffix renders the branch/sync decoration for the pane header,
// e.g. "  main ↑2 ↓1 ✎" when dirty or "  main ✓" when clean and synced.
func (p *Pane) gitHeaderSuffix() string {
	if !p.git.Repo {
		return ""
	}
	var b strings.Builder
	b.WriteString("  ")
	b.WriteString(p.git.Branch)
	if p.git.Ahead > 0 {
		b.WriteString(" ↑" + strconv.Itoa(p.git.Ahead))
	}
	if p.git.Behind > 0 {
		b.WriteString(" ↓" + strconv.Itoa(p.git.Behind))
	}
	if p.git.Dirty {
		b.WriteString(" ✎")
	} else {
		b.WriteString(" ✓")
	}
	return b.String()
}

// gitEntryKinds classifies each listed entry against the git status:
// 1 = tracked change, 2 = untracked, 0 = clean. Directory rows aggregate
// their subtree (the status lists untracked files individually). Porcelain
// paths are repo-root-relative, so every lookup goes through the entry's
// full path (git.Prefix + name).
func gitEntryKinds(git model.GitInfo, entries []model.Entry) map[string]int {
	kinds := make(map[string]int, len(entries))
	if !git.Repo {
		return kinds
	}
	for _, e := range entries {
		full := git.Prefix + e.Name
		if !e.IsDir {
			switch {
			case git.Changed[full]:
				kinds[e.Name] = 1
			case git.Untracked[full]:
				kinds[e.Name] = 2
			}
			continue
		}
		sub := full + "/"
		for k := range git.Untracked {
			if strings.HasPrefix(k, sub) {
				kinds[e.Name] = 2
				break
			}
		}
		for k := range git.Changed {
			if strings.HasPrefix(k, sub) {
				kinds[e.Name] = 1
				break
			}
		}
	}
	return kinds
}

// entrySizeStr returns the display string for an entry's size column.
func (p *Pane) entrySizeStr(entry model.Entry) string {
	switch {
	case entry.Name == "..":
		return "up"
	case entry.IsDir:
		if p.inArchive {
			// Virtual directory entries in archives don't show <DIR>.
			return "<DIR>"
		}
		if p.showDUSizes {
			if size, ok := p.DUSizes[entry.Name]; ok {
				return model.HumanSize(size)
			}
			return "calc"
		}
		return "<DIR>"
	default:
		return model.HumanSize(entry.Size)
	}
}

// --- helpers ---

func truncatePath(path string, maxW int) string {
	if lipgloss.Width(path) <= maxW {
		return path
	}
	if maxW < 4 {
		return path[:maxW]
	}
	return "..." + path[len(path)-maxW+3:]
}

func truncateRunes(s string, maxW int) string {
	runes := []rune(s)
	w := 0
	for i, r := range runes {
		rw := lipgloss.Width(string(r))
		if w+rw > maxW-3 {
			return string(runes[:i]) + "..."
		}
		w += rw
	}
	return s
}

func padRender(style lipgloss.Style, text string, width int) string {
	rendered := style.Render(text)
	pad := width - lipgloss.Width(rendered)
	if pad > 0 {
		rendered += strings.Repeat(" ", pad)
	}
	return rendered
}

// fileIcon returns an emoji icon for the entry type.
func fileIcon(entry model.Entry) string {
	switch {
	case entry.IsDir:
		return "📁"
	case entry.IsArchive:
		return "📦"
	case entry.Mode&0o111 != 0:
		return "⚡"
	case entry.Mode&os.ModeSymlink != 0:
		return "🔗"
	default:
		return "📄"
	}
}

// loadArchiveEntries reads an archive file and returns virtual Entry objects
// for each member at the given prefix path. Directories appear first, then
// files, both alphabetically within each group.
// The prefix parameter filters entries to a specific subdirectory within the archive.
// An empty prefix means the archive root.
func loadArchiveEntries(archivePath string, prefix string) ([]model.Entry, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var reader io.ReadCloser = f

	// Handle gzip-compressed archives.
	lower := strings.ToLower(archivePath)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		gr, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("gzip: %w", err)
		}
		reader = gr
		defer gr.Close()
	}

	tr := tar.NewReader(reader)
	var entries []model.Entry

	// Build the prefix path we're filtering for.
	var searchPrefix string
	if prefix != "" {
		searchPrefix = prefix + "/"
	}

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		// Normalize the path: strip leading "./" and leading "/" so that
		// entries like "./dir1/", "/dir1/", and "./dir1/file.txt" become
		// "dir1/", "dir1/", and "dir1/file.txt" respectively.
		name := header.Name
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		for strings.HasPrefix(name, "/") {
			name = name[1:]
		}

		// Skip files outside the archive root (path traversal).
		if strings.HasPrefix(name, "..") || strings.Contains(name, "../") {
			continue
		}

		// Apply prefix filtering: only include entries that are direct children
		// of the current subdirectory within the archive.
		if searchPrefix != "" {
			// Must start with the search prefix
			if !strings.HasPrefix(name, searchPrefix) {
				continue
			}
			// Must be a direct child (one more path component after prefix)
			remaining := name[len(searchPrefix):]
			if remaining == "" {
				// This is the directory entry itself, skip it
				continue
			}
			// Strip trailing slash from directory entries before checking depth
			remaining = strings.TrimSuffix(remaining, "/")
			// Check there's no further slash (would be deeper nested)
			if strings.Contains(remaining, "/") {
				continue
			}
		} else {
			// Root level: only include entries that are direct children.
			// Strip trailing slash for directories, then check there's no
			// further slash (would be deeper nested).
			displayName := strings.TrimSuffix(name, "/")
			if strings.Contains(displayName, "/") {
				continue
			}
		}

		isDir := header.Typeflag == tar.TypeDir
		entries = append(entries, model.Entry{
			Name:      filepath.Base(name),
			IsDir:     isDir,
			IsArchive: false, // nested archives not supported
			Size:      header.Size,
			Mode:      header.FileInfo().Mode(),
			ModTime:   header.ModTime,
		})
	}

	// Sort: directories first, then files, alphabetically within each.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})

	return entries, nil
}
