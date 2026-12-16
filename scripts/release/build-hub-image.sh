#!/usr/bin/env bash
# Usage: build-hub-image.sh VERSION OUTDIR WORKER_RELEASE ANDROID_RELEASE
# Build, push and sign the multi-platform Hub image. Write OUTDIR/hub-image.ref.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$#" -eq 4 ] || { echo "usage: $0 VERSION OUTDIR WORKER_RELEASE ANDROID_RELEASE" >&2; exit 2; }
release_require_tag "$3"
release_require_tag "$4"
release_init_output "$1" "$2"
release_git_metadata "$release_version"
export MINION_WORKER_RELEASE=$3 MINION_ANDROID_RELEASE=$4
export KO_DOCKER_REPO=$release_image KO_CONFIG_PATH="$release_root/.ko.yaml"
export SOURCE_DATE_EPOCH=$release_epoch KO_DATA_DATE_EPOCH=$release_epoch
command -v cosign >/dev/null || release_die "cosign is required to sign the Hub image"

stage=$(mktemp -d "$release_out/.hub-image-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cd "$release_root"
image_ref=$(ko build ./cmd/minion --bare --push=true --sbom=none --tags "$release_version" \
  --platform linux/amd64,linux/arm64,linux/arm/v7 \
  --image-label 'org.opencontainers.image.title=minion' \
  --image-label 'org.opencontainers.image.description=Minion Hub and Minion Worker' \
  --image-label 'org.opencontainers.image.source=https://github.com/patrick-1984/ai-minion' \
  --image-label 'org.opencontainers.image.licenses=Apache-2.0' \
  --image-label "org.opencontainers.image.version=$release_version" \
  --image-label "org.opencontainers.image.revision=$release_commit")

# ko prints the digest of the image index from this invocation. Looking up
# the tag alone could return an earlier index if a draft was rebuilt.
image_digest=${image_ref##*@}
case "${image_ref%@*}" in
  "$release_image:$release_version"|"$release_image") ;;
  *) release_die "ko returned an unexpected image reference: $image_ref" ;;
esac
[[ "$image_digest" =~ ^sha256:[0-9a-f]{64}$ ]] || release_die "ko returned an invalid image digest: $image_ref"
image_ref="$release_image@$image_digest"
cosign sign --yes "$image_ref"
printf '%s\n' "$image_ref" > "$stage/hub-image.ref"
mv -f -- "$stage/hub-image.ref" "$release_out/"
