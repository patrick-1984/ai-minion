package releasecheck

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

const fakeEvidenceGit = `#!/usr/bin/env bash
set -euo pipefail
[ "$1" = -C ]
shift 2
case "$*" in
"rev-parse --verify refs/tags/$EVIDENCE_TAG^{commit}") echo "$EVIDENCE_COMMIT" ;;
'rev-parse --verify HEAD') echo "$EVIDENCE_CHECKOUT" ;;
"rev-parse --verify $EVIDENCE_COMMIT^{tree}") echo "$EVIDENCE_TREE" ;;
"rev-parse --verify $EVIDENCE_HEAD^{tree}") echo "$EVIDENCE_HEAD_TREE" ;;
"rev-list --parents -n 1 $EVIDENCE_COMMIT")
  echo "$EVIDENCE_COMMIT${EVIDENCE_PARENTS:+ $EVIDENCE_PARENTS}" ;;
"merge-base --is-ancestor $EVIDENCE_FIRST $EVIDENCE_HEAD") exit "$EVIDENCE_ANCESTOR_RESULT" ;;
*) exit 42 ;;
esac
`

const fakeEvidenceGH = `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == run ]]; then
  [ "$*" = 'run view --repo patrick-1984/ai-minion --job 100 --log' ]
  printf 'runner time ##[group]Run actions/checkout@%s\n' "$EVIDENCE_COMMIT"
  printf 'runner time [command]%s log -1 --format=%%H\n' "$EVIDENCE_GIT_COMMAND"
  printf 'runner time %s\n' "$EVIDENCE_TESTED_COMMIT"
  exit
fi
[ "$1" = api ]
shift
if [[ "$1" == --paginate ]]; then shift; fi
case "$1" in
repos/patrick-1984/ai-minion/actions/workflows/*/runs\?head_sha=*)
  workflow=${1#*/workflows/}
  workflow=${workflow%%/*}
  sha=${1#*head_sha=}
  sha=${sha%%&*}
  [ "${EVIDENCE_API_ERROR:-}" != "$workflow" ] || exit 1
  file="$FIXTURE_DIR/$workflow-$sha.json"
  if [ -f "$file" ]; then cat "$file"; else echo '{"workflow_runs":[]}'; fi ;;
repos/patrick-1984/ai-minion/actions/runs/*/attempts/*/jobs\?per_page=100)
  [ -z "$EVIDENCE_JOB_PATH" ] || [ "$1" = "$EVIDENCE_JOB_PATH" ] || exit 42
  printf '%s\n' '{"jobs":[{"id":100,"steps":[{"number":2,"name":"Run actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1","conclusion":"success"}]}]}' ;;
repos/patrick-1984/ai-minion/actions/runs/*)
  cat "$FIXTURE_DIR/run-${1##*/}.json" ;;
"repos/patrick-1984/ai-minion/git/commits/$EVIDENCE_TESTED_COMMIT")
  printf '{"sha":"%s","tree":{"sha":"%s"},"parents":[{"sha":"%s"},{"sha":"%s"}]}\n' \
    "$EVIDENCE_TESTED_COMMIT" "$EVIDENCE_TESTED_TREE" "$EVIDENCE_FIRST" "$EVIDENCE_HEAD" ;;
*) exit 42 ;;
esac
`

var (
	evidenceCommit = strings.Repeat("a", 40)
	evidenceFirst  = strings.Repeat("b", 40)
	evidenceHead   = strings.Repeat("c", 40)
	evidenceTree   = strings.Repeat("d", 40)
	evidenceTested = strings.Repeat("e", 40)
)

