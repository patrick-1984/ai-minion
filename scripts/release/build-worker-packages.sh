#!/usr/bin/env bash
# Usage: build-worker-packages.sh VERSION OUTDIR
# Build amd64, arm64 and armv7 Linux Worker packages with nFPM v2.48.0.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
# shellcheck source=scripts/release/worker-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/worker-lib.sh"

[ "$#" -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
release_init_output "$1" "$2"
release_git_metadata "$release_version"
command -v nfpm >/dev/null || release_die "nFPM v2.48.0 is required to build the Worker packages"

stage=$(mktemp -d "$release_out/.worker-packages-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
mkdir "$stage/payloads"
cd "$release_root"
export SOURCE_DATE_EPOCH=$release_epoch
export MINION_PACKAGE_BINARY="$stage/minion"
for arch in amd64 arm64 armv7; do
  build_worker linux "$arch" "$MINION_PACKAGE_BINARY"
  # nFPM maps its arm7 spelling to Debian armhf and RPM armv7hl.
  export MINION_PACKAGE_ARCH=${arch/armv7/arm7}
  nfpm package --config deploy/nfpm/nfpm.yaml --packager deb --target "$stage/payloads"
  nfpm package --config deploy/nfpm/nfpm.yaml --packager rpm --target "$stage/payloads"
done
mv -f -- "$stage/payloads/"* "$release_out/"
