package model

import (
	"os/exec"
	"strconv"
	"strings"
)

// gitStatusMaxBytes caps the status output we parse: a repo with an enormous
// number of untracked files would otherwise build a huge buffer for what is
// only a listing decoration.
const gitStatusMaxBytes = 256 * 1024

// GitInfo is the working-tree state of the git repo containing a directory.
// Changed and Untracked map paths relative to the repo root (that is the
// frame `git status --porcelain` reports); Prefix is the directory's own path
// within the repo ("" at the root), so consumers can build the same frame.
type GitInfo struct {
	Repo      bool            // the directory is inside a git work tree
	Branch    string          // checked-out branch ("HEAD" when detached)
	Ahead     int             // commits ahead of the upstream
	Behind    int             // commits behind the upstream
	Dirty     bool            // any tracked change or untracked file
	Changed   map[string]bool // staged or unstaged tracked changes
	Untracked map[string]bool // untracked files
	Prefix    string          // dir's path within the repo, trailing "/" ("" at root)
}

// LoadGitInfo runs `git status --porcelain --branch -uall` in dir and parses
// the result. Untracked files are listed individually so directory rows can
// aggregate their subtree. Outside a repo, or without git, it returns the
// zero value with Repo false.
func LoadGitInfo(dir string) GitInfo {
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--branch", "-uall").Output() //nolint:gosec,noctx // fixed args
	if err != nil {
		return GitInfo{}
	}
	if len(out) > gitStatusMaxBytes {
		out = out[:gitStatusMaxBytes]
	}

	info := GitInfo{Repo: true, Changed: map[string]bool{}, Untracked: map[string]bool{}}
	// porcelain reports root-relative paths; remember the directory's own
	// path in the repo so callers can build the same reference frame.
	if pre, err := exec.Command("git", "-C", dir, "rev-parse", "--show-prefix").Output(); err == nil { //nolint:gosec,noctx // fixed args
		info.Prefix = strings.TrimRight(string(pre), "\n")
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "## "):
			parseBranchHeader(&info, line[3:])
		case strings.HasPrefix(line, "#"), len(line) < 4:
			// "# branch..." comments and malformed lines.
		default:
			info.markEntry(line)
		}
	}
	return info
}

// markEntry records one porcelain status line ("XY path").
func (g *GitInfo) markEntry(line string) {
	x, y := line[0], line[1]
	path := line[3:]
	// Renames carry the source path: mark it too.
	if before, after, ok := strings.Cut(path, " -> "); ok {
		if x != '!' || y != '!' {
			g.Changed[before] = true
			g.Dirty = true
		}
		path = after
	}
	switch {
	case x == '?' && y == '?':
		g.Untracked[path] = true
		g.Dirty = true
	case x == '!' && y == '!':
		// Ignored: invisible to the listing decoration.
	case x != ' ' || y != ' ':
		g.Changed[path] = true
		g.Dirty = true
	}
}

// RepoState is the at-a-glance git state of a nested repo root: whether its
// working tree has changes and whether it is ahead/behind its upstream.
type RepoState struct {
	Dirty  bool
	Ahead  int
	Behind int
}

// LoadRepoState returns the state of the repo rooted at dir. The second
// result is false when dir is not inside a git work tree. Unlike LoadGitInfo
// it does not enumerate untracked files individually: the listing only needs
// a yes/no per directory, and the collapsed untracked mode is much cheaper
// on repos with many untracked files.
func LoadRepoState(dir string) (RepoState, bool) {
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--branch").Output() //nolint:gosec,noctx // fixed args
	if err != nil {
		return RepoState{}, false
	}
	var st RepoState
	var hdr GitInfo
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "## "):
			parseBranchHeader(&hdr, line[3:])
			st.Ahead, st.Behind = hdr.Ahead, hdr.Behind
		case strings.HasPrefix(line, "#"), len(line) < 4:
			// "# branch..." comments and malformed lines.
		default:
			st.Dirty = true
		}
	}
	return st, true
}

// parseBranchHeader reads a porcelain "## " line such as
// "main...origin/main [ahead 2, behind 1]".
func parseBranchHeader(g *GitInfo, header string) {
	branch := header
	if i := strings.Index(branch, "..."); i >= 0 {
		branch = branch[:i]
	}
	if i := strings.Index(branch, " "); i >= 0 {
		branch = branch[:i]
	}
	if branch != "" {
		g.Branch = branch
	}
	i := strings.Index(header, "[")
	if i < 0 {
		return
	}
	fields := strings.Fields(header[i+1:])
	for j := 0; j+1 < len(fields); j++ {
		n, err := strconv.Atoi(strings.Trim(fields[j+1], ",]"))
		if err != nil {
			continue
		}
		switch fields[j] {
		case "ahead":
			g.Ahead = n
		case "behind":
			g.Behind = n
		}
	}
}
