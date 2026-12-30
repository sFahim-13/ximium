#!/usr/bin/env bash
# Builds Yapp.exe and its setup program from Linux.
# Needs Go, Node, go-winres and NSIS. Usage: build/build.sh <version> <out folder>
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version}; out=${2:?out folder}
mkdir -p "$out"
find frontend/dist/assets -type f -delete 2>/dev/null || true
(cd frontend && npm run build --silent)
go-winres make --in winres/winres.json --out rsrc --arch amd64 --file-version "$version" --product-version "$version"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags desktop,production \
  -ldflags "-w -s -H windowsgui -X yapp/internal/app.Version=$version" -o "$out/Yapp.exe" .
if command -v makensis > /dev/null; then
  makensis -V2 -DVERSION="$version" -DEXE="$(realpath "$out/Yapp.exe")" -DOUT="$(realpath "$out")/Yapp-setup.exe" build/setup.nsi
fi
ls -l "$out"
