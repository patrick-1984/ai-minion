#!/usr/bin/env bash
# tray-package.sh GOOS GOARCH [VERSION] [OUTDIR]: builds the desktop tray and
# writes minion-tray-<version>-<goos>-<goarch>.{tar.gz,zip} under OUTDIR
# (dist/tray in the repository by default).
# GOARCH "universal" (darwin only) builds amd64 and arm64 with cgo and joins
# them with lipo; it needs a macOS host. Everything else is a pure Go build.
set -euo pipefail
goos=$1 goarch=$2 v=${3:-dev}
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
out=${4:-"$root/dist/tray"}
mkdir -p -- "$out"
out=$(cd -- "$out" && pwd)
cd "$root"
mod=github.com/patrick-1984/ai-minion
flags="-s -w -X $mod/internal/version.Version=$v"
# Hyphens, not underscores: the asset globs of the headless release
# (minion_*_linux_amd64.tar.gz) must never match a tray archive.
name="minion-tray-${v#v}-${goos}-${goarch}"
stage=$(mktemp -d "$out/.tray-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
dir="$stage/$name"
mkdir "$dir"
if [ "$goos" = darwin ]; then
  # Without a target the cgo build takes the SDK of the runner (macOS 26).
  export MACOSX_DEPLOYMENT_TARGET=13.0
  export CGO_CFLAGS="-mmacosx-version-min=13.0" CGO_LDFLAGS="-mmacosx-version-min=13.0"
  for a in amd64 arm64; do
    CGO_ENABLED=1 GOOS=darwin GOARCH=$a go build -trimpath -ldflags "$flags" -o "$dir/minion-tray.$a" ./cmd/minion-tray
  done
  lipo -create -output "$dir/minion-tray" "$dir/minion-tray.amd64" "$dir/minion-tray.arm64"
  rm "$dir/minion-tray.amd64" "$dir/minion-tray.arm64"
elif [ "$goos" = windows ]; then
  # -H=windowsgui: no console window behind the tray.
  CGO_ENABLED=0 GOOS=windows GOARCH=$goarch go build -trimpath -ldflags "$flags -H=windowsgui" -o "$dir/minion-tray.exe" ./cmd/minion-tray
else
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "$flags" -o "$dir/minion-tray" ./cmd/minion-tray
fi
cp LICENSE "$dir/"
if [ "$goos" = windows ]; then
  (cd "$stage" && zip -qr "$name.zip" "$name")
  mv -f -- "$stage/$name.zip" "$out/"
else
  tar -C "$stage" -czf "$stage/$name.tar.gz" "$name"
  mv -f -- "$stage/$name.tar.gz" "$out/"
fi
ls -l "$out"
