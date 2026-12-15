#!/usr/bin/env bash
# Plan component builds from committed source. Optional REF previews a release
# before TAG exists. With no REF, resolve the exact tag used for publication.
set -euo pipefail
export LC_ALL=C

die() { echo "release-plan: $*" >&2; exit 1; }
[[ $# == 1 || $# == 2 ]] || die "usage: $0 TAG [REF]"
tag=$1
stable='v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
[[ $tag =~ ^$stable(-rc\.[1-9][0-9]*)?$ ]] || die "invalid release tag: $tag"
root=$(git rev-parse --show-toplevel)
cd -- "$root"
[[ $(git rev-parse --is-shallow-repository) == false ]] || die 'full Git history is required'
ref=${2:-refs/tags/$tag}
commit=$(git rev-parse --verify --end-of-options "$ref^{commit}") || die "cannot resolve commit: $ref"

version_less() {
  local -a left right
  local i a b
  IFS=. read -r -a left <<< "${1#v}"
  IFS=. read -r -a right <<< "${2#v}"
  for i in 0 1 2; do
    a=${left[i]} b=${right[i]}
    # Compare digit counts first so version components do not have to fit in
    # a shell integer. Canonical components have no leading zeroes.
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

add_components() {
  local component
  for component in "$@"; do
    case $component in
      hub) hub=true ;;
      worker) worker=true ;;
      android) android=true ;;
      tray) tray=true ;;
      all) hub=true worker=true android=true tray=true ;;
      *) die "unknown Release-Rebuild component: $component" ;;
    esac
  done
}

config_at() {
  local ref=$1 path=$2 entry
  entry=$(git ls-tree "$ref" -- "$path") || return
  [[ -n $entry ]] || return 0
  git show "$ref:$path"
}

goreleaser_part() {
  config_at "$1" .goreleaser.yaml | awk -v part="$2" \
    -v worker_skip="    skip: '{{ eq (index .Env \"MINION_BUILD_WORKER\") \"false\" }}'" '
    /^#/ || /^[[:space:]]*$/ { next }
    /^[^[:space:]]/ {
      group = "shared"
      if ($0 ~ /^builds:/) group = "builds"
      if ($0 ~ /^(archives|nfpms|sboms):/) group = "worker"
      if ($0 ~ /^kos:/) group = "hub"
      if ($0 ~ /^(report_sizes|checksum|signs|docker_signs|release|changelog):/) group = "orchestration"
    }
    group == part && !(group == "builds" && $0 == worker_skip) { print }
  '
}

release_tool_pins() {
  local tool=$1 before after
  before=$(config_at "$base" .github/workflows/release.yml | awk -v key="$tool:" '$1 == key { print $2 }') ||
    die "cannot read the release workflow at $base"
  after=$(config_at "$commit" .github/workflows/release.yml | awk -v key="$tool:" '$1 == key { print $2 }') ||
    die "cannot read the release workflow at $commit"
  [[ $before != "$after" ]]
}

goreleaser_components() {
  local part before after
  # Apply the repo's top-level recipe ownership. The exact skip template in
  # the Worker recipe is orchestration; any other build change is effective.
  for part in worker hub builds shared; do
    before=$(goreleaser_part "$base" "$part") || die "cannot read the GoReleaser recipe at $base"
    after=$(goreleaser_part "$commit" "$part") || die "cannot read the GoReleaser recipe at $commit"
    if [[ $before != "$after" ]]; then
      case $part in
        worker) add_components worker ;;
        hub) add_components hub ;;
        builds | shared) add_components worker hub ;;
      esac
    fi
  done
}

