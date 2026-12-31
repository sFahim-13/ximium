#!/usr/bin/env bash
# Opens the real window on a screen of its own, looks at it, uses it a little
# and closes it. Needs Xvfb, openbox, xdotool, ImageMagick and dbus.
# Usage: test/window-linux.sh <ximium> <folder for pictures>
set -euo pipefail
xim=$1; out=$2; mkdir -p "$out"
stop() { echo "FAIL $*" | tee -a "$out/window.txt" >&2; tail -20 "$out/window.log" >&2; exit 1; }
shot() { if command -v import > /dev/null; then import -window root "$out/$1.png"; else command magick import -window root "$out/$1.png"; fi; }
colours() { if command -v identify > /dev/null; then identify -format %k "$1"; else command magick identify -format %k "$1"; fi; }

export DISPLAY=:97 LANG=C.UTF-8
Xvfb :97 -screen 0 1360x860x24 -nolisten tcp > /dev/null 2>&1 &
screen=$!; desk=; app=
trap 'kill $app $desk $screen 2> /dev/null || true' EXIT
for _ in $(seq 1 50); do [ -e /tmp/.X11-unix/X97 ] && break; sleep 0.1; done
openbox > /dev/null 2>&1 &
desk=$!

begin=$(date +%s%N)
dbus-run-session -- "$xim" > "$out/window.log" 2>&1 &
app=$!; w=
for _ in $(seq 1 300); do
  w=$(xdotool search --onlyvisible --name '^Ximium$' 2> /dev/null | head -1 || true)
  [ -n "$w" ] && break
  kill -0 $app 2> /dev/null || stop "Ximium ended before its window opened"
  sleep 0.05
done
[ -n "$w" ] || stop "the window did not open"
echo "ok   the window is there after $((($(date +%s%N) - begin) / 1000000)) ms" | tee "$out/window.txt"
sleep 6
shot window
n=$(colours "$out/window.png")
[ "$n" -gt 200 ] || stop "the window is empty ($n colours)"
echo "ok   the page is drawn ($n colours)" | tee -a "$out/window.txt"
ps -eo rss=,pcpu=,args= | grep -E '[b]in/ximium$|[W]ebKit' | cut -c1-110 | tee -a "$out/window.txt"

xdotool windowfocus "$w" 2> /dev/null || true
xdotool type --delay 40 'python'; sleep 1; shot search
xdotool key Escape; xdotool key ctrl+8; sleep 1.5; shot install
xdotool mousemove 104 763 click 1; sleep 1; shot settings
xdotool key Escape; sleep 0.3

xdotool key alt+F4
for _ in $(seq 1 100); do kill -0 $app 2> /dev/null || break; sleep 0.1; done
if kill -0 $app 2> /dev/null; then stop "it did not close"; fi
[ -s "${XDG_DATA_HOME:-$HOME/.local/share}/ximium/window.json" ] || stop "it did not remember its window"
echo "ok   it closed and remembers its window" | tee -a "$out/window.txt"
