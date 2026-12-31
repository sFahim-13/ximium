#!/usr/bin/env bash
# Builds Ximium for Mac, on a Mac: a disk image with one app for both kinds of
# processor. Needs Go, Node, Python and Apple's Command Line Tools.
# Usage: build/mac.sh <version> <out folder>
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version}; out=${2:?out folder}
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
find frontend/dist/assets -type f -delete 2>/dev/null || true
(cd frontend && npm run build --silent)

app=$work/Ximium.app
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS="-framework UniformTypeIdentifiers -mmacosx-version-min=13.0"
for arch in arm64 amd64; do
  GOARCH=$arch go build -trimpath -tags desktop,production -ldflags "-w -s -X ximium/internal/app.Version=$version" -o "$work/$arch" .
done
lipo -create -output "$app/Contents/MacOS/Ximium" "$work/arm64" "$work/amd64"
sed "s/@VERSION@/$version/" build/mac/Info.plist > "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
cp build/mac/ximium.icns "$app/Contents/Resources/"
build/licences.sh > "$app/Contents/Resources/licences.txt"
# Without a paid Apple account the app has no maker that macOS knows. This only
# seals it, which processors made by Apple insist on.
codesign --force --sign - "$app"
codesign --verify --strict --verbose=2 "$app"

python3 -m venv "$work/py"
"$work/py/bin/pip" install --quiet dmgbuild==1.6.7
rm -f "$out/Ximium-mac.dmg"
"$work/py/bin/dmgbuild" -s build/mac/disk.py -D app="$app" Ximium "$out/Ximium-mac.dmg"
ls -l "$out"
