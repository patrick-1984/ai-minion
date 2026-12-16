package releasecheck

import (
	"regexp"
	"strings"
	"testing"
)

// jobBlock returns the text of one job of the workflow ("  name:" up to the
// next job).
func jobBlock(t *testing.T, doc, name string) string {
	t.Helper()
	jobs := section(t, doc, "jobs")
	re := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(name) + `:$`)
	loc := re.FindStringIndex(jobs)
	if loc == nil {
		t.Fatalf("job %q not found", name)
	}
	rest := jobs[loc[0]:]
	next := regexp.MustCompile(`(?m)\n  [a-z][a-z0-9-]*:\n`).FindStringIndex(rest[1:])
	if next == nil {
		return rest
	}
	return rest[:next[0]+1]
}

// Draft assembly requires source evidence or success from the corresponding
// reusable workflow as well as success from every selected builder.
func TestReleaseWorkflowTriggersAndGate(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/release.yml")
	on := section(t, doc, "on")
	mustContain(t, "on", on,
		`"v[0-9]+.[0-9]+.[0-9]+"`,
		`"v[0-9]+.[0-9]+.[0-9]+-rc.[0-9]+"`,
		"pull_request:", "workflow_dispatch:", "artifacts:", "scripts/release/**", "release/ARTIFACTS",
	)
	mustNotContain(t, "on", on, "branches:")
	plan := jobBlock(t, doc, "plan")
	mustContain(t, "plan job", plan, "inputs.artifacts", "scripts/release/select.sh", "GITHUB_OUTPUT",
		"GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}", "actions: read", "contents: write", "fetch-depth: 0",
		`ci_trusted: ${{ steps.evidence.outputs.ci_trusted }}`,
		`e2e_trusted: ${{ steps.evidence.outputs.e2e_trusted }}`,
		`scripts/release/ci-evidence.sh "$TAG"`, "sigstore/cosign-installer@")
	if strings.Index(plan, "scripts/release/select.sh") > strings.Index(plan, "scripts/release/ci-evidence.sh") {
		t.Error("the plan must verify the carry baseline before waiting for source evidence")
	}
	mustNotContain(t, "plan script", strings.Join(runSteps(plan), "\n"), "${{ inputs.artifacts }}")
	release := jobBlock(t, doc, "release")
	mustContain(t, "release job", release, "!cancelled() && github.ref_type == 'tag'",
		"id-token: write", "packages: write", "contents: write")
	needs := regexp.MustCompile(`needs:\n((?:      - .*\n)+)`).FindStringSubmatch(release)
	if needs == nil {
		t.Fatal("the release job has no needs list")
	}
	for _, j := range []string{"plan", "snapshot", "ci", "e2e"} {
		if !strings.Contains(needs[1], "- "+j+"\n") {
			t.Errorf("the release job must need %s", j)
		}
		jobBlock(t, doc, j)
		if j == "plan" || j == "snapshot" {
			mustContain(t, "release gate", release, "needs."+j+".result == 'success'")
			continue
		}
		mustContain(t, "release gate", release, "(needs.plan.outputs."+j+"_trusted == 'true' && needs."+j+".result == 'skipped') ||\n       needs."+j+".result == 'success'")
	}

	mustContain(t, "workflow env", section(t, doc, "env"), "KO_VERSION: v0.19.1", "COSIGN_VERSION: v3.1.4")
	for job, enabled := range map[string]string{
		"build-linux": "build_linux", "build-tray-macos": "build_tray_macos",
	} {
		if !strings.Contains(needs[1], "- "+job+"\n") {
			t.Errorf("the release job must need %s", job)
		}
		mustContain(t, job, jobBlock(t, doc, job), "needs: plan", "needs.plan.outputs."+enabled+" == 'true'")
		mustContain(t, "release gate", release,
			"needs.plan.outputs."+enabled+" == 'true' && needs."+job+".result == 'success'",
			"needs.plan.outputs."+enabled+" == 'false' && needs."+job+".result == 'skipped'")
	}
	// The Android job builds the Worker, the controller or both (independent selections).
	if !strings.Contains(needs[1], "- android-apk\n") {
		t.Error("the release job must need android-apk")
	}
	mustContain(t, "android-apk", jobBlock(t, doc, "android-apk"), "needs: plan",
		"needs.plan.outputs.build_android == 'true' || needs.plan.outputs.build_android_controller == 'true'",
		"worker: ${{ needs.plan.outputs.build_android == 'true' }}",
		"controller: ${{ needs.plan.outputs.build_android_controller == 'true' }}")
	mustContain(t, "release gate", release,
		"(needs.plan.outputs.build_android == 'true' || needs.plan.outputs.build_android_controller == 'true') &&\n        needs.android-apk.result == 'success'",
		"needs.plan.outputs.build_android == 'false' && needs.plan.outputs.build_android_controller == 'false' &&\n        needs.android-apk.result == 'skipped'")
	mustContain(t, "release job", release, "contains(fromJSON(needs.plan.outputs.built), 'android-controller')",
		"name: android-controller-signed")
	const selectedWindowsTray = "contains(fromJSON(needs.plan.outputs.built), 'tray-windows')"
	if !strings.Contains(needs[1], "- smoke-tray-windows\n") {
		t.Error("the release job must need the Windows tray smoke test")
	}
	mustContain(t, "release gate", release,
		selectedWindowsTray+" && needs.smoke-tray-windows.result == 'success'",
		"!"+selectedWindowsTray+" && needs.smoke-tray-windows.result == 'skipped'")
	windowsTray := jobBlock(t, doc, "smoke-tray-windows")
	mustContain(t, "exact Windows tray smoke job", windowsTray, "needs: [plan, build-linux]",
		selectedWindowsTray, "runs-on: windows-latest", "name: release-tray-windows",
		`$name = "minion-tray-$version-windows-amd64"`, `Join-Path "pkg" "$name.zip"`,
		"Expand-Archive", "Start-Process", "--version")
	mustNotContain(t, "exact Windows tray smoke job", windowsTray, "run-id:", "github-token:", "secrets.")
}

