package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// listing is a workers_list answer with the Workers of the update tests.
func listing(ws ...ops.WorkerInfo) ops.WorkersListResult {
	if len(ws) == 0 {
		ws = []ops.WorkerInfo{{ID: "w1", Name: "laptop", Online: true, Build: "v0.8.2", Features: []string{proto.FeatureSelfUpdate}}}
	}
	return ops.WorkersListResult{Workers: ws}
}

func withHubVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

var wOld = WorkerRow{ID: "w1", Name: "laptop", Owner: "alice", Kind: ops.WorkerKindPrivate, Online: true, Version: "3.0", Build: "v0.8.2", SelfUpdate: true}

// An admin sees "v0.8.2 → v0.9.0" with Update and "Update all outdated"; a
// user sees the arrow only; a Worker that cannot update itself shows why.
func TestWorkersPageOffersTheUpdateToAdminsOnly(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	blocked := wOld
	blocked.ID, blocked.Name, blocked.SelfUpdate, blocked.UpdateBlock = "w2", "nas", false, "installed by a package: upgrade it with apt or dnf"
	current := wOld
	current.ID, current.Name, current.Build = "w3", "fresh", "v0.9.0"
	admin := Dashboard{Admin: true, Workers: []WorkerRow{wOld, blocked, current}}
	user := Dashboard{Workers: []WorkerRow{wOld}}
	s, _ := listServer(t, user, admin)
	body := get(t, s, "/workers?scope=all", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `data-build="v0.8.2"`, `→ v0.9.0`, `action="/workers/w1/update"`, `Update all outdated (1)`,
		`(installed by a package: upgrade it with apt or dnf)`)
	mustNotHave(t, body, `action="/workers/w2/update"`, `action="/workers/w3/update"`)
	body = get(t, s, "/workers", "X-Test-Session", userHeader).Body.String()
	mustHave(t, body, `→ v0.9.0`)
	mustNotHave(t, body, `/update"`, `Update all outdated`)
}

// A development build of the Hub offers no update.
func TestDevHubOffersNoWorkerUpdate(t *testing.T) {
	withHubVersion(t, "dev")
	s, _ := listServer(t, Dashboard{Admin: true, Workers: []WorkerRow{wOld}}, Dashboard{Admin: true, Workers: []WorkerRow{wOld}})
	mustNotHave(t, get(t, s, "/workers", "X-Test-Session", adminHeader).Body.String(), `→`, `/update"`)
}

// The Update button sends worker_update with the Hub's exact release.
func TestWorkerUpdatePostsTheHubRelease(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true, From: "v0.8.2", To: "v0.9.0"}).reply(ops.OpWorkersList, listing())
	connect(t, f)
	s := adminServer(t)
	rec := post(t, s, "/workers/w1/update", adminHeader, url.Values{})
	if rec.Code != 200 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 1 || calls[0].Args["worker_id"] != "w1" || calls[0].Args["version"] != "v0.9.0" || calls[0].Args["force"] != nil {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestWorkerUpdateRefusalIsShown(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Reason: "refusing a downgrade from v0.9.1"}).reply(ops.OpWorkersList, listing())
	connect(t, f)
	rec := post(t, adminServer(t), "/workers/w1/update", adminHeader, url.Values{})
	mustHave(t, rec.Body.String(), "refusing a downgrade from v0.9.1")
}

// "Update all outdated" keeps the scope of the page it was on.
func TestUpdateAllKeepsThePageScope(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	for _, tc := range []struct {
		form url.Values
		all  any
	}{{url.Values{}, nil}, {url.Values{"scope": {"all"}}, true}} {
		f := newFakeOps().reply(ops.OpWorkersList, ops.WorkersListResult{})
		connect(t, f)
		_ = post(t, adminServer(t), "/workers/update-all", adminHeader, tc.form)
		calls := f.called(ops.OpWorkersList)
		if len(calls) != 1 || calls[0].Args["all"] != tc.all {
			t.Errorf("form %v: workers_list args %+v", tc.form, calls)
		}
	}
}

// A54: in the Workers list, New session and Forget sit in one row; Forget asks
// for confirmation first.
func TestWorkersRowHasNewSessionAndForgetInline(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	cur := wOld
	cur.Build = "v0.9.0"
	d := Dashboard{Admin: true, Workers: []WorkerRow{cur}}
	s, _ := listServer(t, d, d)
	body := get(t, s, "/workers?scope=all", "X-Test-Session", adminHeader).Body.String()
	i := strings.Index(body, `<div class="action-row">`)
	j := strings.Index(body, `data-control="forget"`)
	k := strings.Index(body, `data-control="new-session"`)
	if i < 0 || j < i || k < i {
		t.Fatalf("New session and Forget are not in one action row:\n%s", body)
	}
	mustHave(t, body, `hx-post="/workers/w1/remove"`, `hx-confirm="Forget worker laptop of alice (id w1)?`)
}

// A failed attempt is shown next to the Update button on the Workers page and
// on the Worker page.
func TestUpdateFailureIsShownOnBothPages(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	failed := wOld
	failed.UpdateFailed = "Update to v0.9.0 failed: v0.9.0 is not published on GitHub yet (2026-11-23 10:00 UTC)"
	d := Dashboard{Admin: true, Workers: []WorkerRow{failed}}
	s, _ := listServer(t, d, d)
	for _, path := range []string{"/workers", "/workers/w1"} {
		body := get(t, s, path, "X-Test-Session", adminHeader).Body.String()
		mustHave(t, body, `data-update-failed`, `Update to v0.9.0 failed: v0.9.0 is not published on GitHub yet`)
	}
	body := get(t, s, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `action="/workers/w1/update"`)
}

