#!/usr/bin/env bash
# Usage: publish-draft.sh VERSION PREVIOUS DIR
# Upload all files in DIR to a new GitHub draft, replacing only an old draft.
# Use an empty PREVIOUS for the first release's changelog.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[[ $# == 3 ]] || release_die 'usage: publish-draft.sh VERSION PREVIOUS DIR'
tag=$1 previous=$2 dir=$3
release_require_tag "$tag"
ref=refs/tags/$tag
range=$ref
if [[ -n $previous ]]; then
  release_require_previous "$previous" "$tag"
  range=refs/tags/$previous..$ref
fi

changelog=$(git -C "$release_root" log --no-show-signature --format='%h%x09%s' "$range" -- |
  LC_ALL=C sort -s -t $'\t' -k2 | awk '
    { sep = index($0, "\t"); subject = substr($0, sep+1) }
    subject !~ /^(docs|test):/ { printf "* %s %s\n", substr($0, 1, sep-1), subject }')

cd -- "$dir"
shopt -s dotglob nullglob
assets=(./*)
[[ ${#assets[@]} -gt 0 ]] || release_die "no assets in $dir"
for asset in "${assets[@]}"; do
  [[ -f $asset && ! -L $asset ]] || release_die "not a regular release file: $asset"
done

state=$(release_draft_state "$tag")
if [[ $state == draft ]]; then
  gh release delete "$tag" --repo "$release_repo" --yes
fi
flags=(--draft --verify-tag --title "$tag" --notes-file -)
if [[ $tag == *-rc.* ]]; then flags+=(--prerelease); fi
printf '## Changelog\n\n%s\n' "$changelog" |
  gh release create "$tag" --repo "$release_repo" "${flags[@]}" "${assets[@]}"
