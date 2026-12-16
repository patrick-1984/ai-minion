package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func appsDeps(b *fakeOpsBackend) opsDeps {
	return opsDeps{hub: func() (client.Backend, error) { return b, nil }}
}

func runApps(t *testing.T, deps opsDeps, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	addAppsCommands(root, deps)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func exitCodeOf(err error) int {
	var e *exitCodeError
	if errors.As(err, &e) {
		return e.code
	}
	if err != nil {
		return -1
	}
	return ExitOK
}

func TestAppsInstallSendsTheRequest(t *testing.T) {
	id := ops.NewUUIDv7()
	b := &fakeOpsBackend{call: func(op string, _ json.RawMessage) (json.RawMessage, error) {
		res, _ := json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallNeedsConfirmation, Path: "apps/x.apk",
			Package: "org.example.app", Label: "Example", VersionCode: 7, NewInstall: true, SignerSHA256: strings.Repeat("ab", 32)})
		return res, nil
	}}
	out, err := runApps(t, appsDeps(b), "apps", "install", "--target", id, "apps/x.apk", "--allow-new")
	if err != nil {
		t.Fatalf("err %v\n%s", err, out)
	}
	c := b.last(t)
	var a ops.AppInstallArgs
	if c.Op != ops.OpAppInstall || json.Unmarshal(c.Args, &a) != nil || a.WorkerID != id || a.Path != "apps/x.apk" || !a.AllowNew {
		t.Fatalf("call = %s %s", c.Op, c.Args)
	}
	for _, want := range []string{"outcome: needs_confirmation_on_device", "Example (org.example.app)", "new install",
		"signer sha256: " + strings.Repeat("ab", 32), "Android asks to confirm the install of Example on the device"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestAppsInstallResolvesAWorkerName(t *testing.T) {
	id := ops.NewUUIDv7()
	b := &fakeOpsBackend{call: func(op string, _ json.RawMessage) (json.RawMessage, error) {
		if op == ops.OpWorkersList {
			return json.Marshal(ops.WorkersListResult{Workers: []ops.WorkerInfo{{ID: ops.NewUUIDv7(), Name: "other"}, {ID: id, Name: "tv"}}})
		}
		return json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallInstalled})
	}}
	if _, err := runApps(t, appsDeps(b), "apps", "install", "--target", "tv", "x.apk"); err != nil {
		t.Fatal(err)
	}
	var a ops.AppInstallArgs
	if c := b.last(t); json.Unmarshal(c.Args, &a) != nil || a.WorkerID != id || a.Intent != ops.AppInstallIntentInstall || !a.AllowNew {
		t.Fatalf("args = %s", c.Args)
	}
	if _, err := runApps(t, appsDeps(b), "apps", "install", "--target", "missing", "x.apk"); err == nil {
		t.Fatal("an unknown Worker name was accepted")
	}
}

// AND-15: no flag is the explicit install intent; --allow-new is its older
// name; --update-only and --reinstall send their own intent; the older Worker
// reads allow_new (false only for update_only).
func TestAppsInstallIntents(t *testing.T) {
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallInstalled})
	}}
	id := ops.NewUUIDv7()
	for _, tc := range []struct {
		flags    []string
		intent   string
		allowNew bool
	}{
		{nil, ops.AppInstallIntentInstall, true},
		{[]string{"--allow-new"}, ops.AppInstallIntentInstall, true},
		{[]string{"--update-only"}, ops.AppInstallIntentUpdateOnly, false},
		{[]string{"--reinstall"}, ops.AppInstallIntentReinstall, true},
	} {
		args := append([]string{"apps", "install", "--target", id, "x.apk"}, tc.flags...)
		if _, err := runApps(t, appsDeps(b), args...); err != nil {
			t.Fatalf("%v: %v", tc.flags, err)
		}
		var a ops.AppInstallArgs
		if c := b.last(t); json.Unmarshal(c.Args, &a) != nil || a.Intent != tc.intent || a.AllowNew != tc.allowNew {
			t.Errorf("%v: args = %s", tc.flags, c.Args)
		}
	}
	for _, bad := range [][]string{{"--update-only", "--reinstall"}, {"--update-only", "--allow-new"}} {
		_, err := runApps(t, appsDeps(b), append([]string{"apps", "install", "--target", id, "x.apk"}, bad...)...)
		var ue *usageError
		if !errors.As(err, &ue) {
			t.Errorf("%v: %v, want a usage error", bad, err)
		}
	}
}

func TestAppsInstallExitCodes(t *testing.T) {
	for outcome, want := range map[string]int{
		ops.AppInstallInstalled: ExitOK, ops.AppInstallNeedsConfirmation: ExitOK, ops.AppInstallInstalling: ExitOK,
		ops.AppInstallAlreadyInstalled: ExitOK,
		ops.AppInstallRefused:          ExitFailedNotSent, ops.AppInstallFailed: ExitError,
	} {
		b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
			return json.Marshal(ops.AppInstallResult{Outcome: outcome, Reason: "why"})
		}}
		_, err := runApps(t, appsDeps(b), "apps", "install", "--target", ops.NewUUIDv7(), "x.apk", "--json")
		if got := exitCodeOf(err); got != want {
			t.Errorf("%s: exit %d (%v), want %d", outcome, got, err, want)
		}
	}
}

