# fm — Architecture & Gotchas

Read this when modifying `internal/ui` or `internal/ops`, or when a feature's behavior doesn't match its name.

## Structure

```
cmd/fm/main.go              Args, sshfs mounts, tea.NewProgram (alt screen + cell-motion mouse),
                            lastdir write, panic recovery, `fm update`
internal/model/entry.go     Entry{os.FileMode fields}, ReadDir (sorted, ".." prepended,
                            symlink-to-dir detection via os.Stat, IsArchive flag),
                            HumanSize, IsBinary (null-byte + UTF-8, first 8 KB), DirSize walk
internal/ops/manager.go     OpType copy/move/tar; Manager.start() → go m.run(op);
                            progress via atomic.Int64 (doneBytes/doneFiles) read by op.Ratio();
                            Done() chan int (buffer 256); uniquePath collision rename
internal/ui/app.go          Root model (~2100 lines): modes, key+mouse dispatch, clipboard,
                            external processes, search, du, auto-reload, archive nav
internal/ui/pane.go         Per-pane list: ".." pseudo-entry, scroll offset, width-aware
                            truncation, emoji icons, du sizes, inArchive state
internal/ui/overlay.go      Help (?) and Jobs (w) centered overlays
internal/ui/info_overlay.go File info + interactive 9-bit rwx rwx rwx chmod editor
                            (h/l move, space toggles, s = SHA256 (dirs → content-tree digest), enter = os.Chmod, esc cancels)
internal/ui/preview_overlay.go  2/3-screen preview: text/hex/hex+ascii; bat when installed;
                            IsBinary → hex+ascii, text >10 MB → hex
internal/ui/input.go        Minimal text input (rename/mkdir/search)
internal/ui/styles.go       lipgloss Styles + dfree palette; DefaultStyles()
```

## Elm pattern — message ordering

`Update` is one big `switch msg.(type)`. Handle async messages **before** `tea.KeyMsg`:
`tea.WindowMsg` → `tickMsg` (200ms) → `opDoneMsg` → `editorDoneMsg` → `shellDoneMsg` →
`gitPullDoneMsg` → `lazygitDoneMsg` / `fzfDoneMsg` / `termOutputMsg` → `duResultMsg` → `fzfResultMsg` → `tea.KeyMsg` → mouse.
Key dispatch then cascades per `appMode`.

Modes: `modeBrowse, modeDeleteConfirm, modeCutConfirm, modeRename, modeMkdir, modeOpenConfirm, modeTarConfirm, modeSearch`. In `g p` / `g g` the prompt label ` g>` indicates git submode.

## Concurrency invariants (don't break these)

- `Manager.start()` launches `go m.run(op)`; completion arrives on `opMgr.Done()`. The UI must re-schedule `waitForOpDone(...)` after handling **each** `opDoneMsg`, or progress updates stop.
- `copyTree`/`countPath` walk the source once; `onBytes`/`onFile` callbacks store into `Operation` atomics. `Ratio()` = bytes-done/bytes-total, falling back to file count.
- **Move optimization**: same-filesystem moves use `os.Rename` (instant); cross-device falls through to copy-tree + delete. Don't assume moves always copy.
- `uniquePath()` appends ` (1)`, ` (2)`… before the extension, looping until free.
- Auto-reload: 200ms tick compares `os.Stat(dir).ModTime()` vs `pane.lastDirMod`; changed → reload.
- du sizes: `computeDU()` runs as a `tea.Cmd` when `D` view is on; results via `duResultMsg`; recomputed on reload.

## Clipboard / pane invariants

- Pane index 0 = left, 1 = right; switch with `a.active = 1 - a.active` (Tab, h, l, ←, →).
- Active pane = source; paste always targets the inactive pane. Paste does **not** clear the clipboard.
- `clipItem` may reference an **archive item**: `archivePath` non-empty means the item lives inside a tar; extract-then-act paths use `archiveDir`/`internalName`.
- `..` pseudo-entry at list index 0 — guard all yank/cut/delete/rename against it.
- Symlinks: `ReadDir` uses `os.Lstat` for mode but `os.Stat` to detect symlink→dir (`IsDir`). Info overlay shows the link itself (`os.Lstat`).

## External process pattern

Screen-taking external commands use `tea.ExecProcess` (suspends bubbletea, resumes with callback msg); lazygit is the exception (pty overlay, below):

