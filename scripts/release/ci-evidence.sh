#!/usr/bin/env bash
# Usage: ci-evidence.sh TAG or ci-evidence.sh --ci-only ANDROID_TAG.
# Set WINDOWS_NEEDED=true for a full release that builds Windows artifacts.
set -euo pipefail
# shellcheck source=scripts/release/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

ci_only=false
if [[ ${1:-} == --ci-only ]]; then
  ci_only=true
  shift
fi
[[ $# == 1 ]] || release_die 'usage: ci-evidence.sh TAG or ci-evidence.sh --ci-only ANDROID_TAG'
if [[ $ci_only == true ]]; then
  [[ $1 =~ ^android-${release_stable_pattern}$ ]] || release_die "invalid Android release tag: $1"
else
  release_require_tag "$1"
fi
commit=$(git -C "$release_root" rev-parse --verify "refs/tags/$1^{commit}")
[[ "$commit" == "$(git -C "$release_root" rev-parse --verify HEAD)" ]] ||
  release_die "the checkout does not match $1"
tree=$(git -C "$release_root" rev-parse --verify "$commit^{tree}")
parents=$(git -C "$release_root" rev-list --parents -n 1 "$commit")
read -r _ first second extra <<< "$parents"
merge_head=
if [[ -n "$second" && -z "$extra" ]] && git -C "$release_root" merge-base --is-ancestor "$first" "$second" &&
  [[ "$tree" == "$(git -C "$release_root" rev-parse --verify "$second^{tree}")" ]]; then
  merge_head=$second
fi

api="repos/$release_repo/actions"
deadline=$((SECONDS + 45 * 60))

latest_run() {
  local workflow=$1 sha=$2 event=${3:-}
  # GitHub reports the current attempt under the same run ID on a rerun.
  gh api --paginate "$api/workflows/$workflow/runs?head_sha=$sha&per_page=100" |
    jq -cs --arg sha "$sha" --arg event "$event" '
      [.[] | .workflow_runs[] | select(.head_sha == $sha) |
        select(if $event != "" then .event == $event
               else (.event == "push" or .event == "workflow_dispatch" or .event == "pull_request") end)] |
      max_by(.id)'
}

completed() { [[ $(jq -r .status <<< "$1") == completed ]]; }

wait_for_run() {
  local workflow=$1 run=$2 id
  id=$(jq -er '.id | numbers' <<< "$run") || release_die "invalid $workflow run ID"
  if ! completed "$run"; then
    printf 'Waiting for %s run %s\n' "$workflow" "$id" >&2
  fi
  until completed "$run"; do
    (( SECONDS + 15 <= deadline )) || release_die "timed out waiting for $workflow run $id"
    sleep 15
    run=$(gh api "$api/runs/$id") || release_die "could not refresh $workflow run $id"
  done
  printf '%s\n' "$run"
}

# The Actions run's head_sha is the PR head, while actions/checkout tests a
# synthetic merge. Read the pinned checkout's commit from the exact attempt
# and compare its Git tree before trusting PR evidence.
pr_tested_tree() {
  local id=$1 attempt=$2 head=$3 jobs job tested
  jobs=$(gh api --paginate "$api/runs/$id/attempts/$attempt/jobs?per_page=100") || return 1
  job=$(jq -ers 'first(.[] | .jobs[] | select(any(.steps[]?;
      .number == 2 and .conclusion == "success" and (.name | test("^Run actions/checkout@[a-f0-9]{40}$")))) | .id)' <<< "$jobs") || return 1
  tested=$(gh run view --repo "$release_repo" --job "$job" --log | awk '
    / ##\[group\]Run / {
      if (checkout) done = 1
      checkout = / ##\[group\]Run actions\/checkout@[a-f0-9]+$/
    }
    checkout && !done && / \[command\].*[/\\]git(\.exe)?"? log -1 "?--format=%H"?\r?$/ {
      if (getline && length($NF) == 40 && $NF ~ /^[a-f0-9]+$/) sha = $NF
      done = 1
    }
    END { print sha }
  ') || return 1
  [[ -n "$tested" ]] || return 1
  gh api "repos/$release_repo/git/commits/$tested" |
    jq -e --arg sha "$tested" --arg tree "$tree" --arg head "$head" '
      .sha == $sha and .tree.sha == $tree and .parents[1].sha == $head' >/dev/null
}

accept_run() {
  local workflow=$1 run=$2 id attempt event head conclusion
  run=$(wait_for_run "$workflow" "$run") || exit "$?"
  IFS=$'\t' read -r id attempt event head conclusion < <(jq -r '[.id, .run_attempt, .event, .head_sha, .conclusion] | @tsv' <<< "$run")
  case $conclusion in
    success) ;;
    cancelled|skipped|neutral|stale)
      printf '%s run %s attempt %s concluded %s\n' "$workflow" "$id" "$attempt" "$conclusion" >&2
      return 1 ;;
    *) release_die "$workflow run $id attempt $attempt concluded $conclusion" ;;
  esac
  if [[ "$event" == pull_request ]] && ! pr_tested_tree "$id" "$attempt" "$head"; then
    printf 'Could not verify the tested tree of %s PR run %s attempt %s\n' "$workflow" "$id" "$attempt" >&2
    return 1
  fi
  printf 'Accepted %s run %s attempt %s (%s, head %s)\n' "$workflow" "$id" "$attempt" "$event" "$head" >&2
}

workflow_trusted() {
  local workflow=$1 exact pr=null
  exact=$(latest_run "$workflow" "$commit") || release_die "could not list $workflow runs for $commit"
  if [[ "$exact" != null ]] && completed "$exact"; then
    if accept_run "$workflow" "$exact"; then printf 'true\n'; return; fi
    exact=null
  fi
  if [[ -n "$merge_head" ]]; then
    pr=$(latest_run "$workflow" "$merge_head" pull_request) || release_die "could not list $workflow PR runs for $merge_head"
    # A completed equivalent PR can supply evidence while main CI is queued.
    if [[ "$pr" != null ]] && { [[ "$exact" == null ]] || completed "$pr"; }; then
      if accept_run "$workflow" "$pr"; then printf 'true\n'; return; fi
      pr=null
    fi
  fi
  if { [[ "$exact" != null ]] && accept_run "$workflow" "$exact"; } ||
    { [[ "$pr" != null ]] && accept_run "$workflow" "$pr"; }; then
    printf 'true\n'
  else
    printf 'No trusted %s run for %s\n' "$workflow" "$commit" >&2
    printf 'false\n'
  fi
}

ci=$(workflow_trusted ci.yml)
if [[ $ci_only == true ]]; then
  printf 'ci_trusted=%s\n' "$ci"
  exit 0
fi
e2e=$(workflow_trusted e2e.yml)
windows=false
if [[ ${WINDOWS_NEEDED:-false} == true ]]; then
  windows=$(workflow_trusted windows.yml)
fi
printf 'ci_trusted=%s\ne2e_trusted=%s\nwindows_trusted=%s\n' "$ci" "$e2e" "$windows"
