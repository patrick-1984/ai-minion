#!/usr/bin/env bash
# Usage: source scripts/release/lib.sh
# These variables are also used by the builders that source this file.
# shellcheck disable=SC2034
set -euo pipefail

release_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
release_repo=patrick-1984/ai-minion
release_image=ghcr.io/patrick-1984/minion
release_stable_pattern='v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
release_tag_pattern="^${release_stable_pattern}(-rc\.[1-9][0-9]*)?$"
release_artifacts=(hub-image worker-linux worker-macos worker-windows worker-packages
  android-apk android-controller tray-linux tray-windows tray-macos)
# The installer scripts come fresh from deploy/ in every release. checksums.txt
# lists them with the payloads; each is also signed on its own.
release_installers=(bootstrap.sh install.sh install.ps1 android.sh esp32.sh)

release_die() { printf '%s: %s\n' "${0##*/}" "$*" >&2; exit 1; }
release_require_tag() { [[ $1 =~ $release_tag_pattern ]] || release_die "invalid release tag: $1"; }

release_artifact_known() {
  local artifact
  for artifact in "${release_artifacts[@]}"; do
    [[ $artifact != "$1" ]] || return 0
  done
  return 1
}

release_expand_artifacts() {
  local selection=$1 name
  local -a requested
  if [[ $selection == all ]]; then
    printf '%s\n' "${release_artifacts[@]}"
    return
  fi
  [[ -n $selection ]] || release_die 'empty artifact selection'
  [[ $selection =~ ^[[:blank:]]*[a-zA-Z0-9-]+[[:blank:]]*(,[[:blank:]]*[a-zA-Z0-9-]+[[:blank:]]*)*$ ]] ||
    release_die 'expected a comma-separated list of artifact names or all'
  IFS=, read -r -a requested <<< "$selection"
  for name in "${requested[@]}"; do
    name=${name//[[:blank:]]/}
    release_artifact_known "$name" || release_die "unknown release artifact: $name"
    printf '%s\n' "$name"
  done
}

release_legacy_component() {
  release_artifact_known "$1" || release_die "unknown release artifact: $1"
  printf '%s\n' "${1%%-*}"
}

# Read an artifact's build tag from a verified manifest, including legacy keys.
release_artifact_build() {
  local manifest=$1 version=$2 artifact=$3 legacy
  legacy=$(release_legacy_component "$artifact")
  jq -er --arg artifact "$artifact" --arg legacy "$legacy" --arg version "$version" '
    (if has("components") then .components | objects else {} end) as $components |
    if $components | has($artifact) then $components[$artifact]
    elif $components | has($legacy) then $components[$legacy]
    else $version end | strings' "$manifest"
}

# Compare the stable version numbers even when the candidate is an RC. Digit
# counts keep the comparison correct for components larger than a Bash integer.
release_version_less() {
  local left=${1#v} right=${2#v} i a b LC_ALL=C
  local -a lhs rhs
  IFS=. read -r -a lhs <<< "${left%%-*}"
  IFS=. read -r -a rhs <<< "${right%%-*}"
  for i in 0 1 2; do
    a=${lhs[i]} b=${rhs[i]}
    if [[ ${#a} != "${#b}" ]]; then
      (( ${#a} < ${#b} ))
      return
    fi
    if [[ $a != "$b" ]]; then
      [[ $a < $b ]]
      return
    fi
  done
  return 1
}

# Read the full release list, including drafts, as tag, draft, prerelease.
release_list() {
  gh api "repos/$1/releases" --paginate --jq '.[] | [.tag_name, .draft, .prerelease] | @tsv'
}

# Read tags on stdin and print the highest stable tag below VERSION, if any.
release_highest_stable_before() {
  local version=$1 candidate highest=
  while IFS= read -r candidate; do
    if [[ $candidate =~ ^${release_stable_pattern}$ ]] && release_version_less "$candidate" "$version" &&
      { [[ -z $highest ]] || release_version_less "$highest" "$candidate"; }; then
      highest=$candidate
    fi
  done
  printf '%s\n' "$highest"
}

release_require_previous() {
  local previous=$1 version=$2
  if [[ ! $previous =~ ^${release_stable_pattern}$ ]] || ! release_version_less "$previous" "$version"; then
    release_die "previous release must be a stable tag below $version: $previous"
  fi
}

# Print the expected basenames, including SBOMs, for one artifact and tag.
release_payloads() {
  local artifact=$1 version=${2#v} package suffix name
  case $artifact in
    hub-image) return 0 ;;
    worker-linux) suffix=(_linux_amd64.tar.gz _linux_arm64.tar.gz _linux_armv7.tar.gz) ;;
    worker-macos) suffix=(_darwin_amd64.tar.gz _darwin_arm64.tar.gz) ;;
    worker-windows) suffix=(_windows_amd64_preview.zip _windows_arm64_preview.zip) ;;
    worker-packages)
      package=${version/-rc./~rc.}
      printf 'minion_%s_%s.deb\n' "$package" amd64
      printf 'minion_%s_%s.deb\n' "$package" arm64
      printf 'minion_%s_%s.deb\n' "$package" armhf
      printf 'minion-%s-1.%s.rpm\n' "$package" x86_64
      printf 'minion-%s-1.%s.rpm\n' "$package" aarch64
      printf 'minion-%s-1.%s.rpm\n' "$package" armv7hl
      return ;;
    android-apk) printf 'minion-android-%s.apk\n' "$version"; return ;;
    # The Minion controller (android/controller): its own signed APK, carried like the Worker APK. The Hub's
    # dedicated-device provisioning QR code names it with the digest of this release's signed checksums.txt.
    android-controller) printf 'minion-android-controller-%s.apk\n' "$version"; return ;;
    tray-linux) suffix=(-linux-amd64.tar.gz -linux-arm64.tar.gz) ;;
    tray-windows) suffix=(-windows-amd64.zip -windows-arm64.zip) ;;
    tray-macos) suffix=(-darwin-universal.tar.gz) ;;
    *) release_die "unknown release artifact: $artifact" ;;
  esac
  for name in "${suffix[@]}"; do
    if [[ $artifact == worker-* ]]; then
      printf 'minion_%s%s\nminion_%s%s.sbom.json\n' "$version" "$name" "$version" "$name"
    else
      printf 'minion-tray-%s%s\n' "$version" "$name"
    fi
  done
}

