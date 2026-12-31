#!/usr/bin/env bash
# Prints the licence of Ximium and those of everything that is built into it.
# The setup puts this text next to the program.
set -euo pipefail
cd "$(dirname "$0")/.."
line() { printf '%.0s-' {1..78}; echo; }
part() { # name, licence file ...
  echo; line; echo "$1"; line; echo; shift
  for f in "$@"; do tr -d '\r' < "$f"; echo; done
}
echo "Ximium. Copyright (C) 2026 the Ximium authors."
echo
echo "Ximium is free software: you can redistribute it and/or modify it under the"
echo "terms of the GNU General Public License version 3, printed below. It comes"
echo "without any warranty. The other parts it is built from follow after that."
part "GNU General Public License 3" LICENSE
part "Go $(go env GOVERSION)" "$(go env GOROOT)/LICENSE"
# Meant for a system: GOOS=windows CGO_ENABLED=0 build/licences.sh
go list -deps -tags desktop,production,webkit2_41 \
  -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}' . | sort -u | grep . |
  while IFS='|' read -r name dir; do
    files=$(find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' -o -iname 'patents' \) | sort)
    [[ -n $files ]] || { echo "$name has no licence file" >&2; exit 1; }
    list=() # the bash of macOS is from 2007 and has no mapfile
    while IFS= read -r f; do list+=("$f"); done <<< "$files"
    part "$name" "${list[@]}"
  done
for name in preact @preact/signals @preact/signals-core; do
  dir=frontend/node_modules/$name
  part "$name $(sed -nE 's/^ *"version": *"([^"]+)".*/\1/p' "$dir/package.json" | head -1)" "$dir/LICENSE"
done
part "Lobe Icons (brand icons)" build/lobe-icons.txt
echo; line; echo "Simple Icons (brand icons)"; line; echo
echo "CC0 1.0, public domain: https://creativecommons.org/publicdomain/zero/1.0/"
