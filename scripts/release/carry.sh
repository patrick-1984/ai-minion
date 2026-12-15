#!/usr/bin/env bash
# Usage: carry.sh PREVIOUS VERSION OUTDIR ARTIFACT [ARTIFACT ...]
# Verify previously signed payloads, copy them under VERSION's names and print
# a JSON object with the original build tag of each requested artifact.
set -euo pipefail
# shellcheck source=scripts/release/carry-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/carry-lib.sh"

[[ $# -ge 4 ]] || release_die 'usage: carry.sh PREVIOUS VERSION OUTDIR ARTIFACT [ARTIFACT ...]'
previous=$1 tag=$2 outdir=$3
shift 3
release_require_tag "$tag"
release_require_previous "$previous" "$tag"

declare -A seen=() signed=()
patterns=(--pattern checksums.txt --pattern checksums.txt.sigstore.json)
old_names=() new_names=()
for artifact in "$@"; do
  release_artifact_known "$artifact" || release_die "unknown release artifact: $artifact"
  [[ ! ${seen[$artifact]+set} ]] || release_die "duplicate artifact: $artifact"
  seen[$artifact]=1
  [[ $artifact != hub-image ]] || continue
  mapfile -t from < <(release_payloads "$artifact" "$previous")
  mapfile -t to < <(release_payloads "$artifact" "$tag")
  old_names+=("${from[@]}")
  new_names+=("${to[@]}")
  for name in "${from[@]}"; do patterns+=(--pattern "$name"); done
done
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
release_download_previous "$previous" "$work" "${patterns[@]}"
smoke_verify_blob "$work/checksums.txt" "$previous"

while IFS= read -r line || [[ -n $line ]]; do
  [[ $line =~ ^([0-9a-f]{64})[\ ][\ \*]([A-Za-z0-9][A-Za-z0-9._+~-]*)$ ]] ||
    release_die "malformed checksum entry in $previous: $line"
  sum=${BASH_REMATCH[1]} name=${BASH_REMATCH[2]}
  [[ ! ${signed[$name]+set} ]] || release_die "duplicate signed checksum for $name in $previous"
  signed[$name]=$sum
done < "$work/checksums.txt"

origins='{}'
for artifact in "$@"; do
  legacy=$(release_legacy_component "$artifact")
  origin=$(jq -er --arg artifact "$artifact" --arg legacy "$legacy" --arg previous "$previous" '
    (if has("components") then .components | objects else {} end) as $components |
    if $components | has($artifact) then $components[$artifact]
    elif $components | has($legacy) then $components[$legacy]
    else $previous end | strings' "$work/release-manifest.json") ||
    release_die "invalid build tag for $artifact in $previous"
  if [[ ! $origin =~ ^${release_stable_pattern}$ ]] || release_version_less "$previous" "$origin"; then
    release_die "invalid build tag for $artifact in $previous: $origin"
  fi
  origins=$(jq -c --arg artifact "$artifact" --arg origin "$origin" '.[$artifact] = $origin' <<< "$origins")
done

# Authenticate every required file before exposing any carried file to callers.
for i in "${!old_names[@]}"; do
  name=${old_names[i]} renamed=${new_names[i]}
  [[ ${signed[$name]+set} ]] || release_die "missing signed checksum for $name in $previous"
  [[ -f $work/$name ]] || release_die "missing previous asset $name"
  [[ $(smoke_sha256 "$work/$name") == "${signed[$name]}" ]] ||
    release_die "$name does not match the signed checksum for $previous"
  [[ ! -e $outdir/$renamed && ! -L $outdir/$renamed ]] || release_die "output asset already exists: $renamed"
done
mkdir -p -- "$outdir"
for i in "${!old_names[@]}"; do cp -- "$work/${old_names[i]}" "$outdir/${new_names[i]}"; done
printf '%s\n' "$origins"