| Feature | Command | Callback | Resume action |
|---|---|---|---|
| Open file (Enter) | `$VISUAL`→`$EDITOR`→`vi`; `.db`/`.sqlite` → `sqlvim` if present | `editorDoneMsg` | — |
| Open archive member | extract to temp + editor | `editorDoneMsg` | — |
| Shell drop (`s`) | `$SHELL` (fallback `sh`) at active dir | `shellDoneMsg` | reload |
| Recursive search (`f`) | **not** ExecProcess — embedded fzf overlay, see below | `fzfDoneMsg{err}` → `fzfResultMsg{path,dir}` | navigate + position cursor |
| Git pull (`g p`) | `git pull origin --recurse-submodules` | `gitPullDoneMsg` | flash ✓/✗ |
| lazygit (`g g`) | **not** ExecProcess — embedded lazygit overlay, see below | `lazygitDoneMsg{err}` / `termOutputMsg` | reload pane; flash on error |

After each `ExecProcess`, re-issue `tea.EnterAltScreen` + `tea.EnableMouseCellMotion` or mouse dies. Git pull/lazygit are **refused while inside an archive**.

## Embedded terminal overlays (lazygit, fzf)

lazygit (`g g`) and fzf (`f`) run *inside* fm: `openLazygit`/`handleFzf` start them on a pty (`creack/pty`) sized to 80% of the screen (min 40×12) and render their output through a virtual terminal (`charm.land/cvt`, the successor of `charmbracelet/x/vt`) inside a bordered overlay. Shared machinery lives in `internal/ui/term_overlay.go`.

- `termSession` owns the pty + `cvt.SafeEmulator`; three goroutines pump input (`em.Read`→ptmx), read output (ptmx→`em.Write`→`termOutputMsg`), and wait (`cmd.Wait`→the session's `done(err)` message). Optional `capture` buffer gets a copy of the child's stdout.
- fzf has no `--output` flag anymore, so the selection is recovered from the captured stdout stream: on exit 0, `fzfSelection` strips ANSI and takes the last non-empty line; esc/ctrl-c (exit 130) cancels silently.
- Background goroutines reach the event loop through `a.send`, wired via `App.SetSend(p.Send)` in `main.go`.
- While a session is open, `Update` forwards every `KeyMsg`/`MouseMsg` to the emulator (`forwardTermKey`/`forwardTermMouse`; key mapping in `termKeyEvent`, mouse in `termMouseBase`) and `View` renders the overlay first.
- `WindowSizeMsg` resizes the pty/emulator (`resizeTermOverlays`); quitting the child closes the overlay — lazygit reloads the pane, fzf navigates to the selection.

## Archive browsing

- `IsArchive` entries (tar/tar.gz, see `model.DetectArchiveType`) enter as a virtual directory: `pane.inArchive=true`, `pane.archivePath` = file path, `pane.archiveDir` = internal subdir ("" = root).
- Enter/file-open inside an archive uses `extractAndOpenEditor`. Parent navigation at archive root exits to the containing directory.
- Path traversal in archive listings is sanitized (tests: `TestLoadArchiveEntriesPathTraversal`).

## Remote (sshfs) panes — `cmd/fm/main.go`

- `host:/path` (host has no `/`, remote path absolute, not a Windows drive letter) → `sshfs` mount at `/tmp/fm-sshfs-<sha256(host+path)>`.
- `app.SetRemoteRoot(paneIdx, remotePath, mountPoint)` shows a display label and clamps navigation at the mount point (can't `cd` out of the remote root).
- **Safety rule**: unmount uses `fusermount -u` + `os.Remove` — **never `os.RemoveAll`** on a mount point (recursive remove on a live FUSE mount propagates deletes to the remote). Failed unmounts are left in place for manual recovery, not force-removed.

## Mouse mapping

`tea.WithMouseCellMotion`. `handleMouse()` in app.go: wheel scrolls active pane or preview; left-click opens file/enters dir; empty-space click switches pane; click outside overlay dismisses it. Coordinate mapping (lipgloss border+padding): content starts at column 2; rows 0=border, 1=header, 2=separator, 3+=entries (`paneAt`/`entryIndexAt`). `isInsideOverlay` reconstructs overlay dims for outside-click detection.

## Search

- `/` → `modeSearch`: live two-pass match — (1) case-insensitive substring, (2) fuzzy subsequence in order (`gosu` matches `go.sum`). `n`/`N` cycle wrapping; `Esc` restores pre-search cursor; `Enter` keeps position.
- File open confirmation: files > 10 MB (`maxOpenSize`) go through `modeOpenConfirm`.