// A release the Hub cannot see publicly gets a disabled button and the reason.
func TestUpdateIsDisabledForAnUnpublishedRelease(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	SetPublishedSource(func(tag string) (bool, bool) { return false, true })
	t.Cleanup(func() { SetPublishedSource(nil) })
	d := Dashboard{Admin: true, Workers: []WorkerRow{wOld}}
	s, _ := listServer(t, d, d)
	body := get(t, s, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `data-update-unpublished`, `v0.9.0 is not published yet`, `data-control="update" disabled`)
	mustNotHave(t, body, `action="/workers/w1/update"`, `data-update-all`)
	// An unknown state keeps the button.
	SetPublishedSource(func(string) (bool, bool) { return false, false })
	body = get(t, s, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `action="/workers/w1/update"`)
	mustNotHave(t, body, `data-update-unpublished`)
}

func TestNotPublishedTextFollowsTheSource(t *testing.T) {
	t.Cleanup(func() { SetPublishedSource(nil) })
	if notPublishedText("v1.0.0") != "" {
		t.Error("no source must say nothing")
	}
	SetPublishedSource(func(tag string) (bool, bool) { return tag == "v1.0.0", true })
	if got := notPublishedText("v1.0.1"); got != "v1.0.1 is not published yet" {
		t.Errorf("unpublished = %q", got)
	}
	if got := notPublishedText("v1.0.0"); got != "" {
		t.Errorf("published = %q", got)
	}
}

// settle asks for the cached status until the background question has been
// answered (the call count reaches n) and returns the text then.
func settle(t *testing.T, r *http.Request, f *fakeOps, id, target string, n int) string {
	t.Helper()
	updateFailureText(r, f, id, target)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		updateFailMu.Lock()
		e := updateFailCache[id]
		updateFailMu.Unlock()
		if !e.inflight && len(f.called(ops.OpWorkerUpdateStatus)) >= n {
			return updateFailureText(r, f, id, target)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the update status was never answered")
	return ""
}

// The Hub reads the Worker's update status in the background: a failed
// attempt to the Hub's release shows with its real cause and time; an old
// Worker's "no matching release" gets the same wording as a new one; a
// rollback shows as one; other targets and states show nothing.
func TestUpdateFailureTextFromTheWorkerStatus(t *testing.T) {
	at := ops.Timestamp(time.Date(2026, 11, 23, 10, 5, 0, 0, time.UTC))
	status := ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.9.0", Error: `no matching release for "v0.9.0"`, At: &at}
	f := newFakeOps().on(ops.OpWorkerUpdateStatus, func(map[string]any) (any, error) { return status, nil })
	r := httptest.NewRequest("GET", "/workers", nil)
	forgetUpdateFailure("wf")
	if first := updateFailureText(r, f, "wf", "v0.9.0"); first != "" {
		t.Fatalf("the first read must not wait for the Worker: %q", first)
	}
	got := settle(t, r, f, "wf", "v0.9.0", 1)
	want := "Update to v0.9.0 failed: v0.9.0 is not published on GitHub yet (the release is still a draft or missing); try again after it is published (2026-11-23 10:05 UTC)"
	if got != want {
		t.Fatalf("text = %q\nwant   %q", got, want)
	}
	// Reused within the TTL: no second call.
	updateFailureText(r, f, "wf", "v0.9.0")
	if n := len(f.called(ops.OpWorkerUpdateStatus)); n != 1 {
		t.Errorf("status calls = %d, want 1 (cached)", n)
	}
	// A rollback names the failed target (its From) and says so.
	status = ops.WorkerUpdateStatus{State: ops.UpdateStateRolledBack, From: "v0.9.0", Running: "v0.8.9", Error: "the new binary exited at start", At: &at}
	forgetUpdateFailure("wf")
	got = settle(t, r, f, "wf", "v0.9.0", 2)
	if !strings.Contains(got, "Update to v0.9.0 was rolled back to the previous version: the new binary exited at start") || !strings.Contains(got, "2026-11-23 10:05 UTC") {
		t.Errorf("rolled back = %q", got)
	}
	// A failure to another version, or a state that is not failed: nothing.
	status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.8.9"}
	forgetUpdateFailure("wf")
	if got := settle(t, r, f, "wf", "v0.9.0", 3); got != "" {
		t.Errorf("other target = %q", got)
	}
	status = ops.WorkerUpdateStatus{State: ops.UpdateStateIdle}
	forgetUpdateFailure("wf")
	if got := settle(t, r, f, "wf", "v0.9.0", 4); got != "" {
		t.Errorf("idle = %q", got)
	}
}

// A Worker that never answers delays no page: the read returns at once and
// asks only once while the question is open.
func TestUpdateStatusOfASilentWorkerNeverBlocksAPage(t *testing.T) {
	release := make(chan struct{})
	f := newFakeOps().on(ops.OpWorkerUpdateStatus, func(map[string]any) (any, error) { <-release; return ops.WorkerUpdateStatus{}, nil })
	t.Cleanup(func() { close(release) })
	r := httptest.NewRequest("GET", "/workers", nil)
	forgetUpdateFailure("silent")
	start := time.Now()
	for range 5 {
		updateFailureText(r, f, "silent", "v0.9.0")
	}
	if time.Since(start) > time.Second {
		t.Fatal("reading the update status waited for the Worker")
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(f.called(ops.OpWorkerUpdateStatus)); n > 1 {
		t.Errorf("%d questions in flight for one Worker", n)
	}
}

// A release the Hub knows to be unpublished is never sent: not by the
// per-Worker form (also a stale one) and not by Update all outdated.
func TestUpdateNeverDispatchesAKnownUnpublishedRelease(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	SetPublishedSource(func(string) (bool, bool) { return false, true })
	t.Cleanup(func() { SetPublishedSource(nil) })
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{{ID: "w1", Name: "laptop", Online: true, Build: "v0.8.0", Features: []string{proto.FeatureSelfUpdate}}}})
	connect(t, f)
	s := adminServer(t)
	one := post(t, s, "/workers/w1/update", adminHeader, url.Values{})
	all := post(t, s, WorkersUpdateAllPath, adminHeader, url.Values{})
	if n := len(f.called(ops.OpWorkerUpdate)); n != 0 {
		t.Fatalf("%d updates were sent for an unpublished release", n)
	}
	mustHave(t, one.Body.String(), "v0.9.0 is not published yet")
	mustHave(t, all.Body.String(), "v0.9.0 is not published yet")
}