func TestAppsInstallUsage(t *testing.T) {
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
		t.Fatal("the backend was called")
		return nil, nil
	}}
	for _, args := range [][]string{
		{"apps", "install", "x.apk"},
		{"apps", "install", "--target", ops.NewUUIDv7()},
		{"apps", "install", "--target", ops.NewUUIDv7(), "../x.apk"},
		{"apps", "install", "--target", ops.NewUUIDv7(), "notes.txt"},
		{"apps", "install", "--target", ops.NewUUIDv7() + ":s", "x.apk"},
		{"apps", "status"},
	} {
		_, err := runApps(t, appsDeps(b), args...)
		var ue *usageError
		if !errors.As(err, &ue) {
			t.Errorf("%v: err %v, want a usage error", args, err)
		}
	}
}

func TestAppsStatusPrints(t *testing.T) {
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(ops.AppInstallStatus{Ready: false, BlockReason: "Install unknown apps is not allowed for Minion",
			Last:  &ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Package: "org.example.app", VersionCode: 3},
			Files: []ops.AppInstallFile{{Path: "x.apk", Size: 42}}})
	}}
	out, err := runApps(t, appsDeps(b), "apps", "status", "--target", ops.NewUUIDv7())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ready: no (Install unknown apps", "last install:", "  outcome: installed", "org.example.app", "42  x.apk"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if c := b.last(t); c.Op != ops.OpAppInstallStatus {
		t.Fatalf("op = %s", c.Op)
	}
}

// Without a Hub API key (a session of a Worker) the commands go to the local
// Worker daemon, which sends them on to its Hub on the master lane.
func TestAppsInstallWithoutAHubUsesTheLocalWorker(t *testing.T) {
	id := ops.NewUUIDv7()
	b := &fakeOpsBackend{call: func(op string, _ json.RawMessage) (json.RawMessage, error) {
		if op == ops.OpAppInstallStatus {
			return json.RawMessage(`{"ready":true}`), nil
		}
		res, _ := json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Path: "x.apk", Package: "org.example.app"})
		return res, nil
	}}
	deps := opsDeps{local: func() client.Backend { return b }}
	if out, err := runApps(t, deps, "apps", "install", "--target", id, "x.apk"); err != nil || !strings.Contains(out, "outcome: installed") {
		t.Fatalf("install = %v\n%s", err, out)
	}
	var a ops.AppInstallArgs
	if c := b.last(t); c.Op != ops.OpAppInstall || json.Unmarshal(c.Args, &a) != nil || a.WorkerID != id {
		t.Fatalf("call = %s %s", c.Op, c.Args)
	}
	if out, err := runApps(t, deps, "apps", "status", "--target", id); err != nil || !strings.Contains(out, "ready: yes") {
		t.Fatalf("status = %v\n%s", err, out)
	}
	if c := b.last(t); c.Op != ops.OpAppInstallStatus || !strings.Contains(string(c.Args), id) {
		t.Fatalf("call = %s %s", c.Op, c.Args)
	}
}

