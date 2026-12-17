#!/usr/bin/env bash
set -euo pipefail
if [[ -n ${MINION_FIXTURE_SDK:-} ]]; then
    libdir="$MINION_FIXTURE_SDK/usr/lib/$(dpkg-architecture -qDEB_HOST_MULTIARCH)"
    export LD_LIBRARY_PATH="$libdir${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi

mode="${1:?pass nla or tls}"
state_dir="${2:?pass a fixture state directory}"
port="${3:-0}"
certificate="${4:-first}"
build_dir="${5:?pass the build output directory}"

case "$certificate" in
    first|replacement) ;;
    *) printf '%s\n' 'pass first or replacement for the certificate' >&2; exit 64 ;;
esac
MINION_FIXTURE_PASSWORD="$(< "$state_dir/password")"
export MINION_FIXTURE_PASSWORD
exec "$build_dir/rdp-fixture" "$mode" "$port" "$state_dir/$certificate.crt" \
    "$state_dir/$certificate.key" "$state_dir/sam"