// A refusal that carries the old wording is reworded in the answer.
func TestWorkerUpdateRefusalWordsAnUnpublishedRelease(t *testing.T) {
	withHubVersion(t, "v0.9.0")
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Reason: `no matching release for "v0.9.0"`}).reply(ops.OpWorkersList, listing())
	connect(t, f)
	rec := post(t, adminServer(t), "/workers/w1/update", adminHeader, url.Values{})
	mustHave(t, rec.Body.String(), "v0.9.0 is not published on GitHub yet")
}

// A status is shown only to the person whose own call obtained it: after a
// demotion the same Worker's cached failure is not lent to the stream.
func TestUpdateFailureTextIsNotLentToAnotherUser(t *testing.T) {
	status := ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.9.0", Error: "boom"}
	allowed := true
	f := newFakeOps().on(ops.OpWorkerUpdateStatus, func(map[string]any) (any, error) {
		if !allowed {
			return nil, errors.New("forbidden")
		}
		return status, nil
	})
	forgetUpdateFailure("lent")
	admin := httptest.NewRequest("GET", "/workers", nil)
	admin = admin.WithContext(session.WithSession(admin.Context(), &session.Session{UserID: "u1", Role: authz.RoleAdmin}))
	if got := settle(t, admin, f, "lent", "v0.9.0", 1); !strings.Contains(got, "boom") {
		t.Fatalf("admin text = %q", got)
	}
	allowed = false
	demoted := httptest.NewRequest("GET", "/workers", nil)
	demoted = demoted.WithContext(session.WithSession(demoted.Context(), &session.Session{UserID: "u2", Role: authz.RoleUser}))
	if got := updateFailureText(demoted, f, "lent", "v0.9.0"); got != "" {
		t.Fatalf("another user saw %q", got)
	}
}

// Invalidating a status keeps an open question's reservation (no duplicate
// call) and discards its answer, which may predate the update.
func TestForgetUpdateFailureKeepsTheInflightReservation(t *testing.T) {
	release := make(chan struct{})
	f := newFakeOps().on(ops.OpWorkerUpdateStatus, func(map[string]any) (any, error) {
		<-release
		return ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.9.0", Error: "old"}, nil
	})
	r := httptest.NewRequest("GET", "/workers", nil)
	forgetUpdateFailure("inv")
	updateFailureText(r, f, "inv", "v0.9.0")
	time.Sleep(30 * time.Millisecond)
	forgetUpdateFailure("inv")
	updateFailureText(r, f, "inv", "v0.9.0")
	time.Sleep(30 * time.Millisecond)
	if n := len(f.called(ops.OpWorkerUpdateStatus)); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	close(release)
	time.Sleep(100 * time.Millisecond)
	if got := updateFailureText(r, f, "inv", "v0.9.0"); got != "" {
		t.Errorf("a pre-update answer survived: %q", got)
	}
}

// withComponentReleases sets the Worker and Android build tags that a Hub
// image of a component release carries.
func withComponentReleases(t *testing.T, worker, android string) {
	t.Helper()
	SetWorkerUpdateTarget(func(goos string) (string, bool) {
		switch goos {
		case "android":
			return android, true
		case "darwin":
			return "v0.35.2", true
		default:
			return worker, true
		}
	})
	t.Cleanup(func() { SetWorkerUpdateTarget(nil) })
}

func TestAddWorkerInstallsTheAndroidComponentBuild(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	withComponentReleases(t, "v0.35.0", "v0.35.1")
	connect(t, newFakeOps())
	body := onbGet(t, onbUser(t), pathAddWorker).Body.String()
	mustHave(t, body, "/releases/download/v0.35.1/android.sh", "--version v0.35.1")
	mustNotHave(t, body, "/releases/download/v0.35.0/android.sh")
}

