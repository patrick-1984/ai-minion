package workers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// verifiedFiles is a transfer service that gives a verified calling session
// its file authority (no acceptance rows), as internal/hub/files does.
type verifiedFiles struct{}

func (verifiedFiles) AdmitFile(context.Context, FileCall) (FileDispatch, error) {
	return FileDispatch{}, proto.NewError(proto.CodeUnsupportedOp, "no transfers in this test")
}

func TestVerifiedAppInstallOnEmptyAndroidWorker(t *testing.T) {
	r := newMasterRig(t)
	m := r.master
	m.router.SetFileAdmitter(verifiedFiles{})
	ctx := t.Context()
	r.backend.on.Facts = CleanFacts(transport.WorkerFacts{Build: "v0.35.12", OS: "android",
		SessionHost: "tmux", SessionsHidden: true, SessionHostReasonCode: transport.HostReasonAndroidManaged})
	r.backend.on.Ops = []string{ops.OpAppInstall, ops.OpAppInstallStatus}
	r.backend.on.Features = []string{proto.FeatureAppInstallV1}
	m.registry.Add(r.backend.on, newFakeSession())
	feed, err := m.events.Connect(r.target.ID, r.target.Name).NewFeed()
	if err != nil {
		t.Fatal(err)
	}
	if err := feed.SnapshotShare(0, nil, &ops.ShareDecl{Rule: ops.ShareRule{Mode: "all"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	g := r.base
	g.Level, g.AppsInstall = authz.LevelControl, true
	if _, err := m.db.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: "owner"}); err != nil {
		t.Fatal(err)
	}
	m.RefreshLeases(r.source.ID)
	close(r.backend.goOn)

	out, err := m.runMasterCall(ctx, r.call(ops.OpWorkersList))
	if err != nil || len(out.(ops.WorkersListResult).Workers) != 1 {
		t.Errorf("workers_list for the app grant = %+v, %v", out, err)
	}
	answer := ops.AppInstallResult{Outcome: ops.AppInstallInstalling}
	r.backend.stream = newFakeStream(resultFrame(t, answer))
	c := r.call(ops.OpAppInstall)
	c.Master.Arguments, _ = json.Marshal(ops.AppInstallArgs{WorkerID: r.target.ID, Path: "x.apk", AllowNew: true})
	if out, err := m.runMasterCall(ctx, c); err != nil {
		t.Fatalf("app_install with a wildcard apps_install grant on a Worker with zero sessions: %+v, %v", out, err)
	}
	<-r.backend.opened

	g, err = m.db.SessionGrant(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	g.FilesPull = true
	if _, err := m.db.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: "owner"}); err != nil {
		t.Fatal(err)
	}
	r.backend.on.Features = proto.NormaliseFeatures(append(r.backend.on.Features,
		proto.FeatureFilesV1, proto.FeatureFilesWorkerScopeV1, proto.FeatureFilesWorkerGrantV1))
	m.registry.Add(r.backend.on, newFakeSession())
	r.backend.stream = newFakeStream(resultFrame(t, ops.FileListResult{}))
	list := r.call(ops.OpFileList)
	list.Master.Arguments, _ = json.Marshal(ops.FileListArgs{Target: ops.Target{WorkerID: r.target.ID}, Area: ops.FileAreaMinionFiles})
	if _, err := m.runMasterCall(ctx, list); err != nil {
		t.Fatalf("verified list on a Worker with zero sessions: %v", err)
	}
	<-r.backend.opened

	for i, share := range []string{ops.ShareModeAll, ops.ShareModeNone} {
		if err := feed.SnapshotShare(0, []SessionState{{Name: "shell"}},
			&ops.ShareDecl{Rule: ops.ShareRule{Mode: share}, Revision: uint64(i + 2)}); err != nil {
			t.Fatal(err)
		}
		stream := newFakeStream(resultFrame(t, ops.SessionSnapshotResult{}))
		r.backend.stream = stream
		c = r.call(ops.OpSessionSnapshot)
		c.Master.Arguments, _ = json.Marshal(ops.SessionSnapshotArgs{Target: ops.Target{WorkerID: r.target.ID, SessionName: "shell"}})
		if _, err := m.runMasterCall(ctx, c); (err == nil) != (share == ops.ShareModeAll) {
			t.Errorf("snapshot with share=%s: %v", share, err)
		}
		<-r.backend.opened
		if share == ops.ShareModeNone && len(stream.written) != 0 {
			t.Error("the unshared terminal received a snapshot request")
		}
	}
}

