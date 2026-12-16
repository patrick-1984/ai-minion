#!/usr/bin/env bash
# pin.sh: the draft release and the image still match the smoke gate
# (Story 9.7, AD-24: publish only after the required install smoke tests).
#
# Usage: test/smoke/pin.sh TAG ASSET_MANIFEST_FILE IMAGE_DIGEST
#
# publish.yml records the complete asset set of the draft when it resolves it
# (test/smoke/common.sh smoke_asset_manifest: "<sha256>  <name>" for every asset,
# the archives and packages as well as checksums.txt, release-manifest.json,
# bootstrap.sh, install.sh, install.ps1 and every cosign bundle). The smoke
# gate reports the tested digest of a rebuilt image or the carried image digest
# from the signed manifest. This script runs under the release locks before
# publication and fails unless
#   - the release has exactly the recorded assets (none missing, none added,
#     none with other bytes; a checksums.txt that did not change proves
#     nothing about the files that checksums.txt does not list), and
#   - the signed files carry valid cosign bundles of the release workflow at
#     refs/tags/TAG and every other asset is listed in the signed checksums.txt,
#     so a bad signature stops the release while it is still a draft, and
#   - the signed release-manifest.json names SMOKE_IMAGE@IMAGE_DIGEST as its
#     image, and
#   - the latest published stable release below TAG agrees with the draft
#     on the build tags of carried artifacts and the digest of a carried Hub, and
#   - SMOKE_IMAGE:TAG still resolves to IMAGE_DIGEST.
# GH_TOKEN must be able to read the draft; docker must be logged in to the
# registry; cosign must be installed.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=test/smoke/common.sh
. "$here/common.sh"
# shellcheck source=scripts/release/lib.sh
. "$here/../../scripts/release/lib.sh"

[ $# -eq 3 ] || smoke_die "usage: pin.sh TAG ASSET_MANIFEST_FILE IMAGE_DIGEST"
tag=$1 manifest=$2 digest=$3
smoke_require_tag "$tag"
printf '%s\n' "$digest" | grep -Eq '^sha256:[0-9a-f]{64}$' ||
	smoke_die "the image digest '$digest' is not sha256:<64 hex digits>"
[ -s "$manifest" ] || smoke_die "the recorded asset manifest '$manifest' is missing or empty"
command -v gh >/dev/null 2>&1 || smoke_die "gh is not installed"
command -v cosign >/dev/null 2>&1 || smoke_die "cosign is not installed"

check_carried_builds() {
	local manifest=$1 artifact build releases previous prior_dir stale
	local -A carried=()
	for artifact in "${release_artifacts[@]}"; do
		build=$(release_artifact_build "$manifest" "$tag" "$artifact") ||
			smoke_die "invalid build tag for $artifact in $tag"
		if [[ $build != "$tag" ]]; then
			release_require_previous "$build" "$tag"
			carried[$artifact]=$build
		fi
	done
	[[ ${#carried[@]} != 0 ]] || return 0

	releases=$(release_list "$SMOKE_REPO")
	case $(awk -F '\t' -v tag="$tag" '$1 == tag { print $2 }' <<< "$releases") in
		false) return 0 ;; # Retrying the channel step of an already public release.
		true) ;;
		*) smoke_die "expected exactly one release for $tag" ;;
	esac
	previous=$(awk -F '\t' '$2 == "false" && $3 == "false" { print $1 }' <<< "$releases" |
		release_highest_stable_before "$tag")
	[[ -n $previous ]] || smoke_die "no previous published stable release to check carried artifacts for $tag"

	prior_dir=$dir/previous
	mkdir -- "$prior_dir"
	smoke_download_release_manifest "$previous" "$prior_dir"
	stale="$previous was published after this draft was planned; rebuild the draft"
	for artifact in "${!carried[@]}"; do
		build=$(release_artifact_build "$prior_dir/release-manifest.json" "$previous" "$artifact") ||
			smoke_die "invalid build tag for $artifact in $previous"
		[[ $build == "${carried[$artifact]}" ]] || smoke_die "$stale"
	done
	if [[ ${carried[hub-image]+set} ]]; then
		jq -e --arg digest "$digest" '.image.digest == $digest' "$prior_dir/release-manifest.json" >/dev/null ||
			smoke_die "$stale"
	fi
}

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
gh release download "$tag" --repo "$SMOKE_REPO" --dir "$dir" --clobber
smoke_check_asset_manifest "$dir" "$manifest"
smoke_verify_all_assets "$dir" "$tag"

smoke_check_manifest_image "$dir/release-manifest.json" "$digest"
check_carried_builds "$dir/release-manifest.json"

now=$(docker buildx imagetools inspect "$SMOKE_IMAGE:$tag" --format '{{.Manifest.Digest}}')
[ "$now" = "$digest" ] ||
	smoke_die "$SMOKE_IMAGE:$tag is $now now, the smoke gate selected $digest: the image was pushed again"
smoke_log "release $tag ($(wc -l <"$manifest" | tr -d ' ') assets) and $SMOKE_IMAGE:$tag ($digest) still match the smoke gate"