// In a component release (Hub v0.35.2 carrying the v0.35.0 Worker build), a
// Worker on v0.35.0 is current and an older one is updated to v0.35.0, not
// to the Hub's version; an Android Worker follows the Android build.
func TestWorkerUpdateFollowsTheComponentBuild(t *testing.T) {
	withHubVersion(t, "v0.35.2")
	withComponentReleases(t, "v0.35.0", "v0.35.1")
	current := wOld
	current.ID, current.Name, current.Build = "w3", "fresh", "v0.35.0"
	old := wOld
	old.Build = "v0.34.1"
	phone := wOld
	phone.ID, phone.Name, phone.Build, phone.Android = "w4", "phone", "v0.35.0", true
	mac := wOld
	mac.ID, mac.Name, mac.Build, mac.OS = "w5", "studio mac", "v0.35.0", "darwin"
	admin := Dashboard{Admin: true, Workers: []WorkerRow{old, current, phone, mac}}
	s, _ := listServer(t, admin, admin)
	body := get(t, s, "/workers?scope=all", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `→ v0.35.0`, `action="/workers/w1/update"`, `→ v0.35.1`, `action="/workers/w4/update"`,
		`→ v0.35.2`, `action="/workers/w5/update"`)
	mustNotHave(t, body, `action="/workers/w3/update"`)

	feats := []string{proto.FeatureSelfUpdate}
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true, From: "v0.34.1", To: "v0.35.0"}).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w1", Online: true, Build: "v0.34.1", Features: feats},
			ops.WorkerInfo{ID: "w4", Online: true, Build: "v0.35.0", OS: "android", Features: feats},
			ops.WorkerInfo{ID: mac.ID, Online: true, Build: "v0.35.0", OS: mac.OS, Features: feats}))
	connect(t, f)
	srv := adminServer(t)
	if rec := post(t, srv, "/workers/w1/update", adminHeader, url.Values{}); rec.Code != 200 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(t, srv, "/workers/w4/update", adminHeader, url.Values{"android": {"1"}}); rec.Code != 200 {
		t.Fatalf("POST android = %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(t, srv, "/workers/w5/update", adminHeader, url.Values{}); rec.Code != 200 {
		t.Fatalf("POST macOS = %d %s", rec.Code, rec.Body.String())
	}
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 3 || calls[0].Args["version"] != "v0.35.0" || calls[1].Args["version"] != "v0.35.1" || calls[2].Args["version"] != "v0.35.2" {
		t.Fatalf("calls = %+v", calls)
	}
}

// Update all outdated sends each Worker its own component build and skips a
// Worker that already runs it.
func TestUpdateAllFollowsTheComponentBuild(t *testing.T) {
	withHubVersion(t, "v0.35.2")
	resetUpdateQueue(t)
	withComponentReleases(t, "v0.35.0", "v0.35.1")
	feats := []string{proto.FeatureSelfUpdate}
	f := newFakeOps().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{
		{ID: "w1", Name: "laptop", Online: true, Build: "v0.34.1", Features: feats},
		{ID: "w2", Name: "nas", Online: true, Build: "v0.35.0", Features: feats},
		{ID: "w3", Name: "phone", Online: true, Build: "v0.35.0", OS: "android", Features: feats},
		{ID: "w4", Name: "studio mac", Online: true, Build: "v0.35.1", OS: "darwin", Features: feats},
	}}).reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true})
	connect(t, f)
	_ = post(t, adminServer(t), "/workers/update-all", adminHeader, url.Values{"scope": {"all"}})
	calls := f.called(ops.OpWorkerUpdate)
	got := map[any]any{}
	for _, c := range calls {
		got[c.Args["worker_id"]] = c.Args["version"]
	}
	if len(calls) != 3 || got["w1"] != "v0.35.0" || got["w3"] != "v0.35.1" || got["w4"] != "v0.35.2" {
		t.Fatalf("calls = %+v", calls)
	}
}