func newEvidenceFixture(t *testing.T) planFixture {
	t.Helper()
	needTools(t, "bash", "jq", "awk")
	dir := t.TempDir()
	p := planFixture{t: t, dir: dir, env: []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FIXTURE_DIR=" + dir, "EVIDENCE_API_ERROR=", "EVIDENCE_PARENTS=", "WINDOWS_NEEDED=false",
		"EVIDENCE_TAG=v1.2.3", "EVIDENCE_CHECKOUT=" + evidenceCommit, "EVIDENCE_JOB_PATH=",
		"EVIDENCE_COMMIT=" + evidenceCommit, "EVIDENCE_FIRST=" + evidenceFirst,
		"EVIDENCE_HEAD=" + evidenceHead, "EVIDENCE_ANCESTOR_RESULT=0",
		"EVIDENCE_GIT_COMMAND=/usr/bin/git",
		"EVIDENCE_TREE=" + evidenceTree, "EVIDENCE_HEAD_TREE=" + evidenceTree,
		"EVIDENCE_TESTED_COMMIT=" + evidenceTested, "EVIDENCE_TESTED_TREE=" + evidenceTree,
	}}
	p.write("git", fakeEvidenceGit)
	p.write("gh", fakeEvidenceGH)
	p.write("sleep", "#!/usr/bin/env bash\n[ \"$*\" = 15 ]\n")
	return p
}

func evidenceRun(id, attempt int, sha, event, status, conclusion string) string {
	return fmt.Sprintf(`{"id":%d,"run_attempt":%d,"head_sha":%q,"event":%q,"status":%q,"conclusion":%q}`,
		id, attempt, sha, event, status, conclusion)
}

func writeEvidenceRuns(p planFixture, workflow, sha string, runs ...string) {
	p.t.Helper()
	p.write(workflow+".yml-"+sha+".json", `{"workflow_runs":[`+strings.Join(runs, ",")+`]}`)
}

func checkEvidence(t *testing.T, p planFixture, code int, outputs string, log ...string) {
	t.Helper()
	checkEvidenceFor(t, p, []string{"v1.2.3"}, code, outputs, log...)
}