func TestReleaseWorkflowRequiresNativeWindowsEvidence(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/release.yml")
	const windowsArtifacts = "contains(fromJSON(needs.plan.outputs.built), 'worker-windows') || contains(fromJSON(needs.plan.outputs.built), 'tray-windows')"
	const selectedWindows = "(" + windowsArtifacts + ")"
	mustContain(t, "plan job", jobBlock(t, doc, "plan"), `windows_trusted: ${{ steps.evidence.outputs.windows_trusted }}`,
		"WINDOWS_NEEDED: ${{ "+strings.ReplaceAll(windowsArtifacts, "needs.plan", "steps.plan")+" }}")
	mustContain(t, "Windows trigger", section(t, readRepoFile(t, ".github/workflows/windows.yml"), "on"), "workflow_call:")
	mustContain(t, "Windows fallback", jobBlock(t, doc, "windows"), "needs: plan",
		"if: github.ref_type == 'tag' &&\n      "+selectedWindows+" &&\n      needs.plan.outputs.windows_trusted != 'true'",
		"uses: ./.github/workflows/windows.yml")
	mustContain(t, "release gate", jobBlock(t, doc, "release"),
		"      - windows\n",
		"(((!"+selectedWindows+" ||\n         needs.plan.outputs.windows_trusted == 'true') && needs.windows.result == 'skipped') ||\n       needs.windows.result == 'success')")
}

func TestReleaseAssemblesSameRunArtifactsBeforeSigning(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/release.yml")
	android := jobBlock(t, doc, "android-apk")
	mustContain(t, "Android release job", android, "github.ref_type == 'tag'", "uses: ./.github/workflows/android-apk.yml",
		"version: ${{ github.ref_name }}", "MINION_ANDROID_KEYSTORE_BASE64", "MINION_ANDROID_KEYSTORE_PASSWORD")
	release := jobBlock(t, doc, "release")
	mustContain(t, "release job", release, "name: android-apk-signed",
		"pattern: release-*", "merge-multiple: true", "path: dist")
	mustNotContain(t, "same-run downloads", release, "run-id:", "github-token:")
	previous := -1
	for _, step := range []string{"name: android-apk-signed", "scripts/release/carry.sh",
		"scripts/release/checksums.sh", "Verify the signatures just made", "Create or replace the draft release"} {
		index := strings.Index(release, step)
		if index <= previous {
			t.Fatalf("release step %q is missing or out of order", step)
		}
		previous = index
	}
}

