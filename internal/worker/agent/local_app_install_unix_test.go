//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// AND-02: a local Install gesture in the Minion app's files browser uses the
// ordinary intake with the local source, never a forged Hub request; any
// other local caller (a terminal session's process) is refused.
func TestLocalAppInstallFromTheAppsFilesBrowser(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	f.apk(t, "nested/dir/example.apk", []byte("PK\x03\x04 local apk"))
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	ex := &Executor{}
	ex.appInstall.Store(f.a)
	l := localExecutor{ex: ex}
	prev := localAppCaller
	t.Cleanup(func() { localAppCaller = prev })

	localAppCaller = func(int) bool { return false }
	args, _ := json.Marshal(ops.AppInstallArgs{Path: "nested/dir/example.apk"})
	if _, err := l.localAppInstall(context.Background(), args, 4242); err == nil {
		t.Fatal("a caller that is not the app installed locally")
	} else if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeForbidden {
		t.Fatalf("err = %v", err)
	}

	localAppCaller = func(pid int) bool { return pid == 4242 }
	raw, err := l.localAppInstall(context.Background(), args, 4242)
	if err != nil {
		t.Fatal(err)
	}
	var res ops.AppInstallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Source != ops.AppJobSourceLocal || res.Intent != ops.AppInstallIntentInstall || res.Path != "nested/dir/example.apk" ||
		res.Phase != ops.AppJobInstalled || res.JobID == "" {
		t.Fatalf("result = %+v", res)
	}
	// The job is in the one queue, reportable by id like any other.
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: res.JobID})
	if st.Job == nil || st.Job.Source != ops.AppJobSourceLocal {
		t.Fatalf("status = %+v", st)
	}
	// A local job is never sent to the Hub for an authority re-decision or an
	// outcome audit (the Hub has no record of it), and it holds no one up.
	waitJob(t, f, res.JobID, func(j store.AppJob) bool { return j.ReportedRev >= j.ResultRev && j.ResultRev > 0 })
	f.hub.mu.Lock()
	for _, a := range append(append([]proto.AppJobArgs{}, f.hub.authorize...), f.hub.results...) {
		if a.JobID == res.JobID {
			t.Errorf("local job sent to the Hub: %+v", a)
		}
	}
	f.hub.mu.Unlock()
	// The same confinement: a path out of the folder is refused.
	bad, _ := json.Marshal(ops.AppInstallArgs{Path: "../outside.apk"})
	if _, err := l.localAppInstall(context.Background(), bad, 4242); err == nil {
		t.Error("a path outside the Minion files folder was accepted")
	}
	// A local install names no Worker (it is never a forwarded Hub request).
	named, _ := json.Marshal(ops.AppInstallArgs{Path: "nested/dir/example.apk", WorkerID: "0190f3f4-0000-7000-8000-000000000001"})
	if _, err := l.localAppInstall(context.Background(), named, 4242); err == nil {
		t.Error("a local install with a Worker id was accepted")
	}
	// The Hub path still refuses a local caller (no origin).
	if _, err := f.a.handleInstall(context.Background(), Request{Op: ops.OpAppInstall, Args: args,
		Actions: []ops.Action{ops.ActionAppInstall}}); err == nil {
		t.Error("app_install without a Hub origin was accepted")
	}
}

// AND-02: the files browser lists with the same confined listing and
// relative paths as app_install_status: nested folders, empty and errors.
func TestLocalAppFilesListsTheConfinedFolder(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "top.apk", []byte("a"))
	f.apk(t, "nested/dir/inner.apk", []byte("bb"))
	f.apk(t, "nested/readme.txt", []byte("not an apk"))
	ex := &Executor{}
	ex.appInstall.Store(f.a)
	l := localExecutor{ex: ex}
	prev := localAppCaller
	t.Cleanup(func() { localAppCaller = prev })
	localAppCaller = func(int) bool { return true }
	list := func(dir string) ops.AppInstallStatus {
		t.Helper()
		args, _ := json.Marshal(ops.AppInstallStatusArgs{Dir: dir})
		raw, err := l.localAppFiles(args, 1)
		if err != nil {
			t.Fatal(err)
		}
		var st ops.AppInstallStatus
		_ = json.Unmarshal(raw, &st)
		return st
	}
	top := list("")
	if top.FilesState != ops.AppFilesOK || len(top.Files) != 1 || top.Files[0].Path != "top.apk" || len(top.Dirs) != 1 || top.Dirs[0] != "nested" {
		t.Fatalf("top = %+v", top)
	}
	inner := list("nested/dir")
	if len(inner.Files) != 1 || inner.Files[0].Path != "nested/dir/inner.apk" || inner.Files[0].Size != 2 {
		t.Fatalf("nested = %+v", inner)
	}
	if st := list("missing"); st.FilesState != ops.AppFilesUnavailable || st.FilesReason == "" {
		t.Fatalf("missing = %+v", st)
	}
	_ = os.MkdirAll(f.files+"/empty", 0o700)
	if st := list("empty"); st.FilesState != ops.AppFilesEmpty {
		t.Fatalf("empty = %+v", st)
	}
	args, _ := json.Marshal(ops.AppInstallStatusArgs{Dir: "../x"})
	if _, err := l.localAppFiles(args, 1); err == nil {
		t.Error("a folder outside was listed")
	}
	localAppCaller = func(int) bool { return false }
	if _, err := l.localAppFiles(nil, 1); err == nil {
		t.Error("a caller that is not the app listed")
	}
}

// AND-03: app_install_status reports the Minion app's installer of record
// and update owner, absent when the app does not know them.
func TestAppInstallStatusReportsInstallerAndOwner(t *testing.T) {
	f := newAppFixture(t)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{}); st.Installer != nil || st.UpdateOwner != nil {
		t.Fatalf("unknown facts reported: %+v", st)
	}
	installer, owner := "com.android.packageinstaller", "cc.nasz.minion"
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Package: &apkPackageFacts{Installer: &installer, UpdateOwner: &owner}})
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{})
	if st.Installer == nil || *st.Installer != installer || st.UpdateOwner == nil || *st.UpdateOwner != owner {
		t.Fatalf("status = %+v", st)
	}
}

func TestLocalAppCallerReadsTheCommandLine(t *testing.T) {
	if localAppCaller(0) || localAppCaller(-1) {
		t.Error("no peer accepted")
	}
	// This test process is not the Minion app.
	if localAppCaller(os.Getpid()) {
		t.Error("a process that is not the app accepted")
	}
}