path_components() {
  case $1 in
    # The CLI embeds this guide. Other Markdown changes leave reusable
    # artifacts intact, including the README inside existing Worker archives.
    internal/llmguide/guide.md) add_components hub worker android ;;
    *.md | *_test.go | testdata/* | */testdata/* | internal/testutil/* | android/app/src/test/* | android/app/src/androidTest/*) ;;
    .goreleaser.yaml) goreleaser_components ;;
    .github/workflows/release.yml)
      if release_tool_pins GORELEASER_VERSION; then add_components worker hub; fi
      if release_tool_pins SYFT_VERSION; then add_components worker; fi
      ;;
    .ko.yaml | internal/hub/* | internal/ratelimit/*) add_components hub ;;
    .github/workflows/android-apk.yml | .github/workflows/android-native.yml | android/* | scripts/android/*)
      add_components android ;;
    .github/workflows/tray.yml | cmd/minion-tray/* | internal/tray/* | scripts/tray-package.sh)
      add_components tray ;;
    deploy/nfpm/* | deploy/systemd/*) add_components worker ;;
    internal/worker/localapi/*) add_components worker android tray ;;
    internal/worker/* | internal/claudeallow/* | internal/mcp/*) add_components worker android ;;
    cmd/minion/* | internal/cli/* | internal/filexfer/* | internal/llmguide/* | internal/obs/* | \
      internal/pipe/* | internal/policymap/* | internal/qr/* | internal/sqlmigrate/*)
      add_components hub worker android ;;
    internal/client/* | internal/config/* | internal/hubdial/* | internal/identity/* | internal/logx/* | \
      internal/ops/* | internal/pake/* | internal/proto/* | internal/transport/* | internal/version/* | \
      go.mod | go.sum | LICENSE)
      add_components all ;;
    # The installer scripts and release metadata are assembled afresh. The
    # thin Workers and plugins use separate release tags/workflows.
    .agents/* | .claude-plugin/* | .github/dependabot.yml | .github/workflows/android-release.yml | \
      .github/workflows/ci.yml | .github/workflows/e2e.yml | .github/workflows/oidc.yml | \
      .github/workflows/publish.yml | .github/workflows/smoke.yml | \
      .github/workflows/thin-workers.yml | .github/workflows/windows.yml | .editorconfig | .gitignore | \
      .golangci.yml | Makefile | clients/* | deploy/android.sh | \
      deploy/bootstrap.sh | deploy/compose/* | deploy/esp32.sh | deploy/install.sh | deploy/install.ps1 | \
      deploy/*_test.sh | docs/* | plugins/* | \
      research/* | scripts/assert-image-platforms.sh | scripts/assert-native-packages.sh | scripts/check* | scripts/lint-negative.sh | \
      scripts/openapi/* | scripts/release-assets.sh | scripts/release-manifest.sh | scripts/release-plan.sh | \
      scripts/releasecheck/* | scripts/retag-release-image.sh | scripts/selftest* | \
      scripts/usageschema/* | scripts/windows-logon-worker.sh | test/*) ;;
    *) add_components all ;;
  esac
}

changed_components() {
  local path
  while IFS= read -r -d '' path; do
    path_components "$path"
  done
  printf '%s %s %s %s\n' "$hub" "$worker" "$android" "$tray"
}

previous=
hub=false worker=false android=false tray=false
if [[ $tag =~ ^$stable$ ]]; then
  tags=$(git tag --no-column --merged "$commit")
  while IFS= read -r candidate; do
    if [[ $candidate =~ ^$stable$ ]] && version_less "$candidate" "$tag" &&
      { [[ -z $previous ]] || version_less "$previous" "$candidate"; }; then
      previous=$candidate
    fi
  done <<< "$tags"
fi

# A first stable release and any release candidate build every component.
if [[ -z $previous ]]; then
  add_components all
else
  base=refs/tags/$previous
  # Renames are a deletion plus an addition, so both component owners see
  # them. NUL separation preserves names with tabs, spaces and newlines.
  flags=$(git diff --no-renames --name-only -z "$base" "$commit" -- | changed_components)
  read -r hub worker android tray <<< "$flags"
  # Release-Only narrows the plan to the named components (a change whose
  # effect is limited to them although its paths are shared, for example Go
  # code that runs only in the Android build). It is a release-wide decision,
  # so it is read from the released commit itself (the merge commit of the
  # release pull request), never from earlier commits of the range, where it
  # could hide a later unrelated change. Several trailers add up. It is
  # applied before Release-Rebuild, so a rebuild can still be added.
  only=$(git log -1 --no-show-signature --format='%(trailers:key=Release-Only,valueonly,unfold)' "$commit")
  if [[ -n ${only//[[:space:]]/} ]]; then
    keep_hub=false keep_worker=false keep_android=false keep_tray=false
    while IFS= read -r value; do
      [[ -n ${value//[[:space:]]/} ]] || continue
      [[ $value =~ ^[[:blank:]]*[a-z]+[[:blank:]]*(,[[:blank:]]*[a-z]+[[:blank:]]*)*$ ]] ||
        die "expected a comma-separated Release-Only component list: $value"
      IFS=, read -r -a listed <<< "${value//[[:blank:]]/}"
      for component in "${listed[@]}"; do
        case $component in
          hub) keep_hub=true ;;
          worker) keep_worker=true ;;
          android) keep_android=true ;;
          tray) keep_tray=true ;;
          *) die "unknown Release-Only component: $component" ;;
        esac
      done
    done <<< "$only"
    [[ $keep_hub == true ]] || hub=false
    [[ $keep_worker == true ]] || worker=false
    [[ $keep_android == true ]] || android=false
    [[ $keep_tray == true ]] || tray=false
    echo "release-plan: narrowed by Release-Only to hub=$hub worker=$worker android=$android tray=$tray" >&2
  fi
  trailers=$(git log --no-show-signature --format='%(trailers:key=Release-Rebuild,unfold)' "$base..$commit")
  while IFS= read -r trailer; do
    [[ -n $trailer ]] || continue
    value=${trailer#*:}
    [[ $value =~ ^[[:blank:]]*[a-z]+[[:blank:]]*(,[[:blank:]]*[a-z]+[[:blank:]]*)*$ ]] ||
      die "expected a comma-separated Release-Rebuild component list: $trailer"
    IFS=, read -r -a extra <<< "${value//[[:blank:]]/}"
    add_components "${extra[@]}"
  done <<< "$trailers"
fi

printf 'previous=%s\nhub=%s\nworker=%s\nandroid=%s\ntray=%s\n' "$previous" "$hub" "$worker" "$android" "$tray"