// resetUpdateQueue empties the Hub's Update all queue before and after a test.
func resetUpdateQueue(t *testing.T) {
	t.Helper()
	clear := func() {
		updateQueue.mu.Lock()
		// A loop of an earlier test may still sleep; a new one starts.
		updateQueue.waiting, updateQueue.running, updateQueue.draining = nil, map[string]bulkJob{}, false
		updateQueue.mu.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

// withAndroidCatalog installs a fake shared Android catalog.
func withAndroidCatalog(t *testing.T, target func(string) updates.AndroidTarget, status updates.AndroidStatus) {
	t.Helper()
	withAndroidCatalogFor(t, func(installed string, _ bool) updates.AndroidTarget { return target(installed) }, status)
}

// withAndroidCatalogFor installs a fake catalog that sees the Worker's
// self.update.component.v1 capability.
func withAndroidCatalogFor(t *testing.T, target func(string, bool) updates.AndroidTarget, status updates.AndroidStatus) {
	t.Helper()
	SetAndroidCatalog(target, func() updates.AndroidStatus { return status })
	t.Cleanup(func() { SetAndroidCatalog(nil, nil) })
}

// catalogTarget answers like the catalog with one verified APK-only build.
func catalogTarget(installed string) updates.AndroidTarget {
	if installed == "v0.35.3" {
		return updates.AndroidTarget{Reason: "up to date"}
	}
	return updates.AndroidTarget{Tag: "android-v0.35.3", Build: "v0.35.3", Verified: true}
}

// The server decides the target from the Worker it looks up, never from
// the browser's android field: a Linux Worker posted with android=1 gets
// the Worker build, an Android Worker posted without it gets the catalog's
// build, the same one its row shows; Update all sends the same targets.
func TestWorkerUpdateResolvesTheOSOnTheServer(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	withAndroidCatalog(t, catalogTarget, updates.AndroidStatus{Channel: "minor"})
	feats := []string{proto.FeatureSelfUpdate}
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w1", Name: "laptop", Online: true, Build: "v0.34.0", Features: feats},
			ops.WorkerInfo{ID: "w4", Name: "tablet", Online: true, Build: "v0.35.0", OS: "android", Features: feats},
			ops.WorkerInfo{ID: "w5", Name: "phone", Online: true, Build: "v0.35.3", OS: "android", Features: feats}))
	connect(t, f)
	srv := adminServer(t)
	_ = post(t, srv, "/workers/w1/update", adminHeader, url.Values{"android": {"1"}})
	_ = post(t, srv, "/workers/w4/update", adminHeader, url.Values{})
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 2 || calls[0].Args["version"] != "v0.35.0" || calls[1].Args["version"] != "android-v0.35.3" {
		t.Fatalf("calls = %+v", calls)
	}
	if rec := post(t, srv, "/workers/w5/update", adminHeader, url.Values{}); !strings.Contains(rec.Body.String(), "up to date") {
		t.Fatalf("current Android Worker: %s", rec.Body.String())
	}

	phone := wOld
	phone.ID, phone.Name, phone.Build, phone.Android = "w4", "tablet", "v0.35.0", true
	admin := Dashboard{Admin: true, Workers: []WorkerRow{phone}}
	s, _ := listServer(t, admin, admin)
	mustHave(t, get(t, s, "/workers?scope=all", "X-Test-Session", adminHeader).Body.String(), `→ android-v0.35.3`, `action="/workers/w4/update"`)

	f2 := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w1", Name: "laptop", Online: true, Build: "v0.34.0", Features: feats},
			ops.WorkerInfo{ID: "w4", Name: "tablet", Online: true, Build: "v0.35.0", OS: "android", Features: feats}))
	connect(t, f2)
	_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	got := map[any]any{}
	for _, c := range f2.called(ops.OpWorkerUpdate) {
		got[c.Args["worker_id"]] = c.Args["version"]
	}
	if len(got) != 2 || got["w1"] != "v0.35.0" || got["w4"] != "android-v0.35.3" {
		t.Fatalf("update all = %+v", got)
	}
}

// An explicit Update of an Android Worker is a new attempt: the Hub's
// stored automatic attempt is reset.
func TestExplicitAndroidUpdateResetsTheAttempt(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	withAndroidCatalog(t, catalogTarget, updates.AndroidStatus{})
	var reset []string
	SetAndroidAttempts(func(context.Context, string) (AndroidAttemptInfo, bool) { return AndroidAttemptInfo{}, false },
		func(_ context.Context, id string) error { reset = append(reset, id); return nil })
	t.Cleanup(func() { SetAndroidAttempts(nil, nil) })
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w4", Online: true, Build: "v0.35.0", OS: "android"}))
	connect(t, f)
	_ = post(t, adminServer(t), "/workers/w4/update", adminHeader, url.Values{})
	if len(reset) != 1 || reset[0] != "w4" {
		t.Fatalf("reset = %v", reset)
	}
}

// Update all outdated with nine Workers of mixed OS starts eight at once and
// queues the ninth, which the Hub starts by itself when a running update
// finishes.
func TestUpdateAllQueuesBeyondEight(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	withAndroidCatalog(t, catalogTarget, updates.AndroidStatus{})
	oldPoll := bulkPollEvery.Load()
	bulkPollEvery.Store(int64(20 * time.Millisecond))
	t.Cleanup(func() { bulkPollEvery.Store(oldPoll) })
	resetUpdateQueue(t)
	feats := []string{proto.FeatureSelfUpdate}
	var ws []ops.WorkerInfo
	for i := range 9 {
		w := ops.WorkerInfo{ID: fmt.Sprintf("w%d", i), Name: fmt.Sprintf("dev%d", i), Online: true, Build: "v0.34.0", Features: feats}
		if i%2 == 1 {
			w.OS = "android"
		}
		ws = append(ws, w)
	}
	var mu sync.Mutex
	finished := map[string]bool{}
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, listing(ws...)).
		on(ops.OpWorkerUpdateStatus, func(args map[string]any) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			id, _ := args["worker_id"].(string)
			if finished[id] {
				return ops.WorkerUpdateStatus{State: ops.UpdateStateIdle, Running: "v0.35.3"}, nil
			}
			return ops.WorkerUpdateStatus{State: ops.UpdateStateDownloading, Running: "v0.34.0"}, nil
		})
	connect(t, f)
	rec := post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	if n := len(f.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("started %d, want 8: %s", n, rec.Body.String())
	}
	updateQueue.mu.Lock()
	queued := len(updateQueue.waiting)
	updateQueue.mu.Unlock()
	if queued != 1 || rec.Code != 200 {
		t.Fatalf("queued = %d, answer %d", queued, rec.Code)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(f.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("the ninth started before a slot was free (%d)", n)
	}
	mu.Lock()
	finished["w0"] = true
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for len(f.called(ops.OpWorkerUpdate)) < 9 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 9 || calls[8].Args["worker_id"] != "w8" || calls[8].Args["version"] != "v0.35.0" {
		t.Fatalf("calls = %+v", calls)
	}
	// Everything finishes: the queue empties and stops.
	mu.Lock()
	for _, w := range ws {
		finished[w.ID] = true
	}
	mu.Unlock()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		updateQueue.mu.Lock()
		idle := !updateQueue.draining
		updateQueue.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the queue did not empty")
}