func TestAndroidTagKeepsVetAndRaceFallback(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/android-release.yml")
	evidence := jobBlock(t, doc, "evidence")
	mustContain(t, "Android source evidence", evidence, "actions: read", "contents: read", "fetch-depth: 0",
		`ci_trusted: ${{ steps.evidence.outputs.ci_trusted }}`, `evidence=$(scripts/release/ci-evidence.sh --ci-only "$TAG")`,
		"ci_trusted=true|ci_trusted=false", "Invalid CI race evidence result", "exit 1")
	mustNotContain(t, "Android source evidence permissions", evidence, "secrets.", "contents: write", "id-token:")
	tests := jobBlock(t, doc, "tests")
	mustContain(t, "mandatory Android vet", tests, "go vet ./...", "GOOS=android GOARCH=arm64 go vet")
	mustNotContain(t, "mandatory Android vet", tests, "if:", "needs:", "continue-on-error", "actions: read")
	race := jobBlock(t, doc, "race")
	mustContain(t, "Android race fallback", race, "needs: evidence", "if: needs.evidence.outputs.ci_trusted == 'false'",
		"fail-fast: false", "shard: [1, 2, 3, 4, 5]", `SHARD: ${{ strategy.job-index }}`, `SHARD_COUNT: ${{ strategy.job-total }}`,
		`package_list="$(scripts/check-race-packages.sh shard "$SHARD" "$SHARD_COUNT")"`,
		`CGO_ENABLED=1 go test -race -timeout 20m -tags tmux "${packages[@]}"`)
	mustNotContain(t, "Android race fallback", race, "continue-on-error", "max-parallel:", "actions: read")
}

func TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/android-release.yml")
	build := jobBlock(t, doc, "android-apk")
	mustContain(t, "unsigned Android build", build, "uses: ./.github/workflows/android-apk.yml", "build_only: true")
	mustNotContain(t, "unsigned Android build", build, "needs:", "secrets:", "KEYSTORE")
	// android-v releases stay Worker-only: the controller is neither built nor signed there.
	mustNotContain(t, "android-v release", doc, "controller: true", "android-controller")
	reusable := readRepoFile(t, ".github/workflows/android-apk.yml")
	mustContain(t, "reusable Android build", reusable, "controller:\n        description: Build the Minion controller APK (android-controller); android-v releases leave it out\n        type: boolean\n        default: false",
		"env.BUILD_WORKER == 'true'", "env.BUILD_CONTROLLER == 'true'")
	signer := readRepoFile(t, ".github/workflows/android-sign.yml")
	mustContain(t, "reusable Android signing", signer, "if: inputs.worker", "if: inputs.controller", "sign-apk.sh --controller")
	sign := jobBlock(t, doc, "sign")
	mustContain(t, "Android signing gate", sign, "needs: [evidence, tests, race, android-apk]", "uses: ./.github/workflows/android-sign.yml",
		"!cancelled() && needs.evidence.result == 'success' && needs.tests.result == 'success' &&\n      needs.android-apk.result == 'success' &&",
		"((needs.evidence.outputs.ci_trusted == 'true' && needs.race.result == 'skipped') ||\n       (needs.evidence.outputs.ci_trusted == 'false' && needs.race.result == 'success'))",
		"MINION_ANDROID_KEYSTORE_BASE64", "MINION_ANDROID_KEYSTORE_PASSWORD")
	mustNotContain(t, "Android signing gate", sign, "always()", "continue-on-error")
	publish := jobBlock(t, doc, "release")
	mustContain(t, "Android publication gate", publish, "needs: sign", "name: android-apk-signed")
	mustNotContain(t, "Android publication gate", publish, "always()", "!cancelled()")

	apk := readRepoFile(t, ".github/workflows/android-apk.yml")
	buildAPK := jobBlock(t, apk, "build")
	// A reusable workflow sees the caller's event, including push for tags.
	// Its required version input distinguishes it from this workflow's PR runs.
	mustContain(t, "Android artifact selection", buildAPK,
		"BUILD_WORKER: ${{ (!inputs.version || inputs.worker) && 'true' || 'false' }}",
		"BUILD_CONTROLLER: ${{ (!inputs.version || inputs.controller) && 'true' || 'false' }}")
	mustContain(t, "native Android cache", buildAPK, "actions/cache/restore@", "actions/cache/save@",
		"android/native/versions.lock", "android/native/patches/**", "scripts/android/build-native.sh",
		"PRIME_NATIVE_CACHE: ${{ !inputs.version && github.event_name == 'push' && github.ref_type == 'branch' }}",
		"github.ref_name == github.event.repository.default_branch", "name: android-apk-unsigned")
	mustContain(t, "full release signing", jobBlock(t, apk, "sign"), "needs: build", "!inputs.build_only",
		"uses: ./.github/workflows/android-sign.yml")
}

