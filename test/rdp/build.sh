#!/usr/bin/env bash
set -euo pipefail

fixture_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
build_dir="${1:?pass a build output directory}"
mkdir -p "$build_dir"

flags=()
if [[ -n ${MINION_FIXTURE_SDK:-} ]]; then
    triplet="$(dpkg-architecture -qDEB_HOST_MULTIARCH)"
    libdir="$MINION_FIXTURE_SDK/usr/lib/$triplet"
    export PKG_CONFIG_PATH="$libdir/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
    flags+=("-Wl,-rpath-link,$libdir" "-Wl,-rpath,$libdir")
fi

read -r -a cflags <<< "$(pkg-config --cflags freerdp-server3)"
read -r -a libraries <<< "$(pkg-config --libs freerdp-server3)"
"${CC:-cc}" -std=c17 -O2 -Wall -Wextra -Werror -Wno-deprecated-declarations "${cflags[@]}" "$fixture_dir/server.c" \
    "${flags[@]}" "${libraries[@]}" -o "$build_dir/rdp-fixture"
