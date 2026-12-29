#!/usr/bin/env bash
# Measure fm.gif size across agg flag combinations (throwaway lab).
# Usage: scripts/gif-lab.sh [cast]
set -eu

cast=${1:-/tmp/fm-tour.cast}
out=/tmp/giflab
rm -rf "$out"
mkdir -p "$out"

theme="15151f,abb7b7,666666,ff5555,50fa7b,f1fa8c,bd93f9,ff79c6,8be9fd,abb7b7,999999,ff6e6e,69ff94,ffffa5,d6acff,ff92df,a4ffff,ffffff"

report() {
	local name=$1 gif=$2
	local size dur
	size=$(du -h "$gif" | cut -f1)
	dur=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$gif" 2>/dev/null || echo "?")
	printf '%-34s %8s  %ss\n' "$name" "$size" "$dur"
}

agg_run() {
	local name=$1
	shift
	agg --theme "$theme" "$@" "$cast" "$out/$name.gif" >"$out/$name.log" 2>&1 || {
		echo "$name FAILED"; tail -3 "$out/$name.log"; return
	}
	report "$name" "$out/$name.gif"
}

echo "== agg baseline and flag combinations =="
agg_run baseline
agg_run idle1 --idle-time-limit 1
agg_run idle1-fps12 --idle-time-limit 1 --fps-cap 12
agg_run idle1-fps12-font12 --idle-time-limit 1 --fps-cap 12 --font-size 12
agg_run idle1-fps12-font12-lh12 --idle-time-limit 1 --fps-cap 12 --font-size 12 --line-height 1.2
agg_run fps12-speed2 --fps-cap 12 --speed 2
agg_run idle1-fps10-font12 --idle-time-limit 1 --fps-cap 10 --font-size 12

echo
echo "== ffmpeg palette re-encode of idle1-fps12 =="
ffmpeg -y -i "$out/idle1-fps12.gif" \
	-vf "split[s0][s1];[s0]palettegen=max_colors=128[p];[s1][p]paletteuse=dither=bayer:bayer_scale=5" \
	-loop 0 "$out/ffmpeg-pal.gif" >"$out/ffmpeg.log" 2>&1
report ffmpeg-pal "$out/ffmpeg-pal.gif"

echo
echo "== mp4 reference (ffmpeg h264 from the gif) =="
ffmpeg -y -i "$out/idle1-fps12.gif" -vf "scale=trunc(iw/2)*2:trunc(ih/2)*2" \
	-c:v libx264 -pix_fmt yuv420p -crf 28 -an "$out/tour.mp4" >"$out/mp4.log" 2>&1
report tour.mp4 "$out/tour.mp4"

echo
echo "== frame counts (agg logs) =="
grep -H -i "frame" "$out"/idle1-fps12.log "$out"/baseline.log 2>/dev/null | head -6 || true