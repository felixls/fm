# fm — Command Reference

## Build & run

| Command | What it does |
|---|---|
| `make build` | `go build -o bin/fm ./cmd/fm/` |
| `make run` | build, then run `./bin/fm` |
| `make watch` | `air` hot-reload (`.air.toml` at repo root; requires `air` on PATH). Excludes `bin`, `docs`, `vendor`, `testdata`, `_test.go`; rebuilds on `.go/.yaml/.mod` changes |
| `make clean` | `rm -rf bin/` |
| `fm update` / `fm --update` | runtime self-update via `go install github.com/felixls/fm/cmd/fm@latest` |

## Test

```
make test                                          # go test ./...
go test ./internal/model/ -count=1                 # single package
go test ./internal/ui/ -run TestPaneAt -count=1    # single test
go test ./internal/ui/ -run 'TestLoadArchive' -v   # name prefix
```

- No fixtures, no external services; fs tests use `t.TempDir()`.
- Runtime-optional binaries (`bat`, `fzf`, `fd`, `lazygit`, `sqlvim`, `sshfs`) may be absent in CI/dev — tests assert graceful degradation, don't assume presence.
- Note: several strict linters (`paralleltest`, `testpackage`, `gosec`, `err113`, `forcetypeassert`, `goconst`) are **exempted in `_test.go` files** per `.golangci.yaml` — test code is linted looser than production code.

## Lint & format

```
make install        # once — installs golangci-lint v2.10.1 to ./bin/ (NOT globally)
make lint           # ./bin/golangci-lint run ./...
```

- `.golangci.yaml` uses config `version: "2"`. Lint binary lives in `bin/`, so `make lint` fails until `make install` has run.
- Formatters enabled: `gci`, `gofmt`, `gofumpt`, `goimports` — run via the same `golangci-lint run` (golangci-lint v2 runs formatters on invocation).
- `gomodguard_v2` is enabled (no explicit allowlist configured).
- Suggested order before committing: `make build && make lint && make test`.

## Module

```
make tidy         # go mod tidy
```

Module: `github.com/felixls/fm`. Go 1.26. Direct deps only: `bubbletea`, `lipgloss`, `charmbracelet/x/ansi`.

## Runtime environment

No config files, no flags, no env required. Runtime behaviors depend on:

- `$VISUAL` / `$EDITOR` (fallback `vi`) for opening files; `.db`/`.sqlite` → `sqlvim` if installed
- `$SHELL` (fallback `sh`) for `s` shell-drop
- `fzf` for `f` recursive search (`fd` preferred, falls back to `find`)
- `bat` for syntax-colored preview (falls back to plain text/hex)
- `lazygit` for `g g`, `git` for `g p`
- `sshfs` + `fusermount` for `host:/path` pane arguments
- Alt+Q quit writes `~/.config/fm/lastdir`; a shell wrapper (README) reads it to `cd`
