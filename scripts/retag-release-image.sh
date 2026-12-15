#!/usr/bin/env bash
# Verify the previous release signature and add the current exact release tag
# to its image index. The caller checks the resulting digest and signs it.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=test/smoke/common.sh
. "$here/../test/smoke/common.sh"

[ "$#" -eq 3 ] || smoke_die "usage: retag-release-image.sh TAG PREVIOUS_TAG DIGEST"
tag=$1 previous=$2 digest=$3
smoke_require_tag "$tag"
smoke_require_tag "$previous"
[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || smoke_die "invalid previous image digest"
ref=$SMOKE_IMAGE@$digest
cosign verify "$ref" \
	--certificate-identity "${SMOKE_SIGNER_WORKFLOW}@refs/tags/${previous}" \
	--certificate-oidc-issuer "$SMOKE_OIDC_ISSUER" >/dev/null
docker buildx imagetools create --tag "$SMOKE_IMAGE:$tag" "$ref"
