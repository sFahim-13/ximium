#!/usr/bin/env bash
# Tries the one-click installers for real: installs every tool, starts and stops
# "tool:start", updates "tool:update", and removes them all again but "tool:keep",
# whose own uninstaller wants a person to click. "tool:old=id" gets an older
# version from winget first and lets Ximium update it. Only for computers that
# are thrown away afterwards, such as GitHub's.
# Usage: test/installers.sh <ximium> <report> <tool>...
set -uo pipefail
xim=$1; report=$2; shift 2
: > "$report"; : > "$report.log"
bad=0
try() { # what, tool
  local code=0
  echo "== $1 $2" | tee -a "$report.log"
  "$xim" --do "$report.part" "$1" "$2" || code=$?
  tee -a "$report.log" < "$report.part"
  grep -E '^(ok  |FAIL) ' "$report.part" >> "$report" || { echo "FAIL $1 $2: no answer" | tee -a "$report"; code=1; }
  [ $code = 0 ] || bad=1
  return $code
}
there=''
for id in "$@"; do
  if [[ $id == *:old=* ]]; then
    pkg=(--id "${id##*:old=}" -e --source winget --accept-source-agreements --disable-interactivity)
    old=$(winget show "${pkg[@]}" --versions | tr -d '\r' | grep -E '^v?[0-9]' | sed -n 3p)
    winget install "${pkg[@]}" --version "$old" --accept-package-agreements --silent >> "$report.log" || true
    there="${id%%:*} $there"
    echo "     $old is there, now the update" | tee -a "$report"
    try update "${id%%:*}"
    continue
  fi
  try install "${id%%:*}" || continue
  [[ $id == *:keep* ]] || there="${id%%:*} $there"
  if [[ $id == *:start* ]] && try start "${id%%:*}"; then
    page=$(sed -n 's/.* running: .*\(http[^ ,]*\).*/\1/p' "$report.part" | head -1)
    if [ -n "$page" ]; then
      code=$(curl -sS -L -o /dev/null -w '%{http_code}' --max-time 60 "$page" || true)
      if [[ $code == [23]* ]]; then echo "ok   its page answers: $page $code"; else echo "FAIL its page $page says $code"; bad=1; fi | tee -a "$report" "$report.log"
    fi
    try stop "${id%%:*}"
  fi
  if [[ $id == *:update* ]]; then try update "${id%%:*}"; fi
done
for id in $there; do try uninstall "$id"; done
rm -f "$report.part"
echo; cat "$report"
grep -q '^FAIL' "$report" && bad=1
exit $bad