func checkEvidenceFor(t *testing.T, p planFixture, args []string, code int, outputs string, log ...string) {
	t.Helper()
	res := run(t, p.dir, p.env, "bash", append([]string{scriptPath(t, "scripts/release/ci-evidence.sh")}, args...)...)
	if res.code != code || res.stdout != outputs {
		t.Fatalf("evidence exited %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	mustContain(t, "evidence log", res.stderr, log...)
}

func TestCIEvidenceAndroidOnlyChecksCI(t *testing.T) {
	p := newEvidenceFixture(t)
	p.env = append(p.env, "EVIDENCE_TAG=android-v1.2.3", "EVIDENCE_API_ERROR=e2e.yml", "WINDOWS_NEEDED=true")
	args := []string{"--ci-only", "android-v1.2.3"}
	writeEvidenceRuns(p, "windows", evidenceCommit, evidenceRun(1, 1, evidenceCommit, "push", "completed", "failure"))
	checkEvidenceFor(t, p, args, 0, "ci_trusted=false\n", "No trusted ci.yml run")
	writeEvidenceRuns(p, "ci", evidenceCommit, evidenceRun(2, 1, evidenceCommit, "push", "completed", "success"))
	checkEvidenceFor(t, p, args, 0, "ci_trusted=true\n", "Accepted ci.yml run 2 attempt 1")
	writeEvidenceRuns(p, "ci", evidenceCommit,
		evidenceRun(2, 1, evidenceCommit, "push", "completed", "success"),
		evidenceRun(3, 2, evidenceCommit, "push", "completed", "failure"))
	checkEvidenceFor(t, p, args, 1, "", "ci.yml run 3 attempt 2 concluded failure")
}

func TestCIEvidenceAndroidChecksPRTreeAndAttempt(t *testing.T) {
	p := newEvidenceFixture(t)
	p.env = append(p.env, "EVIDENCE_TAG=android-v1.2.3", "EVIDENCE_PARENTS="+evidenceFirst+" "+evidenceHead,
		"EVIDENCE_JOB_PATH=repos/patrick-1984/ai-minion/actions/runs/10/attempts/2/jobs?per_page=100")
	args := []string{"--ci-only", "android-v1.2.3"}
	writeEvidenceRuns(p, "ci", evidenceHead, evidenceRun(10, 2, evidenceHead, "pull_request", "completed", "success"))
	checkEvidenceFor(t, p, args, 0, "ci_trusted=true\n", "Accepted ci.yml run 10 attempt 2")
	p.env = append(p.env, "EVIDENCE_TESTED_TREE=other")
	checkEvidenceFor(t, p, args, 0, "ci_trusted=false\n", "Could not verify the tested tree of ci.yml PR run 10 attempt 2")
}

func TestCIEvidenceChecksReleaseTagAndCheckout(t *testing.T) {
	p := newEvidenceFixture(t)
	for _, tag := range []string{"v1.2.3", "android-v01.2.3", "android-v1.2.3-rc.1", "android-v1.2.3^{commit}"} {
		checkEvidenceFor(t, p, []string{"--ci-only", tag}, 1, "", "invalid Android release tag")
	}
	checkEvidenceFor(t, p, []string{"android-v1.2.3"}, 1, "", "invalid release tag")
	p.env = append(p.env, "EVIDENCE_TAG=android-v1.2.3", "EVIDENCE_CHECKOUT="+evidenceHead)
	checkEvidenceFor(t, p, []string{"--ci-only", "android-v1.2.3"}, 1, "", "the checkout does not match android-v1.2.3")
	p.env = append(p.env, "EVIDENCE_TAG=v1.2.3-rc.1", "EVIDENCE_CHECKOUT="+evidenceCommit)
	checkEvidenceFor(t, p, []string{"v1.2.3-rc.1"}, 0, "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=false\n")
}

func TestCIEvidenceAcceptsExactSHA(t *testing.T) {
	p := newEvidenceFixture(t)
	writeEvidenceRuns(p, "ci", evidenceCommit,
		evidenceRun(10, 2, evidenceCommit, "push", "completed", "success"),
		evidenceRun(11, 1, evidenceHead, "push", "completed", "failure"))
	writeEvidenceRuns(p, "e2e", evidenceCommit, evidenceRun(12, 1, evidenceCommit, "workflow_dispatch", "completed", "success"))
	checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=true\nwindows_trusted=false\n", "Accepted ci.yml run 10 attempt 2", "Accepted e2e.yml run 12 attempt 1")
}

func TestCIEvidenceChecksPRTreeBeforeReusingIt(t *testing.T) {
	for _, tc := range []struct{ name, setting, trusted string }{
		{"identical with ancestor", "", "true"},
		{"different head tree", "EVIDENCE_HEAD_TREE=other", "false"},
		{"first parent is not an ancestor", "EVIDENCE_ANCESTOR_RESULT=1", "false"},
		{"PR tested a different tree", "EVIDENCE_TESTED_TREE=other", "false"},
		{"octopus merge", "EVIDENCE_PARENTS=" + evidenceFirst + " " + evidenceHead + " " + evidenceTested, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newEvidenceFixture(t)
			p.env = append(p.env, "EVIDENCE_PARENTS="+evidenceFirst+" "+evidenceHead)
			if tc.setting != "" {
				p.env = append(p.env, tc.setting)
			}
			writeEvidenceRuns(p, "ci", evidenceHead,
				evidenceRun(20, 1, evidenceHead, "pull_request", "completed", "success"),
				evidenceRun(21, 1, evidenceHead, "push", "completed", "failure"))
			var messages []string
			if tc.trusted == "true" {
				writeEvidenceRuns(p, "ci", evidenceCommit, evidenceRun(22, 1, evidenceCommit, "push", "queued", ""))
				messages = []string{"Accepted ci.yml run 20"}
			}
			checkEvidence(t, p, 0, "ci_trusted="+tc.trusted+"\ne2e_trusted=false\nwindows_trusted=false\n", messages...)
		})
	}
}

func TestCIEvidenceUsesTheLatestRunAndAttempt(t *testing.T) {
	for _, conclusion := range []string{"success", "failure", "timed_out", "startup_failure", "action_required"} {
		t.Run(conclusion, func(t *testing.T) {
			p := newEvidenceFixture(t)
			writeEvidenceRuns(p, "ci", evidenceCommit,
				evidenceRun(31, 1, evidenceCommit, "push", "in_progress", ""),
				evidenceRun(30, 1, evidenceCommit, "push", "completed", "success"))
			p.write("run-31.json", evidenceRun(31, 2, evidenceCommit, "push", "completed", conclusion))
			if conclusion == "success" {
				checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=false\nwindows_trusted=false\n", "Waiting for ci.yml run 31", "Accepted ci.yml run 31 attempt 2")
			} else {
				checkEvidence(t, p, 1, "", "Waiting for ci.yml run 31", "ci.yml run 31 attempt 2 concluded "+conclusion)
			}
		})
	}
}

func TestCIEvidenceSeparatesMissingRunsFromAPIErrors(t *testing.T) {
	p := newEvidenceFixture(t)
	checkEvidence(t, p, 0, "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=false\n", "No trusted ci.yml run", "No trusted e2e.yml run")
	p.env = append(p.env, "EVIDENCE_API_ERROR=e2e.yml")
	checkEvidence(t, p, 1, "", "could not list e2e.yml runs")
}

func TestCIEvidenceFallsBackAfterAnUnavailableMainRun(t *testing.T) {
	for _, conclusion := range []string{"cancelled", "skipped", "neutral", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			p := newEvidenceFixture(t)
			writeEvidenceRuns(p, "ci", evidenceCommit, evidenceRun(40, 1, evidenceCommit, "push", "completed", conclusion))
			checkEvidence(t, p, 0, "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=false\n", "No trusted ci.yml run")
			p.env = append(p.env, "EVIDENCE_PARENTS="+evidenceFirst+" "+evidenceHead)
			writeEvidenceRuns(p, "ci", evidenceHead, evidenceRun(41, 1, evidenceHead, "pull_request", "completed", "success"))
			checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=false\nwindows_trusted=false\n", "Accepted ci.yml run 41")
		})
	}
}

