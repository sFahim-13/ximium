#!/usr/bin/env bash
# Builds Ximium for Linux, on Linux: a .deb, a .rpm and a .tar.gz for this
# computer's processor. Needs Go, Node, libgtk-3-dev and libwebkit2gtk-4.1-dev.
# Usage: build/linux.sh <version> <out folder>
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version}; out=${2:?out folder}
arch=$(go env GOARCH); name=Ximium-linux-${arch/amd64/x64}
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
find frontend/dist/assets -type f -delete 2>/dev/null || true
(cd frontend && npm run build --silent)

usr=$work/ximium
install -d "$usr"/{bin,share/{applications,metainfo,doc/ximium,icons/hicolor/scalable/apps}}
go build -trimpath -tags desktop,production,webkit2_41 -ldflags "-w -s -X ximium/internal/app.Version=$version" -o "$usr/bin/ximium" .
install -m 644 build/linux/ximium.desktop "$usr/share/applications/"
sed "s/@VERSION@/$version/; s/@DATE@/$(date -u +%F)/" build/linux/metainfo.xml > "$usr/share/metainfo/com.ximworks.ximium.metainfo.xml"
for n in 16 24 32 48 64 128 256; do install -Dm 644 "winres/icon$n.png" "$usr/share/icons/hicolor/${n}x$n/apps/ximium.png"; done
install -m 644 build/icon/ximium.svg "$usr/share/icons/hicolor/scalable/apps/ximium.svg"
build/licences.sh > "$usr/share/doc/ximium/copyright"

sed "s|@ARCH@|$arch|; s|@VERSION@|$version|; s|@OUT@|$work|" build/linux/nfpm.yaml > "$work/nfpm.yaml"
for kind in deb rpm; do
  go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2 package --config "$work/nfpm.yaml" --packager $kind --target "$out/$name.$kind"
done
install -m 755 build/install.sh "$usr/install.sh"
tar -C "$work" --owner 0 --group 0 -czf "$out/$name.tar.gz" ximium
ls -l "$out"
