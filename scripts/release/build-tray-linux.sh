#!/usr/bin/env bash
# Usage: build-tray-linux.sh VERSION OUTDIR
# Build the amd64 and arm64 Linux tray archives. Verify the amd64 version on a native host.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"

stage=$(mktemp -d "$release_out/.tray-linux-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
for arch in amd64 arm64; do
  "$release_root/scripts/tray-package.sh" linux "$arch" "$release_version" "$stage"
done
if [ "$(uname -sm)" = 'Linux x86_64' ]; then
  name="minion-tray-${release_version#v}-linux-amd64"
  tar -xzf "$stage/$name.tar.gz" -C "$stage"
  actual=$("$stage/$name/minion-tray" --version)
  [ "$actual" = "minion-tray $release_version" ] || release_die "unexpected tray version: $actual"
fi
mv -f -- "$stage/"*.tar.gz "$release_out/"