// The reservation of Update all is atomic: many concurrent reservations
// never hold more than eight slots, and a Worker is reserved once.
func TestBulkReservationIsAtomic(t *testing.T) {
	resetUpdateQueue(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[reservation]int{}
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, _ := updateQueue.reserve(bulkJob{id: fmt.Sprintf("w%d", i%20)})
			mu.Lock()
			got[r]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if got[reservedSlot] != 8 || got[reservedQueue] != 12 || got[reservedAlready] != 20 {
		t.Fatalf("reservations = %v", got)
	}
}

// Two concurrent clicks of Update all with nine Workers send at most eight.
func TestConcurrentUpdateAllSendsAtMostEight(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	feats := []string{proto.FeatureSelfUpdate}
	var ws []ops.WorkerInfo
	for i := range 9 {
		ws = append(ws, ops.WorkerInfo{ID: fmt.Sprintf("w%d", i), Name: fmt.Sprintf("dev%d", i), Online: true, Build: "v0.34.0", Features: feats})
	}
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).reply(ops.OpWorkersList, listing(ws...)).
		reply(ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatus{State: ops.UpdateStateDownloading, Running: "v0.34.0"})
	connect(t, f)
	srv := adminServer(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = post(t, srv, WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
		}()
	}
	wg.Wait()
	if n := len(f.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("sent %d, want 8", n)
	}
}

// A queued Worker is read again when its turn comes: one whose updates were
// turned off meanwhile is not sent and says why; one that refuses keeps the
// refusal visible on its row; a carried Android target counts as finished
// when the Worker runs the component build.
func TestUpdateAllDequeueRechecksAndKeepsOutcomes(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	oldPoll := bulkPollEvery.Load()
	bulkPollEvery.Store(int64(20 * time.Millisecond))
	t.Cleanup(func() { bulkPollEvery.Store(oldPoll) })
	withAndroidCatalogFor(t, func(installed string, component bool) updates.AndroidTarget {
		if installed == "v0.35.1" {
			return updates.AndroidTarget{Reason: "up to date"}
		}
		if component {
			return updates.AndroidTarget{Tag: "v0.35.2", Build: "v0.35.1", Verified: true, Carried: true}
		}
		return updates.AndroidTarget{Reason: "v0.35.1 cannot be installed: carried"}
	}, updates.AndroidStatus{})
	feats := []string{proto.FeatureSelfUpdate}
	var mu sync.Mutex
	var ws []ops.WorkerInfo
	for i := range 8 {
		ws = append(ws, ops.WorkerInfo{ID: fmt.Sprintf("w%d", i), Name: fmt.Sprintf("dev%d", i), Online: true, Build: "v0.34.0", Features: feats})
	}
	// w0 is a capable Android Worker sent the carried APK with its build.
	ws[0].OS, ws[0].Build, ws[0].Features = "android", "v0.35.0", []string{proto.FeatureSelfUpdate, proto.FeatureSelfUpdateComponent}
	ws = append(ws,
		ops.WorkerInfo{ID: "off", Name: "off", Online: true, Build: "v0.34.0", Features: feats},
		ops.WorkerInfo{ID: "refuser", Name: "refuser", Online: true, Build: "v0.34.0", Features: feats})
	running := map[string]string{}
	f := newFakeOps().
		on(ops.OpWorkersList, func(map[string]any) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			return listing(append([]ops.WorkerInfo(nil), ws...)...), nil
		}).
		on(ops.OpWorkerUpdate, func(args map[string]any) (any, error) {
			if args["worker_id"] == "refuser" {
				return ops.WorkerUpdateResult{Reason: "an update is already running"}, nil
			}
			return ops.WorkerUpdateResult{Accepted: true}, nil
		}).
		on(ops.OpWorkerUpdateStatus, func(args map[string]any) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			id, _ := args["worker_id"].(string)
			if r, ok := running[id]; ok {
				return ops.WorkerUpdateStatus{State: ops.UpdateStateIdle, Running: r}, nil
			}
			return ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingIdle, Running: "v0.34.0"}, nil
		})
	connect(t, f)
	_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 8 || calls[0].Args["worker_id"] != "w0" || calls[0].Args["version"] != "v0.35.2" || calls[0].Args["build"] != "v0.35.1" {
		t.Fatalf("first calls = %+v", calls)
	}
	// An Android update waiting for an idle device keeps its slot.
	time.Sleep(100 * time.Millisecond)
	if n := len(f.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("a slot was freed while the update still runs (%d)", n)
	}
	mu.Lock()
	ws[8].AppUpdate = ops.WorkerAppUpdateOff // turned off while queued
	running["w0"] = "v0.35.1"                // the carried build installed
	running["w1"] = "v0.35.0"
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if text, queued := updateQueue.view("refuser"); text != "" && !queued {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, c := range f.called(ops.OpWorkerUpdate) {
		if c.Args["worker_id"] == "off" {
			t.Fatal("a Worker whose updates were turned off was sent the queued update")
		}
	}
	if text, _ := updateQueue.view("off"); !strings.Contains(text, "now off") {
		t.Fatalf("off outcome = %q", text)
	}
	if text, _ := updateQueue.view("refuser"); !strings.Contains(text, "already running") {
		t.Fatalf("refusal outcome = %q", text)
	}
}