func TestMinionFilesListChecksDelegationCapabilityOnTheCurrentWorker(t *testing.T) {
	r := newRig(t, nil)
	target := wAlicePi1.ID
	android := CleanFacts(transport.WorkerFacts{OS: "android", SessionHost: transport.SessionHostTmux, SessionsHidden: true,
		SessionHostReasonCode: transport.HostReasonAndroidManaged})
	on := r.be.online[target]
	on.Facts = android
	on.Features = proto.NormaliseFeatures([]string{proto.FeatureFilesV1, proto.FeatureFilesWorkerScopeV1})
	r.be.online[target] = on
	g := authz.DirectGrant{ID: "files", TargetWorkerID: target, Level: authz.LevelView, Authority: authz.AuthorityOwner,
		SourceOwnerID: idAlice, TargetOwnerID: idAlice, FilesPull: true}
	req := CallRequest{Principal: authz.NewWorkerSessionPrincipal(wAlicePi2.ID, "build", nil, []authz.DirectGrant{g}),
		WorkerID: target, Op: ops.OpFileList, source: claimedSource("build"),
		Args: ops.FileListArgs{Target: ops.Target{WorkerID: target}, Area: ops.FileAreaMinionFiles}}
	if _, err := r.rt.Call(t.Context(), req); code(err) != proto.CodeUnsupportedOp || r.be.openCount() != 0 {
		t.Fatalf("delegated list on a legacy Worker: %v, streams=%d", err, r.be.openCount())
	}
	for _, caller := range []authz.Principal{routeAlice(), req.Principal} {
		if caller.Kind == authz.KindWorker {
			on.Features = proto.NormaliseFeatures(append(on.Features, proto.FeatureFilesWorkerGrantV1))
			r.be.online[target] = on
		}
		r.script(newFakeStream(resultFrame(t, ops.FileListResult{})))
		req.Principal = caller
		if _, err := r.rt.Call(t.Context(), req); err != nil {
			t.Errorf("list on the capability of %s: %v", caller.Kind, err)
		}
	}

	// A Worker that announces both capabilities without being the Android
	// app: its owner keeps the Worker scope, a session grant is refused.
	plain := on
	plain.Facts = CleanFacts(transport.WorkerFacts{OS: "linux", SessionHost: transport.SessionHostTmux})
	r.be.online[target] = plain
	opens := r.be.openCount()
	req.Principal = authz.NewWorkerSessionPrincipal(wAlicePi2.ID, "build", nil, []authz.DirectGrant{g})
	if _, err := r.rt.Call(t.Context(), req); code(err) != proto.CodeForbidden ||
		!strings.Contains(err.Error(), "Minion Android app") || r.be.openCount() != opens {
		t.Fatalf("session grant list on a non-Android Worker: %v, streams=%d", err, r.be.openCount()-opens)
	}
	r.script(newFakeStream(resultFrame(t, ops.FileListResult{})))
	owner := req
	owner.Principal = routeAlice()
	if _, err := r.rt.Call(t.Context(), owner); err != nil {
		t.Errorf("owner list on a non-Android Worker: %v", err)
	}

	// A pending Android Worker is refused for the session grant.
	pending := on
	pending.Pending = true
	r.be.online[target] = pending
	opens = r.be.openCount()
	if _, err := r.rt.Call(t.Context(), req); code(err) != proto.CodeWorkerPending || r.be.openCount() != opens {
		t.Fatalf("session grant list on a pending Worker: %v, streams=%d", err, r.be.openCount()-opens)
	}
}

func (verifiedFiles) FileAuthority(_ context.Context, p authz.Principal, verified string, bound bool) (authz.Principal, error) {
	return p.WithFileAcceptances(verified, bound, nil), nil
}

