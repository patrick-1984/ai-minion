#!/usr/bin/env bash
# lint-negative.sh: proves that the depguard rules of .golangci.yml reject
# forbidden imports (AD-1). It copies the repository to a scratch directory,
# batches the fixtures by build context and checks that golangci-lint reports
# the expected depguard rule at each forbidden import's own file.
# Every rule family is exercised: the Hub/Worker separation, the shared
# kernel (including internal/testutil and the kernel edges) and each library
# of the allow-list (cobra, SQLite, yamux, websocket, go-oidc, oauth2, argon2,
# MCP SDK, kardianos/service, go-pty, sigstore-go). Positive controls prove
# that each library stays allowed in its owner package.
#
# A library that go.mod already requires is used as it is (its real packages
# and the repository's own replace directives stay), so real code that uses
# its API keeps typechecking. Only a library that go.mod does not require (yet)
# is replaced in the scratch copy by a local stub module. No fixture package or
# stub is added to the repository itself.
#
# Usage: scripts/lint-negative.sh [path-to-golangci-lint]
set -euo pipefail

lint="${1:-${GOLANGCI_LINT:-golangci-lint}}"
repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
mod="github.com/patrick-1984/ai-minion"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Scratch copy without VCS data and build output.
mkdir "$tmp/repo"
(cd "$repo" && tar --exclude=.git --exclude=./bin --exclude=./dist -cf - .) | tar -xf - -C "$tmp/repo"
cd "$tmp/repo"
# The scratch go.mod may need go.sum and indirect requirement updates once a
# fixture imports a module that is only a transitive dependency of the repository.
export GOFLAGS="${GOFLAGS:+$GOFLAGS }-mod=mod"

# required <module>: true when go.mod already requires the module (a block
# line "<module> <version>" or a "require <module> <version>" line)
required() {
  awk -v m="$1" '$1 == m || ($1 == "require" && $2 == m) { found = 1 } END { exit !found }' go.mod
}

# stub <module> <version> [<subpath> <package name>]...
# Creates a local stub module and wires it into the scratch go.mod, unless
# go.mod already requires the module: the real module and the repository's own
# replace directives are never replaced. The module root gets one file; every
# <subpath> <package name> pair gets a subpackage.
stubn=0
stub() {
  local m="$1" ver="$2" dir real
  shift 2
  if required "$m"; then
    echo "lint-negative: $m is required by go.mod, using the real module"
    return
  fi
  if real="$(go list -m -f '{{.Version}}' "$m" 2>/dev/null)" && [ -n "$real" ]; then
    # A transitive dependency (for example oauth2 through sigstore-go): the
    # real module must be used, a stub would hide packages that the module
    # graph needs. Make the requirement direct in the scratch go.mod.
    echo "lint-negative: $m is in the module graph ($real), using the real module"
    go mod edit -require="$m@$real"
    return
  fi
  stubn=$((stubn + 1))
  dir="zz-stubs/s$stubn"
  mkdir -p "$dir"
  printf 'module %s\n\ngo 1.27\n' "$m" >"$dir/go.mod"
  printf 'package %s\n' "$(basename "${m%/v[0-9]*}" | tr -cd 'a-z0-9')" >"$dir/stub.go"
  while [ "$#" -ge 2 ]; do
    mkdir -p "$dir/$1"
    printf 'package %s\n' "$2" >"$dir/$1/stub.go"
    shift 2
  done
  go mod edit -require="$m@$ver" -replace="$m=./$dir"
}
v0=v0.0.0-00010101000000-000000000000
stub github.com/hashicorp/yamux "$v0"
stub github.com/coder/websocket "$v0"
stub modernc.org/sqlite "$v0"
stub github.com/coreos/go-oidc/v3 v3.0.0-00010101000000-000000000000 oidc oidc
stub golang.org/x/oauth2 "$v0"
stub golang.org/x/crypto "$v0" argon2 argon2
stub github.com/modelcontextprotocol/go-sdk "$v0"
stub github.com/kardianos/service "$v0"
stub github.com/aymanbagabas/go-pty "$v0"
stub github.com/sigstore/sigstore-go "$v0"
stub github.com/Microsoft/go-winio "$v0"

