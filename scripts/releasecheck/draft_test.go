package releasecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeDraftGit = `#!/usr/bin/env bash
set -euo pipefail
[ "$1" = -C ]
[ "$3 $4 $5" = "log --no-show-signature --format=%h%x09%s" ]
[ "$6" = "$GIT_RANGE" ]
printf '3333333\tzz add validation\n2222222\tdocs: update docs\n1414141\taa build workers\n1111111\ttest: exercise workers\n'
`

const fakeDraftGitHub = `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  api)
    [ "$2" = --paginate ]
    [ "$3" = repos/patrick-1984/ai-minion/releases ]
    [ "$4" = --jq ]
    [ "$DRAFT_STATE" != error ] || exit 23
    printf '%s' "$DRAFT_STATE"
    ;;
  release)
    printf '%s\n' "$*" >>"$RELEASE_CALLS"
    if [ "$2" = create ]; then cat >"$RELEASE_NOTES"; fi
    ;;
  *) exit 20 ;;
esac
`

func TestReleaseDraftReplacementNeverDeletesPublicRelease(t *testing.T) {
	needTools(t, "bash")
	for _, tc := range []struct {
		name, state, tag, previous string
		wantDelete, wantFailure    bool
	}{
		{"first release", "", "v0.35.1", "", false, false},
		{"replace stable draft", "true", "v0.35.1", "v0.35.0", true, false},
		{"replace prerelease draft", "true", "v0.35.1-rc.2", "v0.35.0", true, false},
		{"published release", "false", "v0.35.1", "v0.35.0", false, true},
		{"ambiguous release", "true\nfalse", "v0.35.1", "v0.35.0", false, true},
		{"release lookup failed", "error", "v0.35.1", "v0.35.0", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, dist := t.TempDir(), t.TempDir()
			calls, notes := filepath.Join(bin, "calls"), filepath.Join(bin, "notes")
			writeReleaseFixture(t, bin, "git", fakeDraftGit)
			writeReleaseFixture(t, bin, "gh", fakeDraftGitHub)
			writeReleaseFixture(t, dist, "release-manifest.json", "{}")
			ref := "refs/tags/" + tc.tag
			if tc.previous != "" {
				ref = "refs/tags/" + tc.previous + ".." + ref
			}
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "GIT_RANGE=" + ref,
				"DRAFT_STATE=" + tc.state, "RELEASE_CALLS=" + calls, "RELEASE_NOTES=" + notes}
			res := run(t, dist, env, "bash", scriptPath(t, "scripts/release/publish-draft.sh"), tc.tag, tc.previous, dist)
			recorded, err := os.ReadFile(calls)
			if tc.wantFailure {
				if res.code == 0 || !os.IsNotExist(err) {
					t.Fatalf("release lookup must succeed and name a draft before any deletion or creation (exit %d): %s (%v): %s", res.code, recorded, err, res.combined())
				}
				return
			}
			if res.code != 0 || err != nil {
				t.Fatalf("exit %d: %s (%v)", res.code, res.combined(), err)
			}
			flags := ""
			if strings.Contains(tc.tag, "-rc.") {
				flags = " --prerelease"
			}
			want := "release create " + tc.tag + " --repo patrick-1984/ai-minion --draft --verify-tag --title " + tc.tag +
				" --notes-file -" + flags + " ./release-manifest.json\n"
			if tc.wantDelete {
				want = "release delete " + tc.tag + " --repo patrick-1984/ai-minion --yes\n" + want
			}
			if string(recorded) != want {
				t.Errorf("release calls = %q, want %q", recorded, want)
			}
			body, err := os.ReadFile(notes)
			const wantNotes = "## Changelog\n\n* 1414141 aa build workers\n* 3333333 zz add validation\n"
			if err != nil || string(body) != wantNotes {
				t.Errorf("release notes = %q (%v), want %q", body, err, wantNotes)
			}
		})
	}
}
