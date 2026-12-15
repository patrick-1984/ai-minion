#!/usr/bin/env bash
# Usage: checksums.sh VERSION DIR
# Require the complete payload set for VERSION and write DIR/checksums.txt.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
# shellcheck source=test/smoke/common.sh
. "$release_root/test/smoke/common.sh"

[[ $# == 2 ]] || release_die 'usage: checksums.sh VERSION DIR'
tag=$1 dir=$2
release_require_tag "$tag"
[[ -d $dir ]] || release_die "no payload directory: $dir"

declare -A expected=()
for artifact in "${release_artifacts[@]}"; do
  while IFS= read -r name; do expected[$name]=1; done < <(release_payloads "$artifact" "$tag")
done
for name in "${release_installers[@]}"; do expected[$name]=1; done
for name in "${!expected[@]}"; do
  [[ -f $dir/$name && ! -L $dir/$name ]] || release_die "missing or non-regular payload: $name"
done
shopt -s dotglob nullglob
for path in "$dir"/*; do
  name=${path##*/}
  if [[ $name == checksums.txt && -f $path && ! -L $path ]]; then continue; fi
  [[ ${expected[$name]+set} ]] || release_die "unexpected payload: $name"
done

tmp=$(mktemp "$dir/.checksums.XXXXXXXX")
trap 'rm -f -- "$tmp"' EXIT
while IFS= read -r name; do
  sum=$(smoke_sha256 "$dir/$name")
  printf '%s  %s\n' "$sum" "$name"
done < <(printf '%s\n' "${!expected[@]}" | LC_ALL=C sort) > "$tmp"
chmod 0644 "$tmp"
mv -- "$tmp" "$dir/checksums.txt"