// D1: the Update button sends a capable Android Worker the carried APK
// with its component build; a legacy one is told why there is none.
func TestWorkerUpdateCarriedByCapability(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	withAndroidCatalogFor(t, func(installed string, component bool) updates.AndroidTarget {
		if component {
			return updates.AndroidTarget{Tag: "v0.35.2", Build: "v0.35.1", Verified: true, Carried: true}
		}
		return updates.AndroidTarget{Reason: "v0.35.1 cannot be installed: the APK of build v0.35.1 is published only inside v0.35.2"}
	}, updates.AndroidStatus{})
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkersList, listing(
			ops.WorkerInfo{ID: "new", Online: true, Build: "v0.35.0", OS: "android", Features: []string{proto.FeatureSelfUpdate, proto.FeatureSelfUpdateComponent}},
			ops.WorkerInfo{ID: "old", Online: true, Build: "v0.35.0", OS: "android", Features: []string{proto.FeatureSelfUpdate}}))
	connect(t, f)
	srv := adminServer(t)
	_ = post(t, srv, "/workers/new/update", adminHeader, url.Values{})
	rec := post(t, srv, "/workers/old/update", adminHeader, url.Values{})
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 1 || calls[0].Args["version"] != "v0.35.2" || calls[0].Args["build"] != "v0.35.1" {
		t.Fatalf("calls = %+v", calls)
	}
	mustHave(t, rec.Body.String(), "published only inside v0.35.2")
}

// shortQueueTimes shortens the queue's poll, wait and unreachable bounds.
func shortQueueTimes(t *testing.T, queued, unreachable time.Duration) {
	t.Helper()
	p, q, u := bulkPollEvery.Load(), bulkQueuedMax.Load(), bulkUnreachableMax.Load()
	bulkPollEvery.Store(int64(10 * time.Millisecond))
	bulkQueuedMax.Store(int64(queued))
	bulkUnreachableMax.Store(int64(unreachable))
	t.Cleanup(func() { bulkPollEvery.Store(p); bulkQueuedMax.Store(q); bulkUnreachableMax.Store(u) })
}

func nineWorkers() []ops.WorkerInfo {
	var ws []ops.WorkerInfo
	for i := range 9 {
		ws = append(ws, ops.WorkerInfo{ID: fmt.Sprintf("w%d", i), Name: fmt.Sprintf("dev%d", i), Online: true, Build: "v0.34.0",
			Features: []string{proto.FeatureSelfUpdate}})
	}
	return ws
}

// Gate B #13: a send whose answer was lost (connection_lost) may have
// reached the Worker: it keeps its slot, so nine such sends never run more
// than eight updates.
func TestUpdateAllKeepsLostAcknowledgements(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	shortQueueTimes(t, time.Hour, time.Hour)
	f := newFakeOps().reply(ops.OpWorkersList, listing(nineWorkers()...)).
		on(ops.OpWorkerUpdate, func(map[string]any) (any, error) {
			return nil, &OpError{Status: 502, Code: string(proto.CodeConnectionLost), Message: "the connection was lost"}
		}).
		reply(ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatus{State: ops.UpdateStateDownloading, Running: "v0.34.0"})
	connect(t, f)
	_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	time.Sleep(100 * time.Millisecond)
	if n := len(f.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("sends = %d, want 8 (lost answers must keep their slots)", n)
	}
	updateQueue.mu.Lock()
	running := len(updateQueue.running)
	updateQueue.mu.Unlock()
	if running != 8 {
		t.Fatalf("running = %d", running)
	}
}

// Gate B #14: Workers that stop answering lose their slots after the bound,
// and a queued Worker's wait expires even when no slot frees.
func TestUpdateAllBoundsUnreachableAndWaiting(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	shortQueueTimes(t, time.Hour, 80*time.Millisecond)
	f := newFakeOps().reply(ops.OpWorkersList, listing(nineWorkers()...)).
		reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		on(ops.OpWorkerUpdateStatus, func(map[string]any) (any, error) {
			return nil, &OpError{Status: 503, Code: string(proto.CodeWorkerOffline), Message: "offline"}
		})
	connect(t, f)
	_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if text, _ := updateQueue.view("w0"); strings.Contains(text, "did not answer") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if text, _ := updateQueue.view("w0"); !strings.Contains(text, "did not answer") {
		t.Fatalf("w0 outcome = %q", text)
	}

	// All slots stuck (status keeps saying downloading), the ninth waits:
	// its wait expires by itself.
	resetUpdateQueue(t)
	shortQueueTimes(t, 80*time.Millisecond, time.Hour)
	g := newFakeOps().reply(ops.OpWorkersList, listing(nineWorkers()...)).
		reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true}).
		reply(ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingIdle, Running: "v0.34.0"})
	connect(t, g)
	_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if text, queued := updateQueue.view("w8"); text != "" && !queued {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if text, queued := updateQueue.view("w8"); queued || !strings.Contains(text, "waited too long") {
		t.Fatalf("w8 = %q queued %v", text, queued)
	}
	if n := len(g.called(ops.OpWorkerUpdate)); n != 8 {
		t.Fatalf("sends = %d", n)
	}
}

