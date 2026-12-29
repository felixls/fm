#!/usr/bin/env bash
# Record an asciinema tour of fm and render it to a GIF for the README.
#
# Usage: scripts/fm-tour.sh [dir]     (dir defaults to the current one)
#   make tour [tdir=~/dev]
#
# Runs fm in a detached 120x40 tmux session under `asciinema rec`, sends a
# choreographed key tour (browse, search, fzf, AI panel + question, preview,
# info, visual+yank, du, tar, sqlvim on a .db, help, quit), then converts the
# cast to fm.gif with agg.
#
# Key-press HUD: fm runs in an inner tmux session whose status line shows the
# last key sequence (tmux display-message); an outer session attaches to it so
# the recorded pty — which only sees client-side rendering — includes the
# status line. Keys go to the inner session.
#
# The AI backend comes from the environment: FM_AI_URL, FM_AI_API_KEY,
# FM_AI_MODEL (defaults below target the private endpoint). PATH is forwarded
# so tools like fzf are found regardless of the tmux server's own environment.
set -eu

dir=${1:-"$PWD"}
cast=${CAST:-/tmp/fm-tour.cast}
gif=${GIF:-"$PWD/fm.gif"}
inner=fmtour-in
outer=fmtour-out

url=${FM_AI_URL:-http://monster.home.arpa:8000/v1}
key=${FM_AI_API_KEY:-$(secret RADIANCE_API_KEY)}
model=${FM_AI_MODEL:-coding-model}

# Small showcase database so the sqlvim step has something to open.
python3 - "$dir" <<'PY'
import os
import sqlite3
import sys

path = os.path.join(sys.argv[1], "demo.db")
db = sqlite3.connect(path)
db.execute("DROP TABLE IF EXISTS projects")
db.execute("CREATE TABLE projects (id INTEGER PRIMARY KEY, name TEXT, path TEXT)")
db.executemany("INSERT INTO projects (name, path) VALUES (?, ?)", [
    ("fm", "~/dev/fm"),
    ("fm-pub", "~/dev/fm-pub"),
    ("sqlvim", "~/dev/sqlvim"),
])
db.commit()
db.close()
PY

tmux kill-session -t "$inner" >/dev/null 2>&1 || true
tmux kill-session -t "$outer" >/dev/null 2>&1 || true

# Inner session: fm plus the keystroke HUD in its status line.
tmux new-session -d -s "$inner" -x 120 -y 41 \
	-e FM_AI_URL="$url" -e FM_AI_API_KEY="$key" -e FM_AI_MODEL="$model" \
	-e PATH="$PATH" "$PWD/bin/fm" "$dir"
tmux set-option -t "$inner" status on
tmux set-option -t "$inner" status-position bottom
tmux set-option -t "$inner" status-justify left
tmux set-option -t "$inner" status-left ""
tmux set-option -t "$inner" status-right ""
tmux set-option -t "$inner" status-style "bg=#15151f,fg=#ABB7B7"

# Outer session: attaches to the inner one so the recording captures the
# status line too; its own status stays off.
tmux new-session -d -s "$outer" -x 120 -y 41 \
	asciinema rec --overwrite "$cast" -c "tmux attach -t $inner"
tmux set-option -t "$outer" status off
sleep 2

# send <chars>: mirror the sequence to the HUD, then send it rune by rune
# (tmux would fold a multi-char argument into a single key event, which fm's
# key dispatch ignores).
send() {
	tmux display-message -t "$inner" "key: $1"
	for ((i = 0; i < ${#1}; i++)); do
		tmux send-keys -t "$inner" "${1:i:1}"
	done
}

# key <name>: same for named keys (Enter, Escape, ...).
key() {
	tmux display-message -t "$inner" "key: $1"
	tmux send-keys -t "$inner" "$1"
}

# Browse with git-status decorations.
send jjjjjjjj
sleep 3
# Fuzzy search jump.
send /markdown
key Enter
sleep 2
# Recursive fzf search for cache.go, then jump to it.
send f
sleep 1.5
send cache.go
sleep 1
key Enter
sleep 1.5
tmux capture-pane -e -p -t "$inner" > /tmp/tour-fzf.ansi
# AI panel over cache.go, then a follow-up question about invalidation.
send A
sleep 10
tmux capture-pane -e -p -t "$inner" > /tmp/tour-ai.ansi
send :
sleep 0.5
send "how the invalidation work in detail"
key Enter
sleep 18
send A
sleep 0.5
# Preview overlay, then info overlay.
send P
sleep 2.5
key q
sleep 0.5
send i
sleep 2.5
key Escape
sleep 0.5
# Visual selection + yank.
send vjj
sleep 1
send y
sleep 0.5
send v
sleep 0.5
# Disk-usage sizes on, then off.
send D
sleep 2.5
send D
sleep 0.5
# Tar the entry under the cursor, then confirm.
send t
sleep 0.8
key y
sleep 1.5
# Back up to the repo root — the fzf jump left the pane two levels down
# (internal/ai); findMatch wraps around, so /demo.db lands on it anywhere.
key BSpace
sleep 0.7
key BSpace
sleep 1
send /demo.db
sleep 0.5
key Enter
sleep 1
# Open demo.db with sqlvim, peek at the projects table, come back.
key Enter
sleep 2.5
send j
key Enter
sleep 1.5
key q
sleep 0.7
key q
sleep 1
# Help overlay, then quit.
send ?
sleep 3
key Escape
sleep 0.5
key q
sleep 2

tmux kill-session -t "$outer" >/dev/null 2>&1 || true
tmux kill-session -t "$inner" >/dev/null 2>&1 || true
rm -f "$dir/internal/ai/"*.tar.gz

# fm's own palette as a custom agg theme: bg, fg, then the 8+8 SGR colors.
theme="15151f,abb7b7,666666,ff5555,50fa7b,f1fa8c,bd93f9,ff79c6,8be9fd,abb7b7,999999,ff6e6e,69ff94,ffffa5,d6acff,ff92df,a4ffff,ffffff"

# Size levers (measured with scripts/gif-lab.sh): idle-time-limit trims the
# dead time (71s -> 52s of playback), fps-cap 12 lowers the frame rate and
# font-size 12 shrinks the rendered pixels; together they take the GIF from
# ~7.6M to ~3.5M. Override via AGG_FLAGS to experiment (--speed 2 also
# works: smaller and faster, at the cost of readability).
aggflags=${AGG_FLAGS:---idle-time-limit 1 --fps-cap 12 --font-size 12}
agg --theme "$theme" $aggflags "$cast" "$gif"
echo "wrote $gif"