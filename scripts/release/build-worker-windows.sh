#!/usr/bin/env bash
# Usage: build-worker-windows.sh VERSION OUTDIR
# Build amd64 and arm64 Windows preview Worker archives and their SPDX SBOMs.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
# shellcheck source=scripts/release/worker-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/worker-lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"
release_git_metadata "$release_version"
build_worker_archives windows amd64 arm64
