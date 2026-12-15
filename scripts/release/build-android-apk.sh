#!/usr/bin/env bash
# Usage: build-android-apk.sh VERSION OUTDIR
# Build the native runtimes and the unsigned universal APK using the pinned SDK.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"

stage=$(mktemp -d "$release_out/.android-apk-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
"$release_root/scripts/android/build-native.sh" --fetch-ndk --out "$stage/native" --version "$release_version"
"$release_root/scripts/android/build-apk.sh" "$release_version" "$stage/native" \
  "$release_out/minion-android-${release_version#v}-unsigned.apk"
