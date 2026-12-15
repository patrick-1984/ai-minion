#!/usr/bin/env bash
# Usage: source scripts/release/carry-lib.sh to verify previous release assets.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
# shellcheck source=test/smoke/common.sh
GITHUB_REPOSITORY=$release_repo . "$release_root/test/smoke/common.sh"

release_download_previous() {
  local previous=$1 dir=$2 state
  shift 2
  state=$(gh release view "$previous" --repo "$release_repo" --json tagName,isDraft,isPrerelease)
  jq -e --arg tag "$previous" '.tagName == $tag and .isDraft == false and .isPrerelease == false' <<< "$state" >/dev/null ||
    release_die "previous release $previous is not published as stable"
  smoke_download_release_manifest "$previous" "$dir" "$@"
}