// runSteps returns every "run:" step of a workflow as its command text: the
// value of a single-line "run: cmd", or the dedented lines of a "run: |"
// block. The workflow files are read as text on purpose (the project has no
// YAML library), which is enough because the steps are plain block scalars.
func runSteps(doc string) []string {
	var steps []string
	lines := strings.Split(doc, "\n")
	runRe := regexp.MustCompile(`^(\s*)(?:- )?run: (.*)$`)
	for i := 0; i < len(lines); i++ {
		m := runRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		if m[2] != "|" {
			steps = append(steps, strings.TrimSpace(m[2]))
			continue
		}
		// The block is every following line indented deeper than the key (blank
		// lines included); its indent is the one of its first line.
		keyIndent := len(m[1])
		if strings.HasPrefix(strings.TrimLeft(lines[i], " "), "- ") {
			keyIndent += 2
		}
		var block []string
		blockIndent := -1
		for i+1 < len(lines) {
			l := lines[i+1]
			indent := len(l) - len(strings.TrimLeft(l, " "))
			if strings.TrimSpace(l) != "" && indent <= keyIndent {
				break
			}
			if blockIndent < 0 && strings.TrimSpace(l) != "" {
				blockIndent = indent
			}
			block = append(block, l)
			i++
		}
		for j, l := range block {
			if len(l) >= blockIndent && blockIndent > 0 {
				block[j] = l[blockIndent:]
			}
		}
		steps = append(steps, strings.TrimSpace(strings.Join(block, "\n")))
	}
	return steps
}

// The fallback calls the entire source workflow at the release tag.
func TestReleaseWorkflowRunsTheCISuite(t *testing.T) {
	rel := readRepoFile(t, ".github/workflows/release.yml")
	fallback := jobBlock(t, rel, "ci")
	mustContain(t, "CI fallback", fallback, "needs: plan", "uses: ./.github/workflows/ci.yml",
		"if: github.ref_type == 'tag' && needs.plan.outputs.ci_trusted != 'true'")
	mustNotContain(t, "CI fallback", fallback, "steps:", "secrets:", "write")
	mustNotContain(t, "release workflow", rel, "  tests-lint:", "  tests-distro-tmux:",
		"  tests-tmux-3-8:", "  tests-tmux-3-0:", "  tests-vuln:", "  tests-cross:")
}

// The parser sees both single-line and block steps.
func TestRunStepsParser(t *testing.T) {
	doc := "env:\n  A: b\n  # c\n  D: \"e\"\njobs:\n  j:\n    steps:\n      - name: x\n        run: one\n" +
		"      - name: y\n        run: |\n          set -e\n\n          two\n            indented\n      - name: z\n        run: three\n"
	got := runSteps(doc)
	want := []string{"one", "set -e\n\ntwo\n  indented", "three"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("runSteps = %q, want %q", got, want)
	}
}

// Every action is pinned to a commit SHA. Only the publisher can make the
// draft public or move a channel tag.
func TestReleaseWorkflowIsPinnedAndNeverPublishes(t *testing.T) {
	pinned := regexp.MustCompile(`^[\w./-]+@[0-9a-f]{40}( #.*)?$`)
	local := regexp.MustCompile(`^\./\.github/workflows/[\w.-]+\.yml$`)
	for _, path := range []string{".github/workflows/release.yml", ".github/workflows/android-apk.yml", ".github/workflows/android-sign.yml", ".github/workflows/tray.yml"} {
		doc := readRepoFile(t, path)
		for _, m := range regexp.MustCompile(`(?m)^\s*(?:- )?uses: (.*)$`).FindAllStringSubmatch(doc, -1) {
			if u := strings.TrimSpace(m[1]); !pinned.MatchString(u) && !local.MatchString(u) {
				t.Errorf("%s action %q is not pinned to a commit SHA", path, m[1])
			}
		}
		mustNotContain(t, path, doc, "gh release edit", "--draft=false", "--prerelease", "--latest",
			"imagetools create", "docker tag ", "docker push", "password ${{", "--password ", "-p ${{")
		if strings.Contains(doc, "docker login") && !strings.Contains(doc, "--password-stdin") {
			t.Errorf("%s docker login must read the token from stdin", path)
		}
	}
	mustNotContain(t, "tray.yml", readRepoFile(t, ".github/workflows/tray.yml"), "gh release", "contents: write", "gh api")
}