# The clean, full-repository release matrix runs in make lint. Here each context
# lints only the packages with fixtures and checks every reported diagnostic.
tags="tmux,e2e"

# A module the repository requires must keep its real API.
while IFS= read -r m; do
  if grep -Eq "^(replace )?[[:space:]]*${m//./\\.}( [^ ]+)? => \./zz-stubs/" go.mod; then
    echo "lint-negative: FAIL: the required module $m is replaced by a stub in the scratch copy" >&2
    exit 1
  fi
done < <(awk '$1 ~ /\./ && $2 ~ /^v[0-9]/ { print $1 }' "$repo/go.mod")

fixture_number=0
# Stage uniquely named fixtures outside the scratch module until their context
# runs. Two kernel rules may legitimately report the same forbidden import.
fixture() {
  local name="$1" dir="$2" imp="$3" rule="$4" code="$5" os="$6" arch="$7" tag="$8"
  local suffix="" batch="$tmp/fixtures/${os:-linux}/${arch:-amd64}" file import_prefix="_ "
  [ -z "$tag" ] || suffix="_tag"
  [ -z "$os" ] || suffix="${suffix}_$os"
  [ -z "$arch" ] || suffix="${suffix}_$arch"
  fixture_number=$((fixture_number + 1))
  file="internal/$dir/zz_depguard_$fixture_number$suffix.go"
  mkdir -p "$batch/internal/$dir"
  {
    [ -z "$tag" ] || printf '//go:build %s\n\n' "$tag"
    [ -z "$code" ] || import_prefix=""
    printf 'package %s\n\nimport %s"%s"\n' "${dir##*/}" "$import_prefix" "$imp"
    [ -z "$code" ] || printf '\n%s\n' "$code"
  } >"$batch/$file"
  printf '%s\t%s\t%s\t%s\n' "$file" "$imp" "$rule" "$name" >>"$batch/expect"
}

# case_ <name> <dir under internal/> <imported package> <expected rule> [goos [goarch [tag]]]
case_() {
  fixture "$1" "$2" "$3" "$4" "" "${5:-}" "${6:-}" "${7:-}"
}

# allowed_ <name> <dir under internal/> <imported package> [<code> [<goos>]]:
allowed_() {
  fixture "$1" "$2" "$3" - "${4:-}" "${5:-}" "" ""
}

# Packages whose names merely start with the name of a kernel package: the
# kernel allow-list matches exactly ("$"), so they stay non-kernel and denied.
for p in configloader protox; do
  mkdir -p "internal/$p"
  printf 'package %s\n' "$p" >"internal/$p/doc.go"
done

# Hub and Worker meet only on the wire.
case_ "hub imports worker" hub/api "$mod/internal/worker/store" hub-not-worker
case_ "worker imports hub" worker/agent "$mod/internal/hub/store" worker-not-hub

# Shared kernel.
case_ "kernel imports non-kernel (config -> transport)" config "$mod/internal/transport" kernel-is-closed
case_ "kernel imports non-kernel (identity -> hub/httpbody)" identity "$mod/internal/hub/httpbody" kernel-is-closed
case_ "kernel imports non-kernel (version -> hub/store)" version "$mod/internal/hub/store" kernel-is-closed
case_ "kernel imports testutil (config -> testutil/tmuxtest)" config "$mod/internal/testutil/tmuxtest" kernel-is-closed
case_ "kernel imports another kernel package (config -> version)" config "$mod/internal/version" kernel-edges-config
case_ "kernel imports another kernel package (ops -> identity)" ops "$mod/internal/identity" kernel-edges-ops
case_ "kernel imports a package named like a kernel package (config -> configloader)" config "$mod/internal/configloader" kernel-is-closed
case_ "kernel edge admits only its own package (config -> configloader)" config "$mod/internal/configloader" kernel-edges-config
case_ "kernel imports a package named like a kernel package (ops -> protox)" ops "$mod/internal/protox" kernel-is-closed
case_ "kernel edge admits only its own package (ops -> protox)" ops "$mod/internal/protox" kernel-edges-ops
allowed_ "ops -> proto" ops "$mod/internal/proto"

