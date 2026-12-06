---
name: agents
description: "Project knowledge for fm, the dual-pane terminal file manager. Use when working on fm for commands, architecture, TUI/Elm patterns, ops engine, or filesystem features."
---

# fm — Project Skill

Terminal dual-pane file manager (Norton Commander style) in Go, built on bubbletea (Elm) + lipgloss. Single binary, no config files, no DB.

## Layout

- `cmd/fm/main.go` — entrypoint: arg/path resolution, `sshfs` remote mounts, panic recovery, `fm update` self-update, lastdir write on Alt+Q
- `internal/model/` — `Entry` type, `ReadDir` (sorted, symlink-aware), `HumanSize`, `IsBinary`, `DirSize`, archive detection
- `internal/ops/` — concurrent copy/move/tar engine (background goroutines, atomic progress counters, `uniquePath` collision rename)
- `internal/ui/` — all TUI code: `app.go` (root model, ~2100 lines, key/mouse dispatch), `pane.go`, `overlay.go`, `info_overlay.go`, `preview_overlay.go`, `input.go`, `styles.go`

## Commands (quick)

```
make build      # → ./bin/fm
make run        # build + run
make test       # go test ./...
make lint       # needs ./bin/golangci-lint — run make install once
make tidy       # go mod tidy
make watch      # air hot-reload (needs air installed)
```

Single test: `go test ./internal/ui/ -run TestPaneAt -count=1`. Full reference: `commands.md` — read when you need exact flags, install steps, or per-package test commands.

## Non-obvious things that change how you work here

- **External commands go through `tea.ExecProcess`** (editor, `$SHELL`, fzf, lazygit) — the TUI suspends and resumes with a `*DoneMsg`; the handler must re-trigger reload/navigation. New external-command features must follow this pattern, not plain goroutines.
- **Ops run in goroutines**; the UI polls progress at 200ms and re-schedules `waitForOpDone(opMgr.Done())` after every `opDoneMsg`. Forgetting the re-schedule = UI stops updating.
- **Pane 0 = left, 1 = right**; paste always targets the *inactive* pane (`1 - active`).
- **`..` pseudo-entry** at index 0 of every pane — must never be yank/cut/deleted/renamed.
- **Archives are browsable**: `tar.gz`/`tar` open as virtual directories (`pane.inArchive`); clipboard items can live *inside* an archive (`clipItem.archivePath`). Git pull/lazygit are refused inside archives.
- **`host:/path` args mount sshfs** in `/tmp/fm-sshfs-<sha256>`; unmount on exit uses `os.Remove`, never `RemoveAll` (recursive remove on a live FUSE mount destroys remote data — keep it that way).
- **Linting is strict** (`.golangci.yaml`, v2 config): testpackage, paralleltest, gocritic, gosec, maintidx, whitespace, etc. Some linters are exempted for `_test.go`. Formatters: gofumpt + gci.
- Tests are plain unit tests (`t.TempDir()`, table-driven) — no external services. `bat`, `fzf`, `fd`, `lazygit`, `sqlvim` are optional at *runtime*; the code degrades gracefully and tests account for absence.

Deep architecture walkthrough, keybinding/mode list, and per-feature gotchas: `architecture.md` — read when modifying `internal/ui` or `internal/ops` behavior.