// AND-19: install --wait polls the job by id and exits 0 only on a verified
// installed (or already installed) package; a refusal, a failure and a wait
// that ends first keep their own exit status, the last with the live id.
func TestAppsInstallWait(t *testing.T) {
	old := appsPollInterval
	appsPollInterval = time.Millisecond
	t.Cleanup(func() { appsPollInterval = old })
	worker := ops.NewUUIDv7()
	for _, tc := range []struct {
		final   ops.AppInstallResult
		timeout string
		want    int
	}{
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled}, "5s", ExitOK},
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobAlreadyInstalled, Outcome: ops.AppInstallAlreadyInstalled}, "5s", ExitOK},
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobBlocked, Outcome: ops.AppInstallRefused, Reason: "signer"}, "5s", ExitFailedNotSent},
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobCancelled, Outcome: ops.AppInstallFailed}, "5s", ExitError},
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobExpired, Outcome: ops.AppInstallFailed}, "5s", ExitError},
		{ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobWaitingForAndroid, Outcome: ops.AppInstallNeedsConfirmation}, "50ms", ExitPartial},
	} {
		polls := 0
		b := &fakeOpsBackend{call: func(op string, args json.RawMessage) (json.RawMessage, error) {
			if op == ops.OpAppInstall {
				return json.Marshal(ops.AppInstallResult{JobID: "j1", RequestID: "j1", Phase: ops.AppJobQueued, Outcome: ops.AppInstallInstalling})
			}
			var a ops.AppInstallStatusArgs
			if json.Unmarshal(args, &a) == nil && a.Hash != "" {
				// The digest asked before the install (recheck residual 03).
				return json.Marshal(ops.AppInstallStatus{Hashed: &ops.AppInstallFile{Path: a.Hash, Size: 1, SHA256: strings.Repeat("ab", 32)}})
			}
			if json.Unmarshal(args, &a) != nil || a.ID != "j1" || a.WorkerID != worker {
				t.Errorf("status args = %s", args)
			}
			polls++
			if polls == 1 {
				return nil, errors.New("lost reply")
			}
			if polls < 3 {
				return json.Marshal(ops.AppInstallStatus{Job: &ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobInstalling, Outcome: ops.AppInstallInstalling}})
			}
			return json.Marshal(ops.AppInstallStatus{Job: &tc.final})
		}}
		out, err := runApps(t, appsDeps(b), "apps", "install", "--target", worker, "x.apk", "--wait", "--timeout", tc.timeout)
		if got := exitCodeOf(err); got != tc.want {
			t.Errorf("%s: exit %d (%v), want %d\n%s", tc.final.Phase, got, err, tc.want, out)
		}
		if !strings.Contains(out, "job: j1") || !strings.Contains(out, "phase: ") {
			t.Errorf("%s: output lacks the id or phase:\n%s", tc.final.Phase, out)
		}
		if tc.want == ExitPartial && !strings.Contains(out, "--id j1") {
			t.Errorf("timeout output lacks the live id:\n%s", out)
		}
	}
	// Without --wait the legacy asynchronous exit stays: a queued job is 0.
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(ops.AppInstallResult{JobID: "j2", Phase: ops.AppJobQueued, Outcome: ops.AppInstallInstalling, Position: 2,
			Reason: "waits for 1 earlier install(s)", NextAction: "nothing: the Worker reports the outcome"})
	}}
	out, err := runApps(t, appsDeps(b), "apps", "install", "--target", worker, "x.apk")
	if exitCodeOf(err) != ExitOK {
		t.Fatalf("async exit = %v", err)
	}
	for _, want := range []string{"job: j2", "phase: queued (place 2 in the queue)", "reason: waits for 1 earlier", "next: nothing"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	var a ops.AppInstallArgs
	if json.Unmarshal(b.last(t).Args, &a) != nil || a.SubmissionID == "" || a.Validate() != nil {
		t.Errorf("install sent no valid submission id: %s", b.last(t).Args)
	}
}

// AND-19: status --id shows one job; cancel cancels one job by its id.
func TestAppsStatusByIDAndCancel(t *testing.T) {
	worker := ops.NewUUIDv7()
	b := &fakeOpsBackend{call: func(op string, args json.RawMessage) (json.RawMessage, error) {
		switch op {
		case ops.OpAppInstallStatus:
			return json.Marshal(ops.AppInstallStatus{Job: &ops.AppInstallResult{JobID: "j9", Phase: ops.AppJobWaitingForAndroid,
				Outcome: ops.AppInstallNeedsConfirmation, Reason: "Android asks", ReasonCode: "confirm_on_device",
				NextAction: "confirm the install on the device", Deadline: "2026-12-16T10:00:00.000Z"}})
		case ops.OpAppInstallCancel:
			var a ops.AppInstallCancelArgs
			_ = json.Unmarshal(args, &a)
			if a.ID == "done" {
				return json.Marshal(ops.AppInstallResult{JobID: "done", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled,
					ReasonCode: ops.AppReasonLateSuccess})
			}
			return json.Marshal(ops.AppInstallResult{JobID: a.ID, Phase: ops.AppJobCancelled, Outcome: ops.AppInstallFailed})
		}
		return nil, errors.New("unexpected " + op)
	}}
	out, err := runApps(t, appsDeps(b), "apps", "status", "--target", worker, "--id", "j9")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"job: j9", "phase: waiting_for_android", "reason: Android asks [confirm_on_device]", "next: confirm", "expires: 2026-12-16"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
	if c := b.last(t); !strings.Contains(string(c.Args), `"id":"j9"`) {
		t.Fatalf("status args = %s", c.Args)
	}
	out, err = runApps(t, appsDeps(b), "apps", "cancel", "--target", worker, "j9")
	if err != nil || !strings.Contains(out, "phase: cancelled") {
		t.Fatalf("cancel = %v\n%s", err, out)
	}
	if c := b.last(t); c.Op != ops.OpAppInstallCancel || !strings.Contains(string(c.Args), `"id":"j9"`) || !strings.Contains(string(c.Args), worker) {
		t.Fatalf("cancel call = %s %s", c.Op, c.Args)
	}
	// A job that Android installed first: the real outcome, not a success of the cancel.
	if _, err := runApps(t, appsDeps(b), "apps", "cancel", "--target", worker, "done"); exitCodeOf(err) != ExitError {
		t.Fatalf("cancel of an installed job = %v", err)
	}
	for _, args := range [][]string{{"apps", "cancel", "--target", worker}, {"apps", "cancel", "j9"}, {"apps", "cancel", "--target", worker, "bad id!"}} {
		var ue *usageError
		if _, err := runApps(t, appsDeps(b), args...); !errors.As(err, &ue) {
			t.Errorf("%v: %v, want a usage error", args, err)
		}
	}
}
