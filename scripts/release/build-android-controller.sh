#!/usr/bin/env bash
# Usage: build-android-controller.sh VERSION OUTDIR
# Build the unsigned Minion controller APK (no native build needed) using the pinned SDK.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"
"$release_root/scripts/android/build-controller-apk.sh" "$release_version" \
  "$release_out/minion-android-controller-${release_version#v}-unsigned.apk"
