# fm screenshots

Thumbnails are scaled down — **click any of them to open the full-resolution
capture** (1780×1080, zoomable on GitHub).

| Capture | Feature |
|---------|---------|
| [<img src="01-browse.png" width="460" alt="two-pane browse">](01-browse.png) | **Browse** — two-pane view with git-status decoration (`*` changed, `?` untracked, green clean) and the cursor row. Keys: `j…` |
| [<img src="02-preview.png" width="460" alt="preview overlay">](02-preview.png) | **Preview** — bat-highlighted text overlay with scrolling. Key: `P` |
| [<img src="03-info.png" width="460" alt="file info overlay">](03-info.png) | **File info** — attributes plus the interactive permission editor. Key: `i` |
| [<img src="04-help.png" width="460" alt="help overlay">](04-help.png) | **Help** — the full keymap overlay. Key: `?` (captured at `size=110x60`) |
| [<img src="05-search.png" width="460" alt="fuzzy search">](05-search.png) | **Search** — live fuzzy search matching as you type. Keys: `/pane` |
| [<img src="06-visual.png" width="460" alt="visual mode">](06-visual.png) | **Visual mode** — multi-entry selection ready for yank/cut/delete/tar. Key: `v` |
| [<img src="07-ai.png" width="460" alt="AI panel">](07-ai.png) | **AI panel** — rendered-markdown explanation in the right pane (deterministic fixture backend). Key: `A` + `fmcmd="bash scripts/fake-ask"` |
| [<img src="08-du.png" width="460" alt="disk usage">](08-du.png) | **Disk usage** — du-style sizes for directories. Key: `D` |

## How these were captured

Captured from the two-pane view with `make shot dir=<path> keys="..."`
(tmux → ANSI capture → HTML → browser screenshot; see `scripts/fm-shot.sh`
and `scripts/ansi2html.py`). Keys are sent rune by rune, so multi-key
sequences work (`keys=jjjjjjjjjjjjjP`). The AI shot uses the deterministic
fixture backend: `fmcmd=scripts/fake-ask`.

Shots render at 2× (`scale=` make variable, default 2) and are captured with
`agent-browser screenshot --full` so nothing is clipped; tall overlays use a
taller terminal: the help shot runs with `size=110x60`. Width-sensitive
glyphs (emoji, arrows, symbols) are pinned to whole `ch` widths in the HTML so
the columns stay aligned in any monospace font (e.g. Fira Code).