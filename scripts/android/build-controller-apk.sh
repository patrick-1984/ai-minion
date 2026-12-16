#!/usr/bin/env bash
# Assemble and verify the unsigned Minion controller APK (android/controller): a small package with its own UID, no
# shell and no tmux, with the optional paired adb path (device control: the pairing UI, the adb key and the SPAKE2
# library libminion_spake2.so for arm64-v8a and armeabi-v7a, built with the pinned NDK and BoringSSL).
# Usage: build-controller-apk.sh <version> <output.apk>
# Environment: MINION_BORINGSSL_DIR=DIR  offline checkout of the pinned BoringSSL tag (else CMake downloads it)
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
[ "$#" = 2 ] || { echo "usage: $0 <version> <output.apk>" >&2; exit 2; }
version="${1#v}"
output="$(realpath -m -- "$2")"

gradle_extra=(-PminionDeviceControl=true)
if [ -n "${MINION_SPAKE2_HOST_LIB:-}" ]; then gradle_extra+=(-PminionSpake2HostLib="$MINION_SPAKE2_HOST_LIB"); fi
if [ -n "${MINION_BORINGSSL_DIR:-}" ]; then gradle_extra+=(-PminionBoringsslDir="$MINION_BORINGSSL_DIR"); fi
"$root/android/gradlew" --no-daemon --stacktrace -p "$root/android" :controller:testReleaseUnitTest :controller:assembleRelease -PminionVersion="$version" \
  "${gradle_extra[@]}"
apk="$root/android/controller/build/outputs/apk/release/controller-release-unsigned.apk"
"$root/scripts/android/verify-apk.sh" --unsigned --controller "$apk" "$version"
mkdir -p "$(dirname "$output")"
install -m 0644 "$apk" "$output"