func TestCIEvidenceChecksWindowsOnlyForWindowsBuilds(t *testing.T) {
	p := newEvidenceFixture(t)
	const noEvidence = "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=false\n"
	writeEvidenceRuns(p, "windows", evidenceCommit, evidenceRun(50, 1, evidenceCommit, "push", "completed", "failure"))
	checkEvidence(t, p, 0, noEvidence)

	p.env = append(p.env, "WINDOWS_NEEDED=true")
	checkEvidence(t, p, 1, "", "windows.yml run 50 attempt 1 concluded failure")
	writeEvidenceRuns(p, "windows", evidenceCommit, evidenceRun(51, 1, evidenceCommit, "push", "completed", "success"))
	checkEvidence(t, p, 0, "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=true\n", "Accepted windows.yml run 51")
	writeEvidenceRuns(p, "windows", evidenceCommit)
	checkEvidence(t, p, 0, noEvidence, "No trusted windows.yml run")
}

func TestCIEvidenceReusesTheWindowsPRTestedTree(t *testing.T) {
	p := newEvidenceFixture(t)
	p.env = append(p.env, "WINDOWS_NEEDED=true", "EVIDENCE_PARENTS="+evidenceFirst+" "+evidenceHead,
		`EVIDENCE_GIT_COMMAND="C:\Program Files\Git\bin\git.exe"`)
	writeEvidenceRuns(p, "windows", evidenceHead, evidenceRun(61, 1, evidenceHead, "pull_request", "completed", "success"))
	checkEvidence(t, p, 0, "ci_trusted=false\ne2e_trusted=false\nwindows_trusted=true\n", "Accepted windows.yml run 61")
}

func TestCIEvidenceUsesPRWhenTheMainRunIsCancelledWhileWaiting(t *testing.T) {
	p := newEvidenceFixture(t)
	p.env = append(p.env, "EVIDENCE_PARENTS="+evidenceFirst+" "+evidenceHead)
	writeEvidenceRuns(p, "ci", evidenceCommit, evidenceRun(71, 1, evidenceCommit, "push", "in_progress", ""))
	writeEvidenceRuns(p, "ci", evidenceHead, evidenceRun(72, 1, evidenceHead, "pull_request", "in_progress", ""))
	p.write("run-71.json", evidenceRun(71, 1, evidenceCommit, "push", "completed", "cancelled"))
	p.write("run-72.json", evidenceRun(72, 1, evidenceHead, "pull_request", "completed", "success"))
	checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=false\nwindows_trusted=false\n",
		"ci.yml run 71 attempt 1 concluded cancelled", "Accepted ci.yml run 72")
}
