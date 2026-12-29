#!/usr/bin/env bash
# Regenerate the screenshots/ gallery end to end: run fm headless for each
# entry (make shot: tmux -> ANSI capture -> HTML), then capture the rendered
# page with agent-browser into screenshots/.
#
# Usage: scripts/fm-shots.sh [dir]     (dir defaults to the current one)
#   make shots [dir=~/dev/fm-pub]
#
# The keys/size/fmcmd per entry mirror the gallery table in
# screenshots/README.md. The tree shown depends on dir, so pick the directory
# you want the gallery rooted at (the committed gallery is rooted at the repo).
set -eu

dir=${1:-"$PWD"}
out=${OUT:-"$PWD/screenshots"}

shot() {
	local name=$1 keys=$2
	shift 2
	echo "== $name (keys: $keys)"
	make shot dir="$dir" keys="$keys" "$@" >/dev/null
	agent-browser open "file:///tmp/fm-shot.html" >/dev/null
	sleep 0.6
	agent-browser screenshot "$out/$name.png" --full >/dev/null
}

shot 01-browse jjjjjjjjjjjjj
shot 02-preview jjjjjjjjjjjjjjP
shot 03-info jjjjjjjjjjjjji
shot 04-help "?" size=110x60
shot 05-search /pane
shot 06-visual jjjjjjjjjjjjjvj
shot 07-ai A "fmcmd=bash $PWD/scripts/fake-ask"
shot 08-du D

echo "gallery written to $out"
