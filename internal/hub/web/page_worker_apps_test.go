package web

import (
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The app install panel: an Android Worker with app.install.v1 lists the APKs
// of its Minion files folder and the last install; Install sends app_install
// with the path and allow_new for the owner only and shows the outcome; a
// Worker without the feature shows nothing.
func TestWorkerAppsPanel(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online = "android", true
	w.Features = append(w.Features, proto.FeatureAppInstallV1)
	w.Ops = append(w.Ops, ops.OpAppInstall, ops.OpAppInstallStatus)
	bob := wBobInfo
	bob.OS, bob.Online, bob.Features, bob.Ops = "android", true, w.Features, w.Ops
	signer := strings.Repeat("ab", 32)
	status := ops.AppInstallStatus{Ready: true, Files: []ops.AppInstallFile{{Path: "player.apk", Size: 1234}},
		Last: &ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Label: "Player", Package: "org.example.player",
			VersionName: "2.1", VersionCode: 21, SignerSHA256: signer, Path: "player.apk"}}
	install := ops.AppInstallResult{Outcome: ops.AppInstallNeedsConfirmation, Label: "Player", Path: "player.apk"}
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}}).
		reply(ops.OpAppInstallStatus, status).
		on(ops.OpAppInstall, func(map[string]any) (any, error) { return install, nil })
	connect(t, f)
	s, _ := listServer(t, d, d)

	body := get(t, s, "/w/w1/apps", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, `id="apps-section"`, "Install an app from Minion files", "player.apk", "1234 bytes", `name="path" value="player.apk"`,
		"Player is installed.", "org.example.player", "2.1", "(code 21)", signer,
		`hx-post="/w/w1/apps"`)
	if len(f.called(ops.OpAppInstall)) != 0 {
		t.Fatal("a GET installed an app")
	}
	// AND-15: no tick gates Install.
	if strings.Contains(body, `type="checkbox"`) || strings.Contains(body, "allow_new") {
		t.Fatal("the panel still has the allow_new checkbox")
	}

	// One Install sends the explicit install intent (and allow_new for an
	// older Worker), whatever the form carries.
	rec := post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"player.apk"}})
	mustHave(t, rec.Body.String(), "Android asks to confirm the install of Player on the device")
	calls := f.called(ops.OpAppInstall)
	if len(calls) != 1 || calls[0].Args["worker_id"] != w.ID || calls[0].Args["path"] != "player.apk" ||
		calls[0].Args["intent"] != ops.AppInstallIntentInstall || calls[0].Args["allow_new"] != true {
		t.Fatalf("calls = %+v", calls)
	}
	install = ops.AppInstallResult{Outcome: ops.AppInstallAlreadyInstalled, Label: "Player"}
	rec = post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"player.apk"}, "allow_new": {"0"}})
	mustHave(t, rec.Body.String(), "Player is already installed at this version.")
	if calls := f.called(ops.OpAppInstall); len(calls) != 2 || calls[1].Args["intent"] != ops.AppInstallIntentInstall {
		t.Fatalf("calls = %+v", calls)
	}
	// A path that is not an APK of the folder is not sent.
	rec = post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"../x.apk"}})
	mustHave(t, rec.Body.String(), "Choose an .apk file")
	// A refusal of the Hub is shown.
	f.on(ops.OpAppInstall, func(map[string]any) (any, error) {
		return nil, &OpError{Status: 403, Code: "forbidden", Message: "not allowed"}
	})
	rec = post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"player.apk"}})
	mustHave(t, rec.Body.String(), "not allowed")
	if n := len(f.called(ops.OpAppInstall)); n != 3 {
		t.Fatalf("app_install calls = %d, want 3", n)
	}

	// Gate B finding 3: a listed file with its digest is installed bound to
	// those bytes.
	f.on(ops.OpAppInstall, func(map[string]any) (any, error) { return install, nil })
	sum := strings.Repeat("cd", 32)
	status.Files = []ops.AppInstallFile{{Path: "player.apk", Size: 1234, SHA256: sum}}
	f.reply(ops.OpAppInstallStatus, status)
	mustHave(t, get(t, s, "/w/w1/apps", "X-Test-Session", "alice:user").Body.String(), `name="pick" value="`+sum+`:player.apk"`)
	post(t, s, "/w/w1/apps", "alice:user", url.Values{"pick": {sum + ":player.apk"}})
	if calls := f.called(ops.OpAppInstall); len(calls) != 4 || calls[3].Args["path"] != "player.apk" || calls[3].Args["sha256"] != sum {
		t.Fatalf("calls = %+v", calls)
	}
	// A malformed digest is not sent.
	post(t, s, "/w/w1/apps", "alice:user", url.Values{"pick": {"xyz:player.apk"}})
	if n := len(f.called(ops.OpAppInstall)); n != 4 {
		t.Fatalf("a malformed digest was sent (%d calls)", n)
	}
	// Recheck residual 03: a file listed without a digest is hashed by the
	// Worker for the install, never sent path-only when it can be hashed.
	onDemand := strings.Repeat("ef", 32)
	f.on(ops.OpAppInstallStatus, func(a map[string]any) (any, error) {
		st := status
		if h, _ := a["hash"].(string); h != "" {
			st.Hashed = &ops.AppInstallFile{Path: h, Size: 1234, SHA256: onDemand}
		}
		return st, nil
	})
	post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"player.apk"}})
	if calls := f.called(ops.OpAppInstall); len(calls) != 5 || calls[4].Args["sha256"] != onDemand {
		t.Fatalf("on-demand digest: calls = %+v", calls)
	}

	// Bob's Worker: alice may not install; nothing is called.
	post(t, s, "/w/w2/apps", "alice:user", url.Values{"path": {"player.apk"}})
	if n := len(f.called(ops.OpAppInstall)); n != 5 {
		t.Fatal("app_install was called for a person who may not operate the worker")
	}

	// A Worker without the feature: the panel renders nothing.
	w.Features = nil
	f.reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}})
	if body := get(t, s, "/w/w1/apps", "X-Test-Session", "alice:user").Body.String(); strings.TrimSpace(body) != "" {
		t.Fatalf("a worker without app.install.v1 shows the panel: %q", body)
	}
}

