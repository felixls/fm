# fm

> **A dual-pane terminal file manager with an AI sidekick.**
> Norton-Commander-style two-pane browsing, vim keybindings and git status at
> a glance — then press `A` and let an LLM explain the file under the cursor.

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27+-00ADD8.svg)](go.mod)

Built with Go, bubbletea, and lipgloss.

![fm feature tour](fm.gif)

*The whole tour in ~50 seconds: browse, fuzzy search, an fzf jump, a live AI
explanation and follow-up question, preview, visual mode, du sizes, tar — and
a SQLite file handed off to sqlvim.*

## See it

<a href="screenshots/README.md"><img src="screenshots/01-browse.png" width="720" alt="fm two-pane browse with git status"></a>

**[All screenshots →](screenshots/README.md)** — preview, info, help, search,
visual mode, the AI panel and the du view; click any thumbnail to expand it.

| [<img src="screenshots/07-ai.png" width="300" alt="AI panel">](screenshots/README.md) | [<img src="screenshots/04-help.png" width="300" alt="help overlay">](screenshots/README.md) | [<img src="screenshots/06-visual.png" width="300" alt="visual mode">](screenshots/README.md) |
|:---:|:---:|:---:|
| **AI panel** — `A` | **Help** — `?` | **Visual mode** — `v` |

## Highlights

**Browse and navigate**

