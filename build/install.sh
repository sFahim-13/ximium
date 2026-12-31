#!/bin/sh
# Installs Ximium on Linux or on a Mac, or brings it up to date.
#   curl -fsSL https://github.com/sFahim-13/ximium/releases/latest/download/install.sh | sh
# With apt, dnf or zypper it installs the package, which asks for your password.
# On other Linux systems it goes into ~/.local, and on a Mac into Applications.
set -eu
from=${XIMIUM_FROM:-https://github.com/sFahim-13/ximium/releases/latest/download}

say() { printf '%s\n' "$*"; }
stop() { say "$*" >&2; exit 1; }
have() { command -v "$1" > /dev/null 2>&1; }
admin() { if [ "$(id -u)" = 0 ]; then "$@"; else sudo "$@"; fi; }

fetch() { # a file of the release
  case $from in
    /*) cp "$from/$1" "$tmp/$1" ;;
    *) if have curl; then curl -fsSL --retry 3 -o "$tmp/$1" "$from/$1"; else wget -qO "$tmp/$1" "$from/$1"; fi ;;
  esac || stop "$1 could not be downloaded."
}

get() { # a file of the release, checked against its list of checksums
  say "Getting $1"
  fetch "$1"
  fetch SHA256SUMS
  want=$(awk -v f="$1" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
  is=$(if have sha256sum; then sha256sum "$tmp/$1"; else shasum -a 256 "$tmp/$1"; fi | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$is" ] || stop "$1 arrived damaged. Try again."
}

mac() {
  [ "$(sw_vers -productVersion | cut -d. -f1)" -ge 13 ] || stop "Ximium needs macOS 13 or newer."
  get Ximium-mac.dmg
  hdiutil attach -quiet -nobrowse -readonly -mountpoint "$tmp/disk" "$tmp/Ximium-mac.dmg"
  apps=/Applications
  [ -w "$apps" ] || { apps=$HOME/Applications; mkdir -p "$apps"; }
  if pgrep -xq Ximium; then
    osascript -e 'tell application id "com.ximworks.ximium" to quit' > /dev/null 2>&1 || true
    n=0; while pgrep -xq Ximium; do n=$((n + 1)); [ $n -lt 40 ] || stop "Close Ximium first, then try again."; sleep 0.25; done
  fi
  rm -rf "$apps/Ximium.app.new"
  ditto "$tmp/disk/Ximium.app" "$apps/Ximium.app.new"
  hdiutil detach -quiet "$tmp/disk" || true
  rm -rf "$apps/Ximium.app"
  mv "$apps/Ximium.app.new" "$apps/Ximium.app"
  say "Ximium is in $apps."
  [ -n "${XIMIUM_QUIET:-}" ] || open "$apps/Ximium.app"
}

linux() {
  case $(uname -m) in
    x86_64 | amd64) name=Ximium-linux-x64 ;;
    aarch64 | arm64) name=Ximium-linux-arm64 ;;
    *) stop "Ximium is not made for this kind of processor yet." ;;
  esac
  chmod 755 "$tmp" # apt reads the package as a user of its own
  if have apt-get; then
    get $name.deb
    admin apt-get install -y "$tmp/$name.deb" || { admin apt-get update && admin apt-get install -y "$tmp/$name.deb"; }
  elif have dnf; then
    get $name.rpm
    admin dnf install -y "$tmp/$name.rpm"
  elif have zypper; then
    get $name.rpm
    admin zypper --non-interactive install --allow-unsigned-rpm "$tmp/$name.rpm"
  else
    get $name.tar.gz
    tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
    home "$tmp/ximium"
    return
  fi
  say 'Ximium is installed. It is in the menu of your programs, and the command is "ximium".'
}

home() { # copies the unpacked files into ~/.local
  mkdir -p "$HOME/.local/bin" "$HOME/.local/share"
  rm -f "$HOME/.local/bin/ximium"
  cp "$1/bin/ximium" "$HOME/.local/bin/"
  cp -R "$1/share/." "$HOME/.local/share/"
  sed "s|^Exec=.*|Exec=\"$HOME/.local/bin/ximium\"|" "$1/share/applications/ximium.desktop" > "$HOME/.local/share/applications/ximium.desktop"
  if have update-desktop-database; then update-desktop-database -q "$HOME/.local/share/applications" || true; fi
  if have ldd && ldd "$HOME/.local/bin/ximium" | grep -q 'not found'; then
    say "Ximium also needs GTK 3 and WebKitGTK 4.1. On Arch Linux: sudo pacman -S gtk3 webkit2gtk-4.1"
  fi
  say "Ximium is in ~/.local/bin and in the menu of your programs."
}

main() {
  case ${0##*/} in
    install.sh) here=$(cd "$(dirname "$0")" && pwd); if [ -x "$here/bin/ximium" ]; then home "$here"; return; fi ;;
  esac
  tmp=$(mktemp -d)
  trap 'if [ -d "$tmp/disk" ]; then hdiutil detach -quiet "$tmp/disk" 2> /dev/null || true; fi; rm -rf "$tmp"' EXIT
  case $(uname -s) in
    Darwin) mac ;;
    Linux) linux ;;
    *) stop "This is for Linux and Mac. For Windows there is Ximium-setup.exe." ;;
  esac
}

main # at the very end, so that half a download does nothing
