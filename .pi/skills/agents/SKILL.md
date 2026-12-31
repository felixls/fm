---
name: agents
description: "Project knowledge for fm, the dual-pane terminal file manager. Use when working on fm for commands, architecture, TUI/Elm patterns, ops engine, or filesystem features."
---

# fm — Project Skill

Terminal dual-pane file manager (Norton Commander style) in Go, built on bubbletea (Elm) + lipgloss. Single binary, no config files, no DB.

## Layout

- `cmd/fm/main.go` — entrypoint: arg/path resolution, `sshfs` remote mounts, panic recovery, `fm update` self-update, lastdir write on Alt+Q
- `internal/model/` — `Entry` type, `ReadDir` (sorted, symlink-aware), `HumanSize`, `IsBinary`, `DirSize`, archive detection; `LoadGitInfo` parses `git status --porcelain --branch -uall` into Changed/Untracked/Branch/Ahead/Behind (porcelain paths are repo-root-relative; `Prefix` carries the directory's own path, used to rebuild the frame in subdirectories) for the pane's git decoration; `LoadRepoState` gives the cheap dirty/ahead/behind state of a nested repo root (child dirs with a `.git` show their own state instead of the parent's subtree state)
- `internal/ops/` — concurrent copy/move/tar engine (background goroutines, atomic progress counters, `uniquePath` collision rename)
- `internal/ai/` — pluggable LLM backends for the AI panel: `FromEnv()` picks the OpenAI SSE client (`FM_AI_URL`/`FM_AI_API_KEY`/`FM_AI_MODEL`) or the `FM_AI_CMD` command backend; disk+memory cache; `GitRoot`; directory-context builder (listing + file contents + git diff, fingerprinted; file contents skipped when the directory has its own docs via `hasDocs`); `readRootDocs` feeds the root README/markdown as project context; `DirBatches`/`DirListing` split the current directory's own files into sessions of at most `MaxBatchBytes` of file content (top level only — the tree carries the map) whose partial answers a consolidation session merges; the batch plan is memoized per directory (`App.ensureDirBatches`); `BuildProjectContext` (repo path tree + root docs) and `FindRelatedFiles` (question-keyword file contents) for repo-wide context; the listing is capped at `MaxListingEntries` and the replayed Q&A history at `MaxHistoryTurns`/`MaxHistoryBytes` (`TrimHistory`); `buildMessages` budgets the assembled user message at `MaxPromptBytes` (256 KiB), dropping the lowest-priority section first (related files, then project layout, then directory context); a file subject sends its directory as listing-only background and never batches
- **Memento tools** (`internal/ai/memento.go`): when `MEMENTO_URL` is set (key via `MEMENTO_API_KEY` or `secret MEMENTO_API_KEY`), the OpenAI backend declares five function tools (`memory_query`/`memory_search`/`memory_get`/`memory_add`/`memory_update`) over the REST memory API and runs a bounded tool-call loop (`maxToolRounds = 4`, in `openai.go` `Explain`/`stream`/`readSSE`) — tool activity streams as `> 🧠 …` status lines and shows in the pane title while busy (`🧠 <tool>`, flashing on completion); answer content accumulates across tool rounds (joined with blank lines) so a `memory_add` follow-up never replaces the answer; the tool prompt tells the model to `memory_add` persistent knowledge the KB lacks; the cache `ID()` gains a `+memento` suffix so tool-enabled and tool-less answers never mix; the command backend only gets the `Request.Memento` hint (`ai.MementoNote()`)
- `internal/ui/` — all TUI code: `app.go` (root model, ~2100 lines, key/mouse dispatch), `pane.go` (git status decoration: `*` changed, `?` untracked, green clean dirs, branch/ahead/behind header suffix; nested repo roots show their own dirty/`⇅`/synced state), `overlay.go`, `info_overlay.go`, `preview_overlay.go`, `ai_panel.go` (AI mode: right-pane explanations, Q&A transcript, debounced re-explain), `markdown.go` (minimal markdown renderer), `input.go`, `styles.go`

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

- **External commands go through `tea.ExecProcess`** (editor, `$SHELL`) — the TUI suspends and resumes with a `*DoneMsg`; the handler must re-trigger reload/navigation. New external-command features must follow this pattern, not plain goroutines.
- **lazygit and fzf are the exceptions**: they run embedded in a pty + virtual-terminal overlay (`internal/ui/term_overlay.go`, 80% centered box) instead of `tea.ExecProcess`. Background goroutines push into the event loop via `App.SetSend`/`a.send` (wired to `tea.Program.Send` in `main.go`); keys/mouse are forwarded to the emulator while a session is open.
- **Ops run in goroutines**; the UI polls progress at 200ms and re-schedules `waitForOpDone(opMgr.Done())` after every `opDoneMsg`. Forgetting the re-schedule = UI stops updating.
- **Pane 0 = left, 1 = right**; paste always targets the *inactive* pane (`1 - active`).
- **`..` pseudo-entry** at index 0 of every pane — must never be yank/cut/deleted/renamed.
- **Archives are browsable**: `tar.gz`/`tar` open as virtual directories (`pane.inArchive`); clipboard items can live *inside* an archive (`clipItem.archivePath`). Git pull/lazygit are refused inside archives.
- **`host:/path` args mount sshfs** in `/tmp/fm-sshfs-<sha256>`; unmount on exit uses `os.Remove`, never `RemoveAll` (recursive remove on a live FUSE mount destroys remote data — keep it that way).
- **Async results go through typed msgs** (`duResultMsg`, `aiChunkMsg`/`aiDoneMsg`, …) with a generation counter (`aiGen`) to drop stale messages after cancellation — copy that pattern for new background work.
- **AI panel cache lives under `$XDG_STATE_HOME/fm` (default `$HOME/.local/state/fm`)** at `<state>/fm/<project-path-mirror>/.fm/ai/` — the project is its git root or, outside git, the directory itself; old in-project `.fm/ai` and `/tmp` caches are migrated once. Keys = backend ID + dir fingerprint + file size/mtime + question. Don't break the fingerprint inputs or caches go stale.
- **AI subject for `..` is the current directory** — `aiSubjectPath()` maps the `..` entry to `pane.Path`, not `SelectedPath()`'s parent: entering a directory parks the cursor on `..`, and explaining the directory you came *from* reads as a stale answer.
- **Linting is strict** (`.golangci.yaml`, v2 config): testpackage, paralleltest, gocritic, gosec, maintidx, whitespace, etc. Some linters are exempted for `_test.go`. Formatters: gofumpt + gci.
- Tests are plain unit tests (`t.TempDir()`, table-driven) — no external services. `bat`, `fzf`, `fd`, `lazygit`, `sqlvim` are optional at *runtime*; the code degrades gracefully and tests account for absence.

Deep architecture walkthrough, keybinding/mode list, and per-feature gotchas: `architecture.md` — read when modifying `internal/ui` or `internal/ops` behavior.
