#!/usr/bin/env bash
# Usage: build-tray-windows.sh VERSION OUTDIR
# Build the amd64 and arm64 Windows tray archives.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"

stage=$(mktemp -d "$release_out/.tray-windows-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
for arch in amd64 arm64; do
  "$release_root/scripts/tray-package.sh" windows "$arch" "$release_version" "$stage"
done
mv -f -- "$stage/"*.zip "$release_out/"