// The workflow binds the signed manifest and image to the new tag, verifies
// every signature, and uploads a draft only after verification.
func TestReleaseWorkflowAttachesManifestAndBootstrap(t *testing.T) {
	release := jobBlock(t, readRepoFile(t, ".github/workflows/release.yml"), "release")
	mustContain(t, "release job", release,
		"bootstrap.sh install.sh install.ps1 android.sh esp32.sh",
		"scripts/release-manifest.sh --version",
		`--components "$COMPONENTS"`,
		`--protocol-min "$MINION_PROTOCOL_MIN"`,
		"--checksums dist/checksums.txt",
		"scripts/release/sign.sh dist/checksums.txt dist/release-manifest.json",
		"cosign verify-blob",
		"--certificate-identity",
		"https://token.actions.githubusercontent.com",
		"cosign verify",
		"docker buildx imagetools inspect",
		`"arm/v7"`,
		"id: image",
		`--image "$IMAGE_REF"`,
		"SIGNER_IDENTITY: https://github.com/${{ github.repository }}/.github/workflows/release.yml@${{ github.ref }}")
	sign := readRepoFile(t, "scripts/release/sign.sh")
	mustContain(t, "metadata signer", sign, `cosign sign-blob --yes --bundle "$file.sigstore.json"`)
	mustNotContain(t, "metadata signer", sign, "--key", "COSIGN_PASSWORD")
	mustNotContain(t, "release job", release, "crane digest", "docker manifest inspect", "docker pull", "skopeo")
	resolve := strings.Index(release, "Build or carry the Hub image")
	verify := strings.Index(release, "Verify the signatures just made")
	if resolve < 0 || verify < resolve {
		t.Fatal("the image must be resolved before signature verification")
	}
	if after := release[verify:]; strings.Contains(after, "minion:${TAG}") || strings.Contains(after, "minion:$TAG") {
		t.Error("steps after digest resolution must use the pinned image reference")
	}
}

func TestSnapshotJob(t *testing.T) {
	doc := readRepoFile(t, ".github/workflows/release.yml")
	s := jobBlock(t, doc, "snapshot")
	mustNotContain(t, "snapshot job", s, "packages: write", "id-token: write", "contents: write")
	mustContain(t, "snapshot job", s, "make snapshot", "scripts/assert-image-platforms.sh",
		"version: ${{ env.KO_VERSION }}", "go test -race -count=1 ./scripts/releasecheck/...",
		"go version -m", "GOARM=7", "version: v$v", "scripts/assert-native-packages.sh dist")
	if smoke, image := strings.Index(s, "Assert the version and architecture"), strings.Index(s, "Assert the Hub image platforms"); smoke < 0 || image <= smoke {
		t.Error("the native smoke checks and image platform assertion must be separate steps")
	}
	mk := readRepoFile(t, "Makefile")
	mustContain(t, "Makefile snapshot", mk, "snapshot:")
	packageChecks := readRepoFile(t, "scripts/assert-native-packages.sh")
	mustContain(t, "native package checks", packageChecks,
		"/usr/lib/systemd/system/minion-worker@.service", "dpkg-deb -c", "rpm -qlp", "grep -w tmux",
		`diff - "$root/deploy/systemd/minion-worker@.service"`)
}

func TestReleaseJobBindsTheTagAndRejectsPublishedReleases(t *testing.T) {
	release := jobBlock(t, readRepoFile(t, ".github/workflows/release.yml"), "release")
	check := strings.Index(release, "The release must be absent or still a draft (before anything is pushed)")
	image := strings.Index(release, "Build or carry the Hub image")
	draft := strings.Index(release, "Create or replace the draft release")
	if check < 0 || image < check || draft < image {
		t.Fatalf("published-release protection, image build and draft creation are missing or out of order")
	}
	mustContain(t, "published-release check", release[check:image], "set -euo pipefail", `release_draft_state "$TAG"`)
	mustContain(t, "draft creation", release[draft:], `scripts/release/publish-draft.sh "$TAG" "$PREVIOUS" dist`,
		"The release must still be a draft", `[ "$(release_draft_state "$TAG")" = draft ]`)
	helper := readRepoFile(t, "scripts/release/publish-draft.sh")
	mustContain(t, "draft helper", helper, `state=$(release_draft_state "$tag")`, "gh release create", "--draft", "--verify-tag")
	mustContain(t, "release tag", release, "TAG: ${{ github.ref_name }}")
}
