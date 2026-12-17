#!/usr/bin/env bash
set -euo pipefail
if [[ -n ${MINION_FIXTURE_SDK:-} ]]; then
    libdir="$MINION_FIXTURE_SDK/usr/lib/$(dpkg-architecture -qDEB_HOST_MULTIARCH)"
    export LD_LIBRARY_PATH="$libdir${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi
umask 077

state_dir="${1:?pass a new isolated fixture state directory}"
build_dir="${2:?pass the build output directory}"
mkdir -- "$state_dir"

openssl rand -hex 24 > "$state_dir/password"
for name in first replacement; do
    openssl req -x509 -newkey rsa:2048 -nodes -days 2 -sha256 -batch \
        -subj '/CN=Minion RDP loopback fixture' -addext 'subjectAltName=IP:127.0.0.1' \
        -keyout "$state_dir/$name.key" -out "$state_dir/$name.crt" 2>/dev/null
done
MINION_FIXTURE_PASSWORD="$(< "$state_dir/password")" "$build_dir/rdp-fixture" sam "$state_dir/sam"