release_init_output() {
  release_require_tag "$1"
  release_version=$1
  mkdir -p -- "$2"
  release_out=$(cd -- "$2" && pwd)
}

release_git_metadata() {
  export MINION_VERSION=$1
  MINION_COMMIT=$(git -C "$release_root" rev-parse --short=7 HEAD)
  MINION_DATE=$(TZ=UTC git -C "$release_root" show -s --format='%cd' --date='format-local:%Y-%m-%dT%H:%M:%SZ' HEAD)
  release_commit=$(git -C "$release_root" rev-parse HEAD)
  release_epoch=$(git -C "$release_root" show -s --format='%ct' HEAD)
  export MINION_COMMIT MINION_DATE
}

release_worker_ldflags() {
  local package=github.com/patrick-1984/ai-minion/internal/version
  printf '%s\n' "-s -w -X $package.Version=$MINION_VERSION -X $package.Commit=$MINION_COMMIT -X $package.Date=$MINION_DATE"
}

# Fail closed on an API error or any existing public release.
release_draft_state() {
  local tag=$1 state
  release_require_tag "$tag"
  state=$(gh api --paginate "repos/$release_repo/releases" \
    --jq ".[] | select(.tag_name == \"$tag\") | .draft") || return
  case $state in
    '') printf 'absent\n' ;;
    true) printf 'draft\n' ;;
    *) release_die "release $tag is already published or ambiguous" ;;
  esac
}

release_check_image_tag() {
  local tag=$1 digest=$2 registry
  registry=$(docker buildx imagetools inspect "$release_image:$tag" --format '{{json .Manifest}}' | jq -er .digest)
  [[ $registry == "$digest" ]] || release_die "registry has $registry for $tag, expected $digest"
}
