#!/bin/sh
# Checks that the Makefile notices a removed vendored file: in a scratch copy of the core and this directory it builds
# the Worker and the tests, removes a vendored source that the core includes, and expects the next build to fail
# instead of reusing the old binaries. Run from anywhere: sh clients/linux/deps_test.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/clients"
cp -R "$here/../core" "$work/clients/core"
cp -R "$here" "$work/clients/linux"
rm -rf "$work/clients/linux/build" "$work/clients/linux/build-tls"
make -s -C "$work/clients/linux" all tests REPO="$here/../.." >/dev/null
# Nothing changed: a second build keeps the binaries.
before=$(ls -l --time-style=full-iso "$work/clients/linux/build/"*)
sleep 1
make -s -C "$work/clients/linux" all tests REPO="$here/../.." >/dev/null
[ "$before" = "$(ls -l --time-style=full-iso "$work/clients/linux/build/"*)" ] || { echo "FAIL: a build without changes built again"; exit 1; }
rm "$work/clients/core/third_party/mlkem-native/mlkem/src/kem.c"
if make -s -C "$work/clients/linux" all tests REPO="$here/../.." >/dev/null 2>&1; then
	echo "FAIL: the build passed after a vendored file was removed"
	exit 1
fi
echo "ok: a removed vendored file fails the build"
