#!/usr/bin/env bash
# check-headless.sh: the headless `minion` has no GUI dependency.
#  1. No package outside cmd/minion-tray imports a GUI library (go list -deps),
#     for every release target of minion.
#  2. The linux/arm build of cmd/minion-tray links no GUI library, and the
#     tray workflow and release scripts omit 32-bit ARM.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
gui='fyne.io/systray|ncruces/zenity|godbus/dbus|github.com/getlantern/systray|fyne.io/fyne'

fail=0
for t in linux/amd64 linux/arm64 linux/arm windows/amd64 windows/arm64 darwin/amd64 darwin/arm64; do
  os=${t%/*}; arch=${t#*/}
  # Everything except the tray itself (tests excluded: -test is not set).
  pkgs=$(GOOS=$os GOARCH=$arch GOARM=7 go list ./... | grep -v -e '/cmd/minion-tray$')
  # shellcheck disable=SC2086
  bad=$(GOOS=$os GOARCH=$arch GOARM=7 go list -deps $pkgs | grep -E "$gui" || true)
  if [ -n "$bad" ]; then echo "GUI library in the headless packages ($t):"; echo "$bad"; fail=1; fi
done

bad=$(GOOS=linux GOARCH=arm GOARM=7 go list -deps ./cmd/minion-tray | grep -E "$gui" || true)
if [ -n "$bad" ]; then echo "the linux/arm tray build links a GUI library:"; echo "$bad"; fail=1; fi

# The headless release scripts and `make cross` build cmd/minion.
headless=(.ko.yaml scripts/release/build-worker-*.sh scripts/release/{worker-lib,lib,build-hub-image,build-android-apk}.sh scripts/android/build-native.sh)
if grep -nH 'cmd/minion-tray' "${headless[@]}"; then
  echo "headless release inputs must not build minion-tray"
  fail=1
fi
cross_builds=$(make --no-print-directory -n cross)
if grep -Fq 'cmd/minion-tray' <<< "$cross_builds"; then echo "make cross must not build minion-tray"; fail=1; fi
if grep -nwH -e arm -e armv7 -e GOARM -e goarm .github/workflows/tray.yml scripts/release/build-tray-*.sh |
  grep -vE '^[^:]+:[0-9]+:[[:space:]]*#'; then
  echo "tray jobs must not build for 32-bit ARM"
  fail=1
fi

# Positive control: the tray build does link the GUI libraries (the check above
# would otherwise pass vacuously).
GOOS=linux GOARCH=amd64 go list -deps ./cmd/minion-tray | grep -F 'fyne.io/systray' >/dev/null || { echo "control failed: tray does not link systray"; fail=1; }
exit $fail
