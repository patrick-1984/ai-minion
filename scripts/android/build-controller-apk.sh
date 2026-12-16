#!/usr/bin/env bash
# Assemble and verify the unsigned Minion controller APK (android/controller): a small package with its own UID,
# no native code, no shell and no tmux. It needs no native build.
# Usage: build-controller-apk.sh <version> <output.apk>
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
[ "$#" = 2 ] || { echo "usage: $0 <version> <output.apk>" >&2; exit 2; }
version="${1#v}"
output="$(realpath -m -- "$2")"

"$root/android/gradlew" --no-daemon --stacktrace -p "$root/android" :controller:assembleRelease -PminionVersion="$version"
apk="$root/android/controller/build/outputs/apk/release/controller-release-unsigned.apk"
"$root/scripts/android/verify-apk.sh" --unsigned --controller "$apk" "$version"
mkdir -p "$(dirname "$output")"
install -m 0644 "$apk" "$output"
