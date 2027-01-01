#!/usr/bin/env bash
# Opens the installed app, looks at it, uses it a little and closes it.
# Usage: test/window-mac.sh <Ximium.app> <folder for pictures>
set -euo pipefail
app=$1; out=$2; mkdir -p "$out"
stop() { echo "FAIL $*" | tee -a "$out/window.txt" >&2; exit 1; }
cat > "$out/look.swift" <<'S'
import CoreGraphics
import Foundation
// The number and place of every window of Ximium.
for w in CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
where w["kCGWindowOwnerName"] as? String == "Ximium" && w["kCGWindowLayer"] as? Int == 0 {
  let b = w["kCGWindowBounds"] as? [String: Double] ?? [:]
  print(w["kCGWindowNumber"] ?? 0, Int(b["X"] ?? 0), Int(b["Y"] ?? 0), Int(b["Width"] ?? 0), Int(b["Height"] ?? 0))
}
S
swiftc -O -o "$out/look" "$out/look.swift"
rm "$out/look.swift"
tell() { osascript -e "tell application \"System Events\" to $1" > /dev/null 2>> "$out/window.log" || echo "     could not: $1" | tee -a "$out/window.txt"; }
shot() { screencapture -x "$out/$1.png" 2>> "$out/window.log" || echo "     no picture: $1" | tee -a "$out/window.txt"; }

now() { python3 -c 'import time; print(int(time.time() * 1000))'; }
start() { # says after how many milliseconds the window was there
  local begin w=; begin=$(now)
  open "$app"
  for _ in $(seq 1 300); do w=$("$out/look" | head -1); [ -n "$w" ] && break; sleep 0.05; done
  [ -n "$w" ] || { shot nothing; pgrep -fl Ximium || true; stop "the window did not open"; }
  echo "ok   the window is there after $(($(now) - begin)) ms: $w" | tee -a "$out/window.txt"
}
size() { "$out/look" | head -1 | cut -d' ' -f4-; }
gone() { # waits until it has closed
  for _ in $(seq 1 100); do pgrep -x Ximium > /dev/null || return 0; sleep 0.1; done
  shot open; stop "it did not close after $1"
}
: > "$out/window.txt"
start
sleep 6
shot window
ps -axo rss=,pcpu=,comm= | grep -E 'Ximium|WebKit' | grep -v grep | tee -a "$out/window.txt" || true
tell 'keystroke "python"'; sleep 1; shot search
tell 'key code 53'; tell 'keystroke "9" using command down'; sleep 1.5; shot install
tell 'keystroke "," using command down'; sleep 1; shot settings
tell 'key code 53'
tell 'tell appearance preferences to set dark mode to true'; sleep 2; shot dark

# One that fills a small screen would follow the Dock instead of keeping its size.
tell 'set size of window 1 of process "Ximium" to {900, 600}'; sleep 1
before=$(size)

# A Mac that shuts down asks every app to quit, and stays on when one says no.
osascript -e 'tell application id "com.ximworks.ximium" to quit' 2>> "$out/window.log" || stop "it said no when the Mac asked it to quit"
gone 'the Mac asked it to'
[ -s "$HOME/Library/Application Support/Ximium/window.json" ] || stop "it did not remember its window"
echo "ok   it closed and remembers its window" | tee -a "$out/window.txt"
start
sleep 3
[ "$(size)" = "$before" ] || stop "the size of its window was $before and is $(size) at the next start"
tell 'keystroke "q" using command down'
gone 'Command and Q'
echo "ok   it closes with Command and Q as well" | tee -a "$out/window.txt"
rm -f "$out/look"