# Library allow-list: one owner per library.
case_ "cobra in proto" proto github.com/spf13/cobra lib-cobra
case_ "SQLite driver in cli" cli modernc.org/sqlite lib-sqlite
case_ "yamux in cli" cli github.com/hashicorp/yamux lib-transport
case_ "websocket in cli" cli github.com/coder/websocket lib-transport
case_ "go-oidc in cli" cli github.com/coreos/go-oidc/v3/oidc lib-oidc
case_ "oauth2 in cli" cli golang.org/x/oauth2 lib-oidc
case_ "argon2 in cli" cli golang.org/x/crypto/argon2 lib-argon2
case_ "MCP SDK in cli" cli github.com/modelcontextprotocol/go-sdk/mcp lib-mcp
case_ "kardianos/service in cli" cli github.com/kardianos/service lib-service
case_ "go-pty in cli" cli github.com/aymanbagabas/go-pty lib-pty
case_ "sigstore-go in cli" cli github.com/sigstore/sigstore-go/pkg/root lib-sigstore
case_ "klauspost/compress in cli" cli github.com/klauspost/compress/zstd lib-compress
case_ "OpenTelemetry SDK in cli" cli go.opentelemetry.io/otel/sdk/log lib-otel
case_ "logr in hub/server" hub/server github.com/go-logr/logr lib-otel
# go-winio has one importer, worker/localapi (AD-1): the client dials through
# localapi.DialContext. The library only builds on Windows.
case_ "go-winio in cli" cli github.com/Microsoft/go-winio lib-winio windows
case_ "go-winio in client" client github.com/Microsoft/go-winio lib-winio windows

# Platform-specific files are checked in the build context of their platform.
case_ "cobra in a windows-only file of conpty" worker/term/conpty github.com/spf13/cobra lib-cobra windows
case_ "hub imports worker in a darwin-only file" hub/api "$mod/internal/worker/store" hub-not-worker darwin

# Build tags and architectures: the files behind the tmux and e2e tags and the
# architecture-specific files are linted as well.
case_ "hub imports worker behind the tmux tag" hub/api "$mod/internal/worker/store" hub-not-worker "" "" tmux
case_ "hub imports worker behind the e2e tag" hub/api "$mod/internal/worker/store" hub-not-worker "" "" e2e
case_ "cobra in an arm64-only file of proto" proto github.com/spf13/cobra lib-cobra linux arm64
case_ "yamux in a windows/arm64-only file of cli" cli github.com/hashicorp/yamux lib-transport windows arm64
case_ "worker imports hub in a linux/arm-only file" worker/agent "$mod/internal/hub/store" worker-not-hub linux arm

# Positive controls: every library stays allowed in its owner package.
allowed_ "cobra in cli" cli github.com/spf13/cobra
allowed_ "SQLite driver in hub/store" hub/store modernc.org/sqlite
allowed_ "SQLite driver in worker/store" worker/store modernc.org/sqlite
allowed_ "yamux in transport" transport github.com/hashicorp/yamux
allowed_ "websocket in transport" transport github.com/coder/websocket

# Regression (issue 4): a library that go.mod requires is the real module, so
# real API use in its owner package typechecks and stays clean.
allowed_ "real yamux API in transport" transport github.com/hashicorp/yamux 'var _ = yamux.DefaultConfig'
allowed_ "real chacha20poly1305 API in transport" transport golang.org/x/crypto/chacha20poly1305 'var _ = chacha20poly1305.NewX'
allowed_ "real websocket API in transport" transport github.com/coder/websocket 'var _ = websocket.Dial'
allowed_ "go-oidc in hub/auth/oidc" hub/auth/oidc github.com/coreos/go-oidc/v3/oidc
allowed_ "oauth2 in hub/auth/oidc" hub/auth/oidc golang.org/x/oauth2
allowed_ "argon2 in hub/auth/local" hub/auth/local golang.org/x/crypto/argon2
allowed_ "MCP SDK in mcp" mcp github.com/modelcontextprotocol/go-sdk/mcp
allowed_ "kardianos/service in worker/service" worker/service github.com/kardianos/service
allowed_ "go-pty in worker/term/conpty" worker/term/conpty github.com/aymanbagabas/go-pty
allowed_ "sigstore-go in version" version github.com/sigstore/sigstore-go/pkg/root
allowed_ "go-winio in worker/localapi" worker/localapi github.com/Microsoft/go-winio "" windows

