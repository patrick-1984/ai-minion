#!/usr/bin/env bash
set -euo pipefail
umask 077

fixture_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_dir="$(cd -- "$fixture_dir/../.." && pwd)"
run_dir="$(mktemp -d "${TMPDIR:-/tmp}/minion-rdp-fixture.XXXXXXXX")"
server_pid=
stop_server() {
    if [[ -n $server_pid ]]; then
        kill "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
        server_pid=
    fi
}
cleanup() {
    stop_server
    rm -rf -- "$run_dir"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ -n ${MINION_FIXTURE_SDK:-} ]]; then
    libdir="$MINION_FIXTURE_SDK/usr/lib/$(dpkg-architecture -qDEB_HOST_MULTIARCH)"
    export LD_LIBRARY_PATH="$libdir${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi
export XDG_CONFIG_HOME="$run_dir/config"
export XDG_CACHE_HOME="$run_dir/cache"
export XDG_DATA_HOME="$run_dir/data"

build_dir="$run_dir/build"
state_dir="$run_dir/state"
"$fixture_dir/build.sh" "$build_dir"
"$fixture_dir/prepare.sh" "$state_dir" "$build_dir"

diagnostics() {
    grep -Ex 'ready [0-9]+|authenticated|closed|frame|mouse|key|unicode|supplementary|wheel-positive|wheel-negative|mouse-up|clipboard|clipboard-nontext|clipboard-empty|clipboard-changed|gfx|gfx-ack' "$1" || true
}

run_case() {
    local mode=$1 use_gfx=$2 no_clipboard=$3 certificate=$4 requested_port=$5 clip_states=${6:-}
    local ready='' log="$run_dir/$mode-$use_gfx-$no_clipboard-$certificate-${clip_states:-normal}.log"
    test_port=
    MINION_FIXTURE_GFX="$use_gfx" MINION_FIXTURE_NO_CLIPBOARD="$no_clipboard" MINION_FIXTURE_DESTINATION=0 \
        MINION_RDP_FIXTURE_CLIP_STATES="$clip_states" \
        "$fixture_dir/serve.sh" "$mode" "$state_dir" "$requested_port" "$certificate" "$build_dir" \
        > "$log" 2>&1 &
    server_pid=$!
    for _ in {1..100}; do
        if [[ -s $log ]] && IFS=' ' read -r ready test_port < "$log" &&
            [[ $ready == ready && $test_port =~ ^[0-9]+$ ]]; then
            break
        fi
        if ! kill -0 "$server_pid" 2>/dev/null; then
            break
        fi
        sleep 0.02
    done
    if [[ $ready != ready || ! $test_port =~ ^[0-9]+$ ]]; then
        printf '%s\n' 'fixture_start_failed' >&2
        diagnostics "$log"
        return 1
    fi

    printf 'fixture_mode=%s gfx=%s clipboard_disabled=%s certificate=%s clipboard_states=%s\n' \
        "$mode" "$use_gfx" "$no_clipboard" "$certificate" "${clip_states:-normal}"
    local status=0
    (
        cd -- "$repo_dir"
        if [[ $certificate == replacement ]]; then
            export MINION_RDP_FIXTURE_PREVIOUS_CERT_FILE="$state_dir/first.crt"
        else
            unset MINION_RDP_FIXTURE_PREVIOUS_CERT_FILE
        fi
        if [[ $no_clipboard == 1 ]]; then
            export MINION_FIXTURE_NO_CLIPBOARD=1
        else
            unset MINION_FIXTURE_NO_CLIPBOARD
        fi
        MINION_RDP_FIXTURE_ADDR="127.0.0.1:$test_port" \
            MINION_RDP_FIXTURE_SECURITY="$mode" \
            MINION_RDP_FIXTURE_PASSWORD_FILE="$state_dir/password" \
            MINION_RDP_FIXTURE_EXTENDED_POINTER=1 MINION_RDP_FIXTURE_CLIP_STATES="$clip_states" \
            go test -race -count=1 -run '^TestLoopbackDesktop$' ./internal/desktop/rdpclient
    ) || status=$?
    stop_server
    if grep -Fqf "$state_dir/password" "$log"; then
        printf '%s\n' 'fixture_output_disclosure' >&2
        return 1
    fi
    if (( status != 0 )); then
        diagnostics "$log"
        return "$status"
    fi
    if [[ $(grep -Fxc 'authenticated' "$log") != 1 ]]; then
        printf '%s\n' 'fixture_authentication_count_invalid' >&2
        diagnostics "$log"
        return 1
    fi
    local expected=(frame mouse key unicode supplementary wheel-positive wheel-negative mouse-up)
    if [[ $use_gfx == 1 ]]; then
        expected+=(gfx gfx-ack)
    fi
    if [[ $no_clipboard == 0 ]]; then
        expected+=(clipboard)
        if [[ -n $clip_states ]]; then
            expected+=("clipboard-$clip_states" clipboard-changed)
        fi
    elif grep -Fxq 'clipboard' "$log"; then
        printf '%s\n' 'fixture_clipboard_disabled_check_failed' >&2
        return 1
    fi
    local event
    for event in "${expected[@]}"; do
        if ! grep -Fxq "$event" "$log"; then
            printf 'fixture_event_missing=%s\n' "$event" >&2
            diagnostics "$log"
            return 1
        fi
    done
}

run_case tls 0 0 first 0
run_case tls 0 0 replacement "$test_port"
run_case nla 0 1 first 0
run_case nla 1 0 first 0
run_case tls 0 0 first 0 nontext
run_case tls 0 0 first 0 empty