- **Dual-pane layout** — two independent directory views side by side
- **Vim-style keybindings** — yank, cut, paste, delete, rename, search
- **File icons** — emoji icons for directories, executables, symlinks and archives
- **Fuzzy search** — `/` matches as you type (fuzzy subsequence, like fzf); `f` launches fzf for recursive search
- **Hidden files toggle** — `.` shows/hides dotfiles; panes **auto-reload** on external changes
- **Human-readable sizes** — KiB/MiB/GiB in the right column; `D` toggles du-style directory sizes
- **Mouse support** — click, wheel scroll and pane focus (see [Keybindings](#keybindings))

**Git at a glance**

- **Git status** — changed entries are marked `*` and untracked ones `?` (directories aggregate their subtree), directories of a clean repo turn green, and the pane header shows the branch with ahead/behind counts and a dirty/clean mark; a nested directory that is itself a repo root shows its own state instead — orange with `*` (changes) or `⇅` (ahead/behind its upstream), green when clean and synced

**Operate on files**

- **Concurrent operations** — copy and move run in parallel goroutines with a live progress bar; `w` lists every operation and its status
- **Auto-rename on collision** — pasting into a name conflict creates `file (1).ext`, `file (2).ext`, etc.
- **Tar archiving** — `t` archives the selection (or the visual-mode marks) into `.tar.gz`
- **Shell drop** — `s` opens `$SHELL` at the current directory

**Inspect**

- **File preview** — `P` opens a bat-highlighted text/hex overlay with scrolling
- **File info & permissions** — `i` shows attributes and edits permissions interactively
- **Editor integration** — Enter opens `$VISUAL`/`$EDITOR` (fallback `vi`); `.db`/`.sqlite` files open in sqlvim automatically; files over 10 MB confirm first

**AI panel**

- **Press `A`** — the right pane becomes a scrollable markdown explanation of the file or directory under the cursor (purpose, per-function call stacks); `:` asks follow-up questions and answers append to a transcript; everything is cached per project. Full details: [AI panel](#ai-panel)

## Install

```bash
go install github.com/felixls/fm/cmd/fm@latest
```

## Usage

```
fm [left-path] [right-path]
fm update              # Update fm to the latest version
```

Both panes default to the current directory if no paths are given.

### Shell integration (cd on exit)

To make the shell `cd` to the active pane's directory when you quit fm with `Alt+Q`, add this wrapper function to your `~/.bashrc` or `~/.zshrc`:

```bash
fm() {
    command fm "$@"
    local f="${XDG_CONFIG_HOME:-$HOME/.config}/fm/lastdir"
    local dir=$(cat "$f" 2>/dev/null)
    rm -f "$f"
    [ -n "$dir" ] && [ -d "$dir" ] && cd "$dir"
}
```

- `q` / `Alt+Q` — quit + cd to active directory
- `Ctrl+C` — quit without cd

## Keybindings

| Key | Action |
|-----|--------|
| `↑` / `k` | Move cursor up |
| `↓` / `j` | Move cursor down |
| `PgUp` / `Ctrl+U` | Page up |
| `PgDn` / `Ctrl+D` | Page down |
| `Tab` / `←` / `h` / `→` / `l` | Switch pane |
| `Enter` | Enter directory / open file in editor |
| `Backspace` | Go to parent directory |
| `y` | Yank (copy) selected file or directory |
| `c` | Cut (move) selected file or directory |
| `p` | Paste into the inactive pane's directory |
| `d` | Delete selected file or directory (asks for confirmation) |
| `r` | Rename selected file or directory |
| `a` | Create a new directory |
| `t` | Archive selected files/dirs into `.tar.gz` |
| `i` | Show file info and edit permissions |
| `P` | Preview file (text/hex modes) |
| `A` | Toggle AI explanation panel (see [AI panel](#ai-panel)) |
| `v` | Toggle visual selection mode |
| `.` | Toggle hidden files (dotfiles) |
| `D` | Toggle disk usage sizes for directories |
| `s` | Open shell at current directory |
| `g p` | git pull origin --recurse-submodules (in current directory) |
| `g g` | Open lazygit in an overlay (in current directory) |
| `f` | Recursive search via fzf in an overlay |
| `/` | Search files (fuzzy, live as you type) |
| `n` / `N` | Next / previous search match |
| `?` | Show help overlay |
| `w` | Show operations overlay (all copy/move operations) |
| `q` / `Alt+Q` | Quit + cd to active dir (needs shell wrapper) |
| `Ctrl+C` | Quit (no cd) |

### Mouse support

| Mouse Action | Behavior |
|--------------|----------|
| Click file | Open file in editor |
| Click directory | Enter directory |
| Click `..` | Go to parent directory |
| Click empty space | Switch pane focus |
| Scroll wheel (browse) | Scroll active pane |
| Scroll wheel (preview) | Scroll preview content |
| Click outside overlay | Close overlay |

### Copy and move workflow

1. Select a file or directory in the active pane.
2. Press `y` to yank (copy) or `c` to cut (move).
3. Press `Tab` to switch panes (or stay in the current pane).
4. Navigate the inactive pane to the destination directory.
5. Press `p` to paste. For cut operations, a confirmation prompt appears.
6. Watch progress at the bottom-left. Press `w` to see all operations.

The active pane is the source; the inactive pane is the paste destination.

### Visual selection

Press `v` to enter visual mode. Move the cursor to extend the selection, then press `y`, `c`, `d`, or `t` to act on all selected items at once. Press `v` again to exit.

### Search

Press `/` to start a fuzzy search. Results match as you type (fuzzy subsequence — `gosu` matches `go.sum`). Press `Enter` to confirm, then use `n`/`N` to jump between matches. `Esc` cancels and restores the cursor.

For recursive search across subdirectories, press `f` to launch fzf in an overlay. Selecting a file navigates the active pane to its directory and positions the cursor on it.

### Disk usage

Press `D` to toggle du-style sizes for directories. Sizes are computed in background goroutines and displayed in the size column instead of `<DIR>`.

### Shell

Press `s` to suspend the TUI and drop into `$SHELL` at the current directory. Exit the shell to return to fm.

## AI panel

Press `A` to open the AI panel: the right pane becomes a scrollable markdown
explanation of the file (or directory) under the cursor — what the code does,
each function's purpose, and its callers/callees. Directories get a shared
context (listing + file contents + uncommitted git changes) that is reused
across files in the same directory and rebuilt when files change.

Every request also carries repo-wide context: the project root's describing
documents (`README.md` first, then any other markdown) and the project layout
(a tree of repo-relative paths) so the model knows where things live, and —
when you ask a question — the contents of any files whose names match words
in the question (e.g. asking "how does the cache work?" pulls in `cache.go`
even from another directory).

The current directory's own files join the context in batch sessions (one per
128 KiB of file content) followed by a consolidation session that merges the
partial answers — but only when the directory carries no docs of its own: a
documented directory relies on its docs plus the listing and the tree. Batch
plans are memoized per directory (rebuilt when its files change) and batch
answers are cached individually, so navigating or re-explaining never re-reads
what is unchanged.

The directory listing is capped at 500 entries and the replayed Q&A history at
the 12 most recent turns / 64 KiB, so a directory holding thousands of files or
a long question session cannot blow the context up. The assembled prompt is
additionally budgeted at 256 KiB: when the sections overflow it, the
lowest-priority background (question-related files, then the project layout,
then the directory context) is dropped whole, so every request fits a
backend's window. A file subject keeps its
containing directory as background (listing only — sibling contents arrive
through question-related matches), so explaining one file never drags the whole
directory into the request.

Inside the AI panel:

| Key | Action |
|-----|--------|
| `j` / `k` / `Enter` / `⌫` | Navigate the left pane — the panel re-explains the new selection (debounced) |
| `:` | Ask a question about the explained file (answers append to a transcript) |
| `Ctrl+D` / `Ctrl+U` | Scroll the answer |
| `A` / `Esc` / `Q` | Exit AI mode |

Explanations are cached per project under `$HOME/.local/state/fm` (or
`$XDG_STATE_HOME/fm`): a mirror of the project path holds a `.fm/ai/` tree,
keyed by backend, file and question, so revisiting a file is instant and
caches survive restarts — inside git or not. Entries left by older cache
locations are migrated on first use.

The backend is chosen by environment variables:

| Env var | Default | Meaning |
|---------|---------|---------|
| `FM_AI_CMD` | *(unset)* | Command backend: JSON request on stdin, markdown on stdout (e.g. a wrapper around any CLI). Overrides everything below. |
| `FM_AI_URL` | `http://localhost:8080/v1` | OpenAI-compatible base URL |
| `FM_AI_API_KEY` | *(empty)* | Bearer key; leave unset for keyless servers |
| `FM_AI_MODEL` | `default` | Model name or alias (command wrappers may forward it, e.g. `scripts/pi-ask` and `scripts/devin-ask` pass `--model`) |
| `FM_AI_TIMEOUT` | `120s` | Per-request timeout |

The bundled wrappers hand the assembled prompt to the CLI without going
through argv (`scripts/pi-ask` pipes it on stdin, `scripts/devin-ask` writes
a temp file for `--prompt-file`), so long directory explanations stay inside
the kernel's per-argument limit (128 KiB) instead of failing with E2BIG.

Example with a custom command backend:

```bash
export FM_AI_CMD=~/bin/my-llm-wrapper   # reads JSON from stdin, prints markdown
```

## Build

```bash
make build    # build binary to ./bin/fm
make run      # build and run
make watch    # build and watch for changes (requires air)
make test     # run tests
make lint     # run golangci-lint
make tidy     # run go mod tidy
make clean    # remove build artifacts
```

## Architecture

```
cmd/fm/main.go              Entry point (path resolution, panic recovery)
internal/model/entry.go     Entry type, ReadDir, HumanSize, IsBinary, DirSize, sorting
internal/model/git.go        Git working-tree status for the listing decoration (LoadGitInfo)
internal/ai/                Pluggable LLM backends (OpenAI SSE + command), cache, directory context
internal/ops/manager.go     Concurrent copy/move/tar operations with progress tracking
internal/ui/
  app.go                    Root bubbletea model, key handling, layout, file ops
  pane.go                   File list pane (rendering, cursor, scrolling, icons, du sizes)
  overlay.go                Centered help (?), operations (w) overlays
  info_overlay.go           File info overlay with interactive permission editor
  preview_overlay.go        File preview overlay (text/hex/hex+ascii modes)
  ai_panel.go               AI panel: right-pane explanations, Q&A transcript, cache wiring
  markdown.go               Minimal markdown → styled terminal lines renderer
  styles.go                 Lipgloss styles and color palette
  input.go                  Minimal text input for rename/mkdir/search
```

Operations run in background goroutines. Each operation tracks progress via atomic
counters (bytes copied, files completed) that the UI polls at 200ms intervals. The
operation manager exposes a completion channel so the UI re-renders as soon as any
operation finishes.

Panes auto-reload when external directory changes are detected (via mtime polling
at 200ms intervals). Disk usage sizes are computed in background goroutines when
the du view is enabled.

## License

MIT — see [LICENSE](LICENSE).