func TestAppOutcomeTexts(t *testing.T) {
	for _, tc := range []struct {
		r    ops.AppInstallResult
		want string
	}{
		{ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Package: "org.example"}, "org.example is installed."},
		{ops.AppInstallResult{Outcome: ops.AppInstallInstalling, Path: "a.apk"}, "a.apk is being installed"},
		{ops.AppInstallResult{Outcome: ops.AppInstallFailed, Reason: "not enough storage"}, "Failed: not enough storage"},
		{ops.AppInstallResult{Outcome: ops.AppInstallNeedsConfirmation, Label: "TV"}, "confirm the install of TV"},
	} {
		if got := appOutcome(tc.r).Text; !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.r.Outcome, got, tc.want)
		}
	}
}

// AND-19 and AND-36: a Worker with the install jobs shows every job with its
// id, phase, cause and next action, follows a running job by its id (poll
// URL; 204 while nothing changed), lists folders and pages, and passes the
// form's submission id so a repeated POST is the same job.
func TestWorkerAppsPanelJobs(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online = "android", true
	w.Features = proto.NormaliseFeatures(append(w.Features, proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1))
	w.Ops = append(w.Ops, ops.OpAppInstall, ops.OpAppInstallStatus, ops.OpAppInstallCancel)
	waiting := ops.AppInstallResult{JobID: "job-wait-1", Phase: ops.AppJobWaitingForAndroid, Outcome: ops.AppInstallNeedsConfirmation,
		Label: "Player", Reason: "Android asks for a confirmation on the device", ReasonCode: ops.AppReasonConfirmOnDevice,
		NextAction: "confirm the install on the device before it expires"}
	done := ops.AppInstallResult{JobID: "job-done-2", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled, Package: "org.example.tv"}
	status := ops.AppInstallStatus{Ready: true, FilesState: ops.AppFilesOK, Files: []ops.AppInstallFile{{Path: "player.apk", Size: 1}},
		Dirs: []string{"nested"}, NextCursor: "player.apk", Jobs: []ops.AppInstallResult{waiting, done},
		Limits: &ops.AppInstallLimits{MaxAPKBytes: ops.AppInstallMaxBytes, FreeBytes: 3 << 30, MaxUploadBytes: 512 << 20, MaxInstallBytes: 512 << 20}}
	var statusArgs []map[string]any
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		on(ops.OpAppInstallStatus, func(a map[string]any) (any, error) {
			statusArgs = append(statusArgs, a)
			st := status
			if a["id"] == waiting.JobID {
				j := waiting
				st.Job = &j
			}
			return st, nil
		}).
		on(ops.OpAppInstall, func(map[string]any) (any, error) { return waiting, nil })
	connect(t, f)
	s, _ := listServer(t, d, d)

	body := get(t, s, "/w/w1/apps", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, "job-wait-1", "waiting_for_android", "Android asks for a confirmation", "(confirm_on_device)",
		"Next: confirm the install", "job-done-2", "org.example.tv", "data-apps-poll", `hx-trigger="apps-poll queue:none"`,
		"job=job-wait-1", "nested/", "More files", "can be copied here and installed now", `name="submission"`)
	poll := strings.TrimPrefix(between(t, body, `hx-get="/w/w1/apps?job=`, `" hx-trigger`), `hx-get="/w/w1/apps?`)
	// The poll asks by the job's id (the first answer adds the job's
	// facts); while nothing changed it is 204.
	rec := get(t, s, "/w/w1/apps?"+strings.ReplaceAll(poll, "&amp;", "&"), "X-Test-Session", "alice:user")
	mustHave(t, rec.Body.String(), "<h3>Install job</h3>", "Next</dt><dd>confirm the install")
	poll = strings.TrimPrefix(between(t, rec.Body.String(), `hx-get="/w/w1/apps?job=`, `" hx-trigger`), `hx-get="/w/w1/apps?`)
	rec = get(t, s, "/w/w1/apps?"+strings.ReplaceAll(poll, "&amp;", "&"), "X-Test-Session", "alice:user")
	if rec.Code != 204 {
		t.Fatalf("an unchanged poll = %d %q", rec.Code, rec.Body.String())
	}
	if last := statusArgs[len(statusArgs)-1]; last["id"] != waiting.JobID {
		t.Fatalf("the poll did not ask by id: %+v", last)
	}
	// A finished job: no poll any more.
	status.Jobs = []ops.AppInstallResult{done}
	waiting.Phase, waiting.Outcome = ops.AppJobInstalled, ops.AppInstallInstalled
	body = get(t, s, "/w/w1/apps?job=job-wait-1", "X-Test-Session", "alice:user").Body.String()
	if strings.Contains(body, "data-apps-poll") {
		t.Fatal("a finished job is still polled")
	}
	// Folder navigation asks for that folder.
	get(t, s, "/w/w1/apps?dir=nested", "X-Test-Session", "alice:user")
	if last := statusArgs[len(statusArgs)-1]; last["dir"] != "nested" {
		t.Fatalf("folder args = %+v", last)
	}
	// Install: the job's id in the answer; the form's submission id is sent.
	waiting.Phase, waiting.Outcome = ops.AppJobWaitingForAndroid, ops.AppInstallNeedsConfirmation
	rec = post(t, s, "/w/w1/apps", "alice:user", url.Values{"path": {"player.apk"}, "submission": {"sub123"}})
	mustHave(t, rec.Body.String(), "Job job-wait-1.")
	calls := f.called(ops.OpAppInstall)
	if len(calls) != 1 || calls[0].Args["submission_id"] != "sub123" || calls[0].Args["intent"] != ops.AppInstallIntentInstall {
		t.Fatalf("install calls = %+v", calls)
	}
}

// TestAppsPollScript runs static/apps-poll.js against a DOM stub
// (testdata/apps_poll_test.js).
func TestAppsPollScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs(filepath.Join("testdata", "apps_poll_test.js"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("static", "apps-poll.js"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, script, src).CombinedOutput(); err != nil {
		t.Fatalf("apps-poll.js: %v\n%s", err, out)
	}
}

// Gate 18: an empty Minion files folder names the command that works as
// written: the Worker id alone (no session) and a ./ source.
func TestWorkerAppsEmptyStateCommand(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online = "android", true
	w.Features = append(w.Features, proto.FeatureAppInstallV1)
	w.Ops = append(w.Ops, ops.OpAppInstall, ops.OpAppInstallStatus)
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpAppInstallStatus, ops.AppInstallStatus{Ready: true})
	connect(t, f)
	s, _ := listServer(t, d, d)
	body := get(t, s, "/w/w1/apps", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, "<code>minion files push --target "+w.ID+" ./app.apk</code>")
	mustNotHave(t, body, "&lt;session&gt;")
}
