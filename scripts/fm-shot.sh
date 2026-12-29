#!/usr/bin/env bash
# Run fm in a detached tmux session, optionally send keystrokes, then capture
# the pane to ANSI text and convert it to HTML for a browser screenshot.
#
# Usage: scripts/fm-shot.sh [dir] [keys...]
#   e.g. scripts/fm-shot.sh ~/dev j j Enter
#
# Requires tmux and python3 (scripts/ansi2html.py).
set -eu

dir=${1:-"$HOME"}
shift || true

session=fmshot
tmux kill-session -t "$session" >/dev/null 2>&1 || true
: > /tmp/fm-shot-cmd.txt
size=${FM_SHOT_SIZE:-110x32}
tmux new-session -d -s "$session" -x "${size%x*}" -y "${size#*x}" \
	-e PATH="$PATH" -e FM_AI_CMD="${FM_AI_CMD:-}" "$PWD/bin/fm $dir"
sleep 1.5

if [ "$#" -gt 0 ]; then
	# tmux would send a multi-char argument as one key event, which fm's
	# single-char key dispatch ignores: send run-by-run. Named keys
	# (Enter, Escape, ...) are the exception and go as one event.
	delay=${FM_SHOT_DELAY:-0}
	idx=0
	for tok in "$@"; do
		case $tok in
		Enter|Escape|Tab|BSpace|Space|Up|Down|Left|Right)
			tmux send-keys -t "$session" "$tok"
			;;
		*)
			for ((i = 0; i < ${#tok}; i++)); do
				tmux send-keys -t "$session" "${tok:i:1}"
			done
			;;
		esac
		sleep "$delay"
		if [ "${FM_SHOT_EACH:-0}" = 1 ]; then
			tmux capture-pane -e -p -t "$session" > "/tmp/fm-shot-each-$idx.ansi"
			tmux display-message -p -t "$session" "[$idx] #{pane_current_command}" >> /tmp/fm-shot-cmd.txt
		fi
		idx=$((idx + 1))
	done
	sleep 0.8
fi

tmux capture-pane -e -p -t "$session" > /tmp/fm-shot.ansi
python3 scripts/ansi2html.py /tmp/fm-shot.ansi /tmp/fm-shot.html
tmux kill-session -t "$session" >/dev/null 2>&1 || true