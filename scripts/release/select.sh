#!/usr/bin/env bash
# Usage: select.sh TAG [ARTIFACTS]
# ARTIFACTS is a comma-separated list or all. With one argument, read
# version= and artifacts= from release/ARTIFACTS at the checked-out commit.
set -euo pipefail
# shellcheck source=scripts/release/carry-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/carry-lib.sh"

[[ $# == 1 || $# == 2 ]] || release_die 'usage: select.sh TAG [ARTIFACTS]'
tag=$1
release_require_tag "$tag"

trim() {
  local value=$1
  value=${value#"${value%%[![:space:]]*}"}
  printf '%s' "${value%"${value##*[![:space:]]}"}"
}

if [[ $# == 2 ]]; then
  selection=$2
else
  config=$(git -C "$release_root" show HEAD:release/ARTIFACTS 2>/dev/null) ||
    release_die 'missing release/ARTIFACTS at the checked-out commit'
  declare -A settings=()
  while IFS= read -r line; do
    line=$(trim "${line%%#*}")
    [[ -n $line ]] || continue
    [[ $line =~ ^(version|artifacts)[[:blank:]]*=(.*)$ ]] || release_die "invalid release/ARTIFACTS line: $line"
    key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
    [[ ! ${settings[$key]+set} ]] || release_die "duplicate $key in release/ARTIFACTS"
    settings[$key]=$(trim "$value")
  done <<< "$config"
  [[ ${settings[version]:-} == "$tag" ]] || release_die "release/ARTIFACTS must specify version=$tag"
  selection=${settings[artifacts]:-}
fi

selected_names=$(release_expand_artifacts "$(trim "$selection")")
declare -A listed=()
while IFS= read -r name; do listed[$name]=1; done <<< "$selected_names"

# A draft may have no git tag yet, and a git tag may have no release yet.
releases=$(release_list "$release_repo")
git_tags=$(git -C "$release_root" tag --list)
previous=$(printf '%s\n' "$git_tags" "$releases" | cut -f1 | release_highest_stable_before "$tag")
if [[ -n $previous ]] && ! grep -Fxq "$previous"$'\tfalse\tfalse' <<< "$releases"; then
  release_die "$previous is not published yet: publish or delete it first"
fi

built=() carried=() linux=()
build_linux=false build_tray_macos=false build_android=false build_android_controller=false build_hub=false
for name in "${release_artifacts[@]}"; do
  if [[ ${listed[$name]+set} ]]; then
    built+=("$name")
    case $name in
      hub-image) build_hub=true ;;
      android-apk) build_android=true ;;
      # The Minion controller is selected on its own (its build does not gate a Worker-only release).
      android-controller) build_android_controller=true ;;
      tray-macos) build_tray_macos=true ;;
      *) linux+=("$name"); build_linux=true ;;
    esac
  else
    carried+=("$name")
  fi
done
[[ -n $previous || ${#carried[@]} == 0 ]] || release_die 'no previous published stable release to carry from; select all'
if [[ ${#carried[@]} != 0 ]]; then
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  release_download_previous "$previous" "$work"
  # Verified carry-forward only: a release before the controller has no signed controller APK to carry.
  if [[ " ${carried[*]} " == *" android-controller "* ]] &&
    ! jq -e --arg name "minion-android-controller-${previous#v}.apk" 'any(.artifacts[]?; .name == $name)' \
      "$work/release-manifest.json" >/dev/null; then
    release_die "$previous has no signed controller APK to carry: list android-controller in release/ARTIFACTS"
  fi
fi

built_json=$(jq -cn '$ARGS.positional' --args "${built[@]}")
carried_json=$(jq -cn '$ARGS.positional' --args "${carried[@]}")
linux_json=$(jq -cn '$ARGS.positional' --args "${linux[@]}")
printf 'previous=%s\nbuilt=%s\ncarried=%s\nlinux=%s\n' "$previous" "$built_json" "$carried_json" "$linux_json"
printf 'build_linux=%s\nbuild_tray_macos=%s\nbuild_android=%s\nbuild_android_controller=%s\nbuild_hub=%s\n' \
  "$build_linux" "$build_tray_macos" "$build_android" "$build_android_controller" "$build_hub"
