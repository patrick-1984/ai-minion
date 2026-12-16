#!/usr/bin/env bash
# Usage: carry-hub-image.sh VERSION PREVIOUS OUTDIR
# Verify the previous stable release's image, tag and sign its digest for
# VERSION, and record the pinned image reference in OUTDIR/hub-image.ref.
set -euo pipefail
# shellcheck source=scripts/release/carry-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/carry-lib.sh"

[[ $# == 3 ]] || release_die 'usage: carry-hub-image.sh VERSION PREVIOUS OUTDIR'
tag=$1 previous=$2
release_require_tag "$tag"
release_require_previous "$previous" "$tag"
release_init_output "$tag" "$3"

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
release_download_previous "$previous" "$work"
digest=$(jq -er --arg repo "$release_image" '.image | select(.repository == $repo).digest | strings' "$work/release-manifest.json") ||
  release_die "no Hub image for $release_image in $previous"
[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || release_die "invalid previous image digest: $digest"
ref=$release_image@$digest
cosign verify "$ref" \
  --certificate-identity "${SMOKE_SIGNER_WORKFLOW}@refs/tags/$previous" \
  --certificate-oidc-issuer "$SMOKE_OIDC_ISSUER" >/dev/null
docker buildx imagetools create --tag "$release_image:$tag" "$ref"
release_check_image_tag "$tag" "$digest"
cosign sign --yes "$ref"
printf '%s\n' "$ref" > "$release_out/hub-image.ref"
