//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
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
	key := setAppStdin(t)
	for _, wrong := range []string{"", strings.Repeat("0", 64), key[:63]} {
		args := localArgs(t, ops.AppInstallArgs{Path: "nested/dir/example.apk"}, wrong)
		if _, err := l.localAppInstall(context.Background(), args); err == nil {
			t.Fatalf("a caller without the app's launch key (%q) installed locally", wrong)
		} else if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeForbidden {
			t.Fatalf("err = %v", err)
		}
	}
	args := localArgs(t, ops.AppInstallArgs{Path: "nested/dir/example.apk"}, key)
	raw, err := l.localAppInstall(context.Background(), args)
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
	bad := localArgs(t, ops.AppInstallArgs{Path: "../outside.apk"}, key)
	if _, err := l.localAppInstall(context.Background(), bad); err == nil {
		t.Error("a path outside the Minion files folder was accepted")
	}
	// A local install names no Worker (it is never a forwarded Hub request).
	named := localArgs(t, ops.AppInstallArgs{Path: "nested/dir/example.apk", WorkerID: "0190f3f4-0000-7000-8000-000000000001"}, key)
	if _, err := l.localAppInstall(context.Background(), named); err == nil {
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
	key := setAppStdin(t)
	list := func(dir string) ops.AppInstallStatus {
		t.Helper()
		raw, err := l.localAppFiles(localArgs(t, ops.AppInstallStatusArgs{Dir: dir}, key))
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
	if _, err := l.localAppFiles(localArgs(t, ops.AppInstallStatusArgs{Dir: "../x"}, key)); err == nil {
		t.Error("a folder outside was listed")
	}
	if _, err := l.localAppFiles(localArgs(t, ops.AppInstallStatusArgs{}, "")); err == nil {
		t.Error("a caller without the app's launch key listed")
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

// setAppStdin plays the app's launch: the bridge token line and a fresh
// local key on the Worker's stdin, read once; it returns the key.
func setAppStdin(t *testing.T) string {
	t.Helper()
	key := strings.Repeat("ab", 32)
	prevSrc := appStdinSource
	appStdinSource = func() io.Reader {
		return strings.NewReader("MINION_ADB_BRIDGE_TOKEN=\n" + AppLocalKeyPrefix + key + "\n")
	}
	appStdin.once, appStdin.lines = sync.Once{}, nil
	t.Cleanup(func() {
		appStdinSource = prevSrc
		appStdin.once, appStdin.lines = sync.Once{}, nil
	})
	return key
}

// localArgs adds the app key to args.
func localArgs(t *testing.T, args any, key string) json.RawMessage {
	t.Helper()
	b, _ := json.Marshal(args)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["app_key"] = key
	out, _ := json.Marshal(m)
	return out
}

// AND-02 (D13): the launch-scoped lines of the app's stdin: one reader takes
// the bridge token and the local key; no key, no local app op.
func TestAppStdinLines(t *testing.T) {
	key := setAppStdin(t)
	if appStdinLine(AppLocalKeyPrefix) != key || appStdinLine("MINION_ADB_BRIDGE_TOKEN=") != "" {
		t.Fatalf("lines = %v", appStdin.lines)
	}
	if !appLocalKeyOK(key) || appLocalKeyOK(strings.ToUpper(key)) || appLocalKeyOK("") {
		t.Error("key check")
	}
	appStdinSource = func() io.Reader { return nil }
	appStdin.once, appStdin.lines = sync.Once{}, nil
	if appLocalKeyOK("") || appLocalKeyOK(key) {
		t.Error("a Worker without a launch key admitted a local app op")
	}
}
