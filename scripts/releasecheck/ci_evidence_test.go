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
'rev-parse --verify refs/tags/v1.2.3^{commit}'|'rev-parse --verify HEAD') echo "$EVIDENCE_COMMIT" ;;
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
  printf '%s\n' 'runner time [command]/usr/bin/git log -1 --format=%H'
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
		"FIXTURE_DIR=" + dir, "EVIDENCE_API_ERROR=", "EVIDENCE_PARENTS=",
		"EVIDENCE_COMMIT=" + evidenceCommit, "EVIDENCE_FIRST=" + evidenceFirst,
		"EVIDENCE_HEAD=" + evidenceHead, "EVIDENCE_ANCESTOR_RESULT=0",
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
	res := run(t, p.dir, p.env, "bash", scriptPath(t, "scripts/release/ci-evidence.sh"), "v1.2.3")
	if res.code != code || res.stdout != outputs {
		t.Fatalf("evidence exited %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	mustContain(t, "evidence log", res.stderr, log...)
}

func TestCIEvidenceAcceptsExactSHA(t *testing.T) {
	p := newEvidenceFixture(t)
	writeEvidenceRuns(p, "ci", evidenceCommit,
		evidenceRun(10, 2, evidenceCommit, "push", "completed", "success"),
		evidenceRun(11, 1, evidenceHead, "push", "completed", "failure"))
	writeEvidenceRuns(p, "e2e", evidenceCommit, evidenceRun(12, 1, evidenceCommit, "workflow_dispatch", "completed", "success"))
	checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=true\n", "Accepted ci.yml run 10 attempt 2", "Accepted e2e.yml run 12 attempt 1")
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
			checkEvidence(t, p, 0, "ci_trusted="+tc.trusted+"\ne2e_trusted=false\n", messages...)
		})
	}
}

func TestCIEvidenceUsesTheLatestRunAndAttempt(t *testing.T) {
	for _, conclusion := range []string{"success", "failure"} {
		t.Run(conclusion, func(t *testing.T) {
			p := newEvidenceFixture(t)
			writeEvidenceRuns(p, "ci", evidenceCommit,
				evidenceRun(31, 1, evidenceCommit, "push", "in_progress", ""),
				evidenceRun(30, 1, evidenceCommit, "push", "completed", "success"))
			p.write("run-31.json", evidenceRun(31, 2, evidenceCommit, "push", "completed", conclusion))
			if conclusion == "failure" {
				checkEvidence(t, p, 1, "", "Waiting for ci.yml run 31", "ci.yml run 31 attempt 2 concluded failure")
			} else {
				checkEvidence(t, p, 0, "ci_trusted=true\ne2e_trusted=false\n", "Waiting for ci.yml run 31", "Accepted ci.yml run 31 attempt 2")
			}
		})
	}
}

func TestCIEvidenceSeparatesMissingRunsFromAPIErrors(t *testing.T) {
	p := newEvidenceFixture(t)
	checkEvidence(t, p, 0, "ci_trusted=false\ne2e_trusted=false\n", "No trusted ci.yml run", "No trusted e2e.yml run")
	p.env = append(p.env, "EVIDENCE_API_ERROR=e2e.yml")
	checkEvidence(t, p, 1, "", "could not list e2e.yml runs")
}
