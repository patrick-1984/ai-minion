#!/usr/bin/env bash
# fetch.sh: download the exact assets of a draft (or published) release and
# verify them (Story 9.7, AD-24).
#
# Usage: test/smoke/fetch.sh TAG DIR [PATTERN... | --manifest-only]
#
# Downloads every asset of release TAG into DIR (GH_TOKEN must be able to read
# the draft), verifies the cosign bundle of checksums.txt against the release
# workflow identity, and the individual bundles of the installer scripts and
# release-manifest.json.
# With patterns (shell globs on file names, for example '*_linux_amd64.tar.gz')
# only the matching assets are downloaded in addition to the signed files and
# their bundles. Each archive, package and APK is checked against checksums.txt.
# --manifest-only downloads and verifies only release-manifest.json and its
# bundle for smoke test selection.
#
# SMOKE_CHECKSUMS_SHA256 and SMOKE_RELEASE_MANIFEST_SHA256 (optional, 64 hex
# digits) pin checksums.txt and release-manifest.json to the draft that
# publish.yml resolved. A mismatch stops the smoke test before installation.
#
# GH_TOKEN is only for this script: the workflow gives it to the step that runs
# fetch.sh and to no step that executes a downloaded artifact.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=test/smoke/common.sh
. "$here/common.sh"

[ $# -ge 2 ] || smoke_die "usage: fetch.sh TAG DIR [PATTERN... | --manifest-only]"
tag=$1 dir=$2
shift 2
smoke_require_tag "$tag"
command -v gh >/dev/null 2>&1 || smoke_die "gh is not installed"
command -v cosign >/dev/null 2>&1 || smoke_die "cosign is not installed"

mkdir -p "$dir"
if [ "${1:-}" = --manifest-only ]; then
	[ $# -eq 1 ] || smoke_die "--manifest-only cannot be combined with asset patterns"
	gh release download "$tag" --repo "$SMOKE_REPO" --dir "$dir" --clobber \
		--pattern 'release-manifest.json' --pattern 'release-manifest.json.sigstore.json'
	if [ -n "${SMOKE_RELEASE_MANIFEST_SHA256:-}" ]; then
		smoke_check_pinned_asset "$dir/release-manifest.json" "$SMOKE_RELEASE_MANIFEST_SHA256"
	fi
	smoke_verify_blob "$dir/release-manifest.json" "$tag"
	exit 0
fi

args=(--repo "$SMOKE_REPO" --dir "$dir" --clobber
	--pattern 'checksums.txt' --pattern 'checksums.txt.sigstore.json'
	--pattern 'release-manifest.json' --pattern 'release-manifest.json.sigstore.json')
if [ $# -eq 0 ]; then
	args=(--repo "$SMOKE_REPO" --dir "$dir" --clobber)
else
	for f in "${smoke_signed_scripts[@]}"; do args+=(--pattern "$f" --pattern "$f.sigstore.json"); done
	for p in "$@"; do args+=(--pattern "$p"); done
fi
gh release download "$tag" "${args[@]}"

[ -f "$dir/checksums.txt" ] || smoke_die "release $tag has no checksums.txt"
if [ -n "${SMOKE_CHECKSUMS_SHA256:-}" ]; then
	smoke_check_pinned_asset "$dir/checksums.txt" "$SMOKE_CHECKSUMS_SHA256"
fi
if [ -n "${SMOKE_RELEASE_MANIFEST_SHA256:-}" ]; then
	smoke_check_pinned_asset "$dir/release-manifest.json" "$SMOKE_RELEASE_MANIFEST_SHA256"
fi
smoke_verify_downloaded_assets "$dir" "$tag"