# Check JSON so a finding in one fixture cannot satisfy a different fixture's
# assertion, and verify that Go actually selected each allowed fixture.
check_findings() {
  perl -MJSON::PP - "$1" "$tmp/active" "$tmp/issues.json" <<'PERL'
use strict;
use warnings;

open my $expected, '<', shift @ARGV or die $!;
my (%fixtures, @files);
while (<$expected>) {
    chomp;
    my ($file, $import, $rule, $name) = split /\t/, $_, 4;
    $fixtures{$file} = [$import, $rule, $name];
    push @files, $file;
}
open my $active, '<', shift @ARGV or die $!;
my %active = map { chomp; $_ => 1 } <$active>;
open my $issues, '<', shift @ARGV or die $!;
my $report = decode_json(do { local $/; <$issues> });

my (%seen, %rejected, $failed);
for my $issue (@{$report->{Issues} // []}) {
    my $file = $issue->{Pos}{Filename};
    my ($import, $rule) = @{$fixtures{$file} // []};
    my $message = $issue->{Text};
    if (defined $rule && $rule ne '-' && $issue->{FromLinter} eq 'depguard'
            && $message =~ /^import '\Q$import\E' is not allowed from list '([^']+)'/) {
        $seen{$file} = 1 if $1 eq $rule;
        next;
    }
    warn "lint-negative: unexpected $issue->{FromLinter} finding in $file: $message\n";
    $rejected{$file} = 1;
    $failed = 1;
}

for my $file (@files) {
    next if $rejected{$file};
    my ($import, $rule, $name) = @{$fixtures{$file}};
    if ($rule eq '-' && !$active{"$ENV{PWD}/$file"}) {
        warn "lint-negative: FAIL: $name fixture was not loaded ($file)\n";
    } elsif ($rule ne '-' && !$seen{$file}) {
        warn "lint-negative: FAIL: $name lacks depguard rule '$rule' ($file)\n";
    } else {
        print "lint-negative: ok: $name ", $rule eq '-' ? "is allowed\n" : "($rule)\n";
        next;
    }
    $failed = 1;
}
exit($failed // 0);
PERL
}

fail=0
for batch in "$tmp"/fixtures/*/*; do
  arch="${batch##*/}"
  os="${batch%/*}"
  os="${os##*/}"
  cp -R "$batch/internal" .
  paths="$(cut -f1 "$batch/expect" | sed -E 's|/[^/]+$||;s|^|./|' | LC_ALL=C sort -u)"
  packages=()
  while IFS= read -r path; do packages+=("$path"); done <<<"$paths"
  fast_only=true
  : >"$tmp/active"
  if grep -Fq $'\t-\t' "$batch/expect"; then
    fast_only=false
    GOOS="$os" GOARCH="$arch" go list -tags "$tags" \
      -f '{{range .GoFiles}}{{$.Dir}}/{{.}}{{"\n"}}{{end}}' "${packages[@]}" >"$tmp/active"
  fi
  echo "lint-negative: GOOS=$os GOARCH=$arch tags=$tags"
  # Positive controls need the type-checking linters for their real API calls.
  # The other batches only need the fast linters enabled by the configuration.
  GOOS="$os" GOARCH="$arch" "$lint" run --config .golangci.yml --build-tags "$tags" \
    --fast-only="$fast_only" --max-issues-per-linter=0 --max-same-issues=0 --issues-exit-code=0 \
    --output.text.path= --output.json.path="$tmp/issues.json" "${packages[@]}"
  check_findings "$batch/expect" || fail=1
  while IFS=$'\t' read -r file _; do rm -- "$file"; done <"$batch/expect"
done
exit "$fail"
