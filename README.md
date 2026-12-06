# fm

A terminal dual-pane file manager inspired by Norton Commander, built with Go, bubbletea, and lipgloss.

## Features

- **Dual-pane layout** — two independent directory views side by side
- **Human-readable sizes** — files show sizes in KiB/MiB/GiB on the right
- **Concurrent operations** — copy and move run in parallel goroutines with live progress
- **Progress bar** — bottom-left progress display with overall percentage and operation count
- **Operations overlay** — press `w` to see all copy/move operations and their status
- **Auto-rename on collision** — pasting into a name conflict creates `file (1).ext`, `file (2).ext`, etc.
- **Editor integration** — pressing enter on a file opens `$VISUAL`/`$EDITOR` (fallback: `vi`). `.db` or `.sqlite` files open with `sqlvim` automatically.
- **Large file confirmation** — files larger than 10 MB prompt before opening
- **Tar archiving** — press `t` to archive selected files/dirs into `.tar.gz`
- **File info & permissions** — press `i` to view attributes and interactively edit permissions
- **File preview** — press `P` to preview files in a text/hex overlay with scrolling
- **Fuzzy search** — press `/` to search files (fuzzy subsequence matching, like fzf)
- **Recursive search** — press `f` to find files across subdirectories via fzf
- **Hidden files toggle** — press `.` to show/hide dotfiles
- **Disk usage view** — press `D` to show du-style sizes for directories
- **Shell drop** — press `s` to open `$SHELL` at the current directory
- **Auto-reload** — panes detect external directory changes and refresh automatically
- **File icons** — directories, executables, symlinks, and regular files show emoji icons
- **Vim-style keybindings** — yank, cut, paste, delete, rename, search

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
| `v` | Toggle visual selection mode |
| `.` | Toggle hidden files (dotfiles) |
| `D` | Toggle disk usage sizes for directories |
| `s` | Open shell at current directory |
| `g p` | git pull origin --recurse-submodules (in current directory) |
| `g g` | Open lazygit (in current directory) |
| `f` | Recursive search via fzf |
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

For recursive search across subdirectories, press `f` to launch fzf. Selecting a file navigates the active pane to its directory and positions the cursor on it.

### Disk usage

Press `D` to toggle du-style sizes for directories. Sizes are computed in background goroutines and displayed in the size column instead of `<DIR>`.

### Shell

Press `s` to suspend the TUI and drop into `$SHELL` at the current directory. Exit the shell to return to fm.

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
internal/ops/manager.go     Concurrent copy/move/tar operations with progress tracking
internal/ui/
  app.go                    Root bubbletea model, key handling, layout, file ops
  pane.go                   File list pane (rendering, cursor, scrolling, icons, du sizes)
  overlay.go                Centered help (?), operations (w) overlays
  info_overlay.go           File info overlay with interactive permission editor
  preview_overlay.go        File preview overlay (text/hex/hex+ascii modes)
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