// Finding (review of v0.25.0): an app_install that stood on a verified
// apps_install grant was withdrawn by the read re-check when the grant was
// revoked while the Android app installed; the call answered denied before
// its audit write, so an install the device still committed had no audit
// row. An app install is a write: its final admission decided it, it is not
// withdrawn later, and its row records what the target answered with the
// grant that decided it.
func TestVerifiedAppInstallOutlivesARevokeAndIsAudited(t *testing.T) {
	r := newMasterRig(t)
	m := r.master
	m.readRecheck = 20 * time.Millisecond
	m.auditor = audit.New(m.db)
	m.router.SetFileAdmitter(verifiedFiles{})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	r.endNomination(t)
	g := r.verifiedGrantLevel(t, "first", authz.LevelControl)
	g.AppsInstall = true
	g, err := m.db.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: "owner"})
	if err != nil || !g.AppsInstall {
		t.Fatalf("apps_install on the grant: %+v, %v", g, err)
	}
	m.RefreshLeases(r.source.ID)
	if r.lane.leases["first"].binding.LeaseID == "" {
		t.Fatal("the grant with apps_install gave no lease")
	}
	answer := ops.AppInstallResult{Outcome: ops.AppInstallInstalling, Path: "x.apk", Package: "org.example.app", VersionCode: 7}
	stream := &masterGateStream{fakeStream: newFakeStream(resultFrame(t, answer)), sent: make(chan struct{}), release: make(chan struct{})}
	r.backend.stream = stream
	close(r.backend.goOn)

	c := r.call(ops.OpAppInstall)
	c.Master.Arguments, _ = json.Marshal(ops.AppInstallArgs{WorkerID: r.target.ID, Path: "x.apk", AllowNew: true})
	type result struct {
		out any
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := m.runMasterCall(ctx, c)
		done <- result{out, err}
	}()
	select {
	case <-stream.sent:
	case res := <-done:
		t.Fatalf("the install ended before it was sent: %+v, %v", res.out, res.err)
	case <-ctx.Done():
		t.Fatal("the install was not sent")
	}
	// Sent to the Android Worker, which installs: the grant is revoked, and
	// several re-check intervals pass.
	if _, err := m.db.DeleteSessionGrant(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		t.Fatalf("an admitted install was withdrawn by a revoke: %+v, %v", res.out, res.err)
	case <-time.After(200 * time.Millisecond):
	}
	if stream.wasReset() {
		t.Fatal("the stream of an admitted install was reset")
	}
	close(stream.release)
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		t.Fatal("the install did not end")
	}
	if got, ok := appInstallResultOf(res.out); res.err != nil || !ok || got.Outcome != ops.AppInstallInstalling {
		t.Fatalf("install = %+v, %v", res.out, res.err)
	}
	rows, err := m.db.ListAudit(ctx, store.AuditQuery{Action: ops.OpAppInstall, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Outcome != ops.AppInstallInstalling || rows[0].GrantID != g.ID ||
		rows[0].Target != r.target.ID || rows[0].Source != r.source.ID+":prepared" {
		t.Fatalf("audit rows of the install = %+v", rows)
	}
}

// An app_install_status is a read: a successful reply is decided again on
// the current authority before it is answered, so a status whose Install
// apps flag was cleared while the Android Worker answered is refused.
func TestVerifiedAppStatusIsDecidedAgainAtReply(t *testing.T) {
	r := newMasterRig(t)
	m := r.master
	m.router.SetFileAdmitter(verifiedFiles{})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	r.backend.on.Facts = CleanFacts(transport.WorkerFacts{Build: "v0.35.40", OS: "android",
		SessionHost: "tmux", SessionsHidden: true, SessionHostReasonCode: transport.HostReasonAndroidManaged})
	r.backend.on.Ops = []string{ops.OpAppInstall, ops.OpAppInstallStatus}
	r.backend.on.Features = []string{proto.FeatureAppInstallV1}
	m.registry.Add(r.backend.on, newFakeSession())
	feed, err := m.events.Connect(r.target.ID, r.target.Name).NewFeed()
	if err != nil {
		t.Fatal(err)
	}
	if err := feed.SnapshotShare(0, nil, &ops.ShareDecl{Rule: ops.ShareRule{Mode: "all"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	g := r.base
	g.Level, g.AppsInstall = authz.LevelControl, true
	g, err = m.db.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	m.RefreshLeases(r.source.ID)
	close(r.backend.goOn)

	status := func() Call {
		c := r.call(ops.OpAppInstallStatus)
		c.Master.Arguments, _ = json.Marshal(ops.AppInstallStatusArgs{WorkerID: r.target.ID})
		return c
	}
	r.backend.stream = newFakeStream(resultFrame(t, ops.AppInstallStatus{}))
	if _, err := m.runMasterCall(ctx, status()); err != nil {
		t.Fatalf("app status with a wildcard apps_install grant: %v", err)
	}
	<-r.backend.opened

	stream := &masterGateStream{fakeStream: newFakeStream(resultFrame(t, ops.AppInstallStatus{})),
		sent: make(chan struct{}), release: make(chan struct{})}
	r.backend.stream = stream
	done := make(chan error, 1)
	go func() {
		_, err := m.runMasterCall(ctx, status())
		done <- err
	}()
	select {
	case <-stream.sent:
	case err := <-done:
		t.Fatalf("the status ended before it was sent: %v", err)
	case <-ctx.Done():
		t.Fatal("the status was not sent")
	}
	g.AppsInstall = false
	if _, err := m.db.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: "owner"}); err != nil {
		t.Fatal(err)
	}
	close(stream.release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a status answered after its Install apps flag was cleared")
		}
	case <-ctx.Done():
		t.Fatal("the status did not end")
	}
}
