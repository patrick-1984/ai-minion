#!/usr/bin/env bash
# Lists packages for the distribution tmux race shards or the source tmux jobs.
set -euo pipefail
export LC_ALL=C CGO_ENABLED=1
cd -- "$(dirname -- "$0")/.."

usage() {
    echo "Usage: $0 shard <zero-based index> <count> | tmux" >&2
    exit 2
}

fail() {
    echo "race-packages: $*" >&2
    exit 1
}

shard() {
    local index=$1 count=$2 module=$3
    local baseline tagged ranked assigned expected actual
    baseline=$(go list -race -tags tmux ./...)
    tagged=$(go list -race -tags tmux -f '{{.ImportPath}} {{len .TestGoFiles}} {{len .XTestGoFiles}}' ./...)
    [[ -n "$baseline" && -n "$tagged" ]] || fail "go list returned no packages"

    # Use the slowest packages' elapsed times from the v0.35.1 distribution
    # race job (152877546903) as relative weights. Fall back to test file
    # counts for the other packages.
    ranked=$(awk -v module="$module" '
        BEGIN {
            seconds["internal/cli"] = 543
            seconds["internal/hub/accessconv"] = 79
            seconds["internal/hub/api"] = 401
            seconds["internal/hub/audit"] = 131
            seconds["internal/hub/auth/apikey"] = 198
            seconds["internal/hub/auth/local"] = 113
            seconds["internal/hub/auth/oidc"] = 1076
            seconds["internal/hub/hubid"] = 136
            seconds["internal/hub/server"] = 720
            seconds["internal/hub/store"] = 833
            seconds["internal/hub/web"] = 269
            seconds["internal/hub/workers"] = 292
            seconds["internal/identity"] = 317
            seconds["internal/tray"] = 103
            seconds["internal/worker/agent"] = 311
            seconds["test/smoke"] = 122
        }
        {
            package = substr($1, length(module) + 2)
            weight = package in seconds ? seconds[package] : 1 + int(($2 + $3) / 3)
            print weight, $1
        }
    ' <<< "$tagged" | sort -k1,1nr -k2,2)

    # Place the heaviest package on the lightest shard, with stable ties.
    assigned=$(awk -v count="$count" '
        {
            lightest = 0
            for (i = 1; i < count; i++) {
                if (load[i] + 0 < load[lightest] + 0) lightest = i
            }
            load[lightest] += $1
            print lightest, $2
        }
        END { if (NR < count) exit 1 }
    ' <<< "$ranked") || fail "more shards than packages"

    # Compare sorted lists without deduplication to detect drops and repeats.
    expected=$(sort -u <<< "$baseline")
    actual=$(awk '{ print $2 }' <<< "$assigned" | sort)
    if [[ "$actual" != "$expected" ]]; then
        diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") >&2 || true
        fail "race shards must contain every package from go list -race -tags tmux ./... exactly once"
    fi
    awk -v shard_index="$index" '$1 == shard_index { print $2 }' <<< "$assigned" | sort
}

tmux_packages() {
    local helper=$1/internal/testutil/tmuxtest
    local files='{{range .TestGoFiles}}{{.}} {{end}}{{range .XTestGoFiles}}{{.}} {{end}}'
    local test_imports='{{range .TestImports}}{{.}} {{end}}{{range .XTestImports}}{{.}} {{end}}'
    local imports='{{range .Imports}}{{.}} {{end}}'
    local untagged tagged selected
    untagged=$(go list -race -tags= -f "{{.ImportPath}}|$files" ./...)
    tagged=$(go list -race -tags tmux -test -deps -f \
        "{{if not .ForTest}}{{.ImportPath}}|$files|$test_imports|$imports|{{.DepOnly}}{{end}}" ./...)
    [[ -n "$untagged" && -n "$tagged" ]] || fail "go list returned no packages"

    # Tests start private servers via tmuxtest. Follow the normal imports of
    # helper packages reached from tests so a wrapper also counts as a use.
    selected=$(awk -F '|' -v helper="$helper" '
        function uses_fixture(package,   imports, count, i) {
            if (package in fixture) return fixture[package]
            fixture[package] = 0
            count = split(dependencies[package], imports, " ")
            for (i = 1; i <= count; i++) {
                if (uses_fixture(imports[i])) {
                    fixture[package] = 1
                    break
                }
            }
            return fixture[package]
        }
        NR == FNR {
            count = split($2, test_files, " ")
            for (i = 1; i <= count; i++) untagged[$1, test_files[i]] = 1
            next
        }
        !$1 { next }
        {
            count = split($2, test_files, " ")
            for (i = 1; i <= count; i++) {
                if (!(($1, test_files[i]) in untagged)) has_tagged_tests[$1] = 1
            }
            if (count && $5 == "false") tested[$1] = $3
            dependencies[$1] = $4
        }
        END {
            fixture[helper] = 1
            for (package in tested) {
                if (has_tagged_tests[package] || uses_fixture(package)) {
                    print package
                    continue
                }
                count = split(tested[package], imports, " ")
                for (i = 1; i <= count; i++) {
                    if (uses_fixture(imports[i])) {
                        print package
                        break
                    }
                }
            }
        }
    ' <(printf '%s\n' "$untagged") <(printf '%s\n' "$tagged") | sort)
    [[ -n "$selected" ]] || fail "no tmux test packages found"
    printf '%s\n' "$selected"
}

case "${1:-}" in
    shard)
        [[ $# == 3 && $2 =~ ^(0|[1-9][0-9]{0,2})$ && $3 =~ ^[1-9][0-9]{0,2}$ ]] || usage
        (( $2 < $3 )) || usage
        module=$(go list -m)
        shard "$2" "$3" "$module"
        ;;
    tmux)
        [[ $# == 1 ]] || usage
        module=$(go list -m)
        tmux_packages "$module"
        ;;
    *) usage ;;
esac
