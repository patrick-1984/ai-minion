#!/usr/bin/env bash
# Shared build and archive steps for the native Worker release scripts.
# Callers source lib.sh first for the release metadata and output directory.
# shellcheck disable=SC2154

build_worker() {
  local goos=$1 arch=$2 output=$3
  local goarm='' ldflags
  # nFPM and the archive names use armv7. Go takes the architecture and
  # instruction set as separate arguments.
  if [ "$arch" = armv7 ]; then
    arch=arm
    goarm=7
  fi
  ldflags=$(release_worker_ldflags)
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$arch" GOARM="$goarm" \
    go build -trimpath -ldflags "$ldflags" -o "$output" ./cmd/minion
}

build_worker_archives() (
  local goos=$1
  shift
  local stage arch binary name archive
  command -v syft >/dev/null || release_die "syft is required to produce the archive SBOMs"
  stage=$(mktemp -d "$release_out/.worker-$goos-XXXXXXXX")
  trap 'rm -rf -- "$stage"' EXIT
  mkdir "$stage/payloads" "$stage/archive"
  cd "$release_root" || exit
  cp LICENSE README.md "$stage/archive/"
  for arch; do
    binary=minion
    name="minion_${release_version#v}_${goos}_${arch}"
    if [ "$goos" = windows ]; then
      binary=minion.exe
      name="${name}_preview.zip"
    else
      name="$name.tar.gz"
    fi
    archive="$stage/payloads/$name"
    build_worker "$goos" "$arch" "$stage/archive/$binary"

    # Keep archive member times independent of the checkout and build time.
    TZ=UTC touch -t "${MINION_DATE:0:4}${MINION_DATE:5:2}${MINION_DATE:8:2}${MINION_DATE:11:2}${MINION_DATE:14:2}.${MINION_DATE:17:2}" \
      "$stage/archive/$binary" "$stage/archive/LICENSE" "$stage/archive/README.md"
    if [ "$goos" = windows ]; then
      (cd "$stage/archive" && TZ=UTC zip -Xq "$archive" "$binary" LICENSE README.md)
    else
      tar -C "$stage/archive" -czf "$archive" "$binary" LICENSE README.md
    fi
    (cd "$stage/payloads" && syft "$name" --output "spdx-json=$name.sbom.json")
  done
  mv -f -- "$stage/payloads/"* "$release_out/"
)