// Re-check residual 13: while a new reservation's send is on its way, the
// drain neither judges it against the Worker's earlier failed status nor
// releases it; a lost answer then keeps the slot.
func TestUpdateAllDrainDoesNotReleaseASendInFlight(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	resetUpdateQueue(t)
	shortQueueTimes(t, time.Hour, time.Hour)
	release := make(chan struct{})
	f := newFakeOps().reply(ops.OpWorkersList, listing(nineWorkers()[:1]...)).
		on(ops.OpWorkerUpdate, func(map[string]any) (any, error) {
			<-release // the submission takes a while
			return nil, &OpError{Status: 502, Code: string(proto.CodeConnectionLost), Message: "the connection was lost"}
		}).
		// An earlier update of this Worker failed.
		reply(ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.34.5", Running: "v0.34.0"})
	connect(t, f)
	// A drain is already running (another Worker's update).
	updateQueue.reserve(bulkJob{id: "other", target: workerTarget{Tag: "v0.35.0", Build: "v0.35.0"}, r: httptest.NewRequest("GET", "/", nil), c: f})
	updateQueue.drain()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = post(t, adminServer(t), WorkersUpdateAllPath, adminHeader, url.Values{"scope": {"all"}})
	}()
	// Wait until the page reserved w0, then let several drain passes run
	// while the send is on its way.
	for deadline := time.Now().Add(10 * time.Second); ; {
		updateQueue.mu.Lock()
		_, reserved := updateQueue.running["w0"]
		updateQueue.mu.Unlock()
		if reserved {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the page never reserved w0")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	updateQueue.mu.Lock()
	_, held := updateQueue.running["w0"]
	updateQueue.mu.Unlock()
	if !held {
		t.Fatal("the drain released a reservation whose send was still on its way")
	}
	close(release)
	<-done
	updateQueue.mu.Lock()
	j, held := updateQueue.running["w0"]
	updateQueue.mu.Unlock()
	if !held || j.sending {
		t.Fatalf("after the lost answer: held %v, %+v", held, j)
	}
	// The earlier failure (another target) does not settle it at once.
	time.Sleep(5 * time.Millisecond)
	updateQueue.mu.Lock()
	_, held = updateQueue.running["w0"]
	updateQueue.mu.Unlock()
	if !held {
		t.Fatal("an earlier failure released the slot of the lost answer")
	}
}

// Item 3: a Worker that already runs the build the release carries answers
// up to date. Update shows it as a success ("Already up to date"), resets
// the automatic attempt like an accepted update and never as a refusal;
// Update all outdated lists it as already up to date, not as not updated.
func TestWorkerUpdateAlreadyUpToDateIsASuccess(t *testing.T) {
	withHubVersion(t, "v0.35.0")
	withAndroidCatalog(t, catalogTarget, updates.AndroidStatus{})
	var reset []string
	SetAndroidAttempts(func(context.Context, string) (AndroidAttemptInfo, bool) { return AndroidAttemptInfo{}, false },
		func(_ context.Context, id string) error { reset = append(reset, id); return nil })
	t.Cleanup(func() { SetAndroidAttempts(nil, nil) })
	up := ops.WorkerUpdateResult{UpToDate: true, From: "v0.34.0", To: "v0.35.0",
		Reason: "up to date: v0.34.0 (release v0.35.0 carries this build)"}
	f := newFakeOps().reply(ops.OpWorkerUpdate, up).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w4", Name: "tablet", Online: true, Build: "v0.34.0", OS: "android",
			Features: []string{proto.FeatureSelfUpdate}}))
	connect(t, f)
	rec := post(t, adminServer(t), "/workers/w4/update", adminHeader, url.Values{})
	fl := flashesOf(rec)
	if rec.Header().Get("HX-Refresh") != "true" || len(fl) != 1 ||
		fl[0].Text != "Already up to date: v0.34.0 (release v0.35.0 carries this build)." {
		t.Fatalf("update = %d %s %+v", rec.Code, rec.Body.String(), fl)
	}
	if len(reset) != 1 || reset[0] != "w4" {
		t.Fatalf("reset = %v", reset)
	}

	resetUpdateQueue(t)
	rec = post(t, adminServer(t), "/workers/update-all", adminHeader, url.Values{"scope": {"all"}})
	fl = flashesOf(rec)
	if len(fl) != 1 || fl[0].Text != "Already up to date: tablet." {
		t.Fatalf("update all = %d %s %+v", rec.Code, rec.Body.String(), fl)
	}
}

// The Worker's up_to_date status is a success text, neither progress nor a
// failure; Update all settles a running reservation with it.
func TestUpdateStatusTextUpToDate(t *testing.T) {
	const to = "v0.35.5"
	st := ops.WorkerUpdateStatus{State: ops.UpdateStateUpToDate, To: to, AttemptID: "a-12345678",
		Detail: "up to date: v0.35.4 (release v0.35.5 carries this build)"}
	got := updateStatusText(st, to)
	if !isUpToDateText(got) || isUpdateProgress(got) ||
		!strings.HasPrefix(got, "Already up to date: v0.35.4 (release v0.35.5 carries this build)") {
		t.Fatalf("text = %q", got)
	}
	j := bulkJob{id: "w1", target: workerTarget{Tag: to, Build: "v0.35.5"}, started: time.Now().Add(-time.Minute)}
	at := ops.Timestamp(time.Now())
	st.At, st.Running = &at, "v0.35.4"
	done, text := updateQueue.settled(j, st)
	if !done || !isUpToDateText(text) {
		t.Fatalf("settled = %v %q", done, text)
	}
	// The automatic attempt the Hub ended as up to date.
	if got := attemptText(AndroidAttemptInfo{Tag: to, State: "succeeded", Reason: st.Detail}); got !=
		"v0.35.5: Already up to date: v0.35.4 (release v0.35.5 carries this build)" {
		t.Fatalf("attempt = %q", got)
	}
}
