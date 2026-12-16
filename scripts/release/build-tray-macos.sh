#!/usr/bin/env bash
# Usage: build-tray-macos.sh VERSION OUTDIR
# Build and verify the universal macOS tray archive on a macOS host.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"

stage=$(mktemp -d "$release_out/.tray-macos-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
"$release_root/scripts/tray-package.sh" darwin universal "$release_version" "$stage"
name="minion-tray-${release_version#v}-darwin-universal"
tar -xzf "$stage/$name.tar.gz" -C "$stage"
binary="$stage/$name/minion-tray"
archs=$(lipo -archs "$binary")
for arch in x86_64 arm64; do
  grep -qw "$arch" <<<"$archs" || release_die "macOS tray is missing $arch (found: $archs)"
  minos=$(otool -arch "$arch" -l "$binary" | awk '/LC_BUILD_VERSION/ {found=1} found && /minos/ {print $2; found=0}')
  [ "$minos" = 13.0 ] || release_die "macOS tray $arch has unexpected deployment target: $minos"
done
actual=$("$binary" --version)
[ "$actual" = "minion-tray $release_version" ] || release_die "unexpected tray version: $actual"
mv -f -- "$stage/$name.tar.gz" "$release_out/"
