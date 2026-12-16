package workers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// legacyResult reads a routed app_install result, typed or raw.
func legacyResult(t *testing.T, res any) ops.AppInstallResult {
	t.Helper()
	got, ok := appInstallResultOf(res)
	if raw, isRaw := res.(json.RawMessage); isRaw {
		ok = json.Unmarshal(raw, &got) == nil
	}
	if !ok {
		t.Fatalf("result %T cannot be read", res)
	}
	return got
}

// Item 4 (Astra verdict 9): a minion CLI before v0.35.4 sends no intent and,
// without --allow-new, allow_new=false, which keeps meaning update only. Its
// refusal for an app that is not installed (or that Android hides) names the
// fix in the reason the old CLI prints; an explicit update_only, a legacy
// --allow-new and an unrelated refusal (another signer) get no hint.
func TestLegacyUpdateOnlyRefusalNamesTheFix(t *testing.T) {
	r := newRig(t, nil)
	r.be.online[wAlicePi1.ID] = Online{WorkerID: wAlicePi1.ID, OwnerID: idAlice, Version: proto.Version{Major: 1, Minor: 0},
		Ops: []string{ops.OpAppInstall}, Features: []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}}
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{wAlicePi1.ID: {ID: wAlicePi1.ID, OwnerID: idAlice}}}
	r.rt.SetAppJobs(NewAppJobs(st, &fakeAppAudit{}, nil, nil))
	ctx := context.Background()
	hidden := "Android does not show Minion whether org.example.notepad is installed; this request accepts only an update, so nothing was installed"
	refused := func(job, reason string) ops.AppInstallResult {
		return ops.AppInstallResult{JobID: job, Outcome: ops.AppInstallRefused, Phase: ops.AppJobBlocked,
			ReasonCode: ops.AppReasonRefusedByCheck, Reason: reason}
	}
	install := func(a ops.AppInstallArgs, answer ops.AppInstallResult) ops.AppInstallResult {
		t.Helper()
		r.script(newFakeStream(resultFrame(t, answer)))
		res, err := r.rt.Call(ctx, CallRequest{Principal: routeAlice(), Op: ops.OpAppInstall, WorkerID: wAlicePi1.ID, Args: a})
		if err != nil {
			t.Fatal(err)
		}
		return legacyResult(t, res)
	}
	legacy := ops.AppInstallArgs{WorkerID: wAlicePi1.ID, Path: "x.apk"}

	got := install(legacy, refused("j1", hidden))
	if !strings.HasPrefix(got.Reason, hidden+"; ") || !strings.Contains(got.Reason, legacyUpdateOnlyHint) ||
		!strings.Contains(got.NextAction, "--allow-new") || got.Outcome != ops.AppInstallRefused {
		t.Fatalf("legacy refusal = %+v", got)
	}
	// A v0.35.0 Worker words it "is not installed on this device".
	old := "org.example.notepad is not installed on this device; pass --allow-new to install a new app"
	if got := install(legacy, refused("j2", old)); !strings.Contains(got.Reason, legacyUpdateOnlyHint) {
		t.Fatalf("legacy refusal of an older Worker = %+v", got)
	}
	// No hint: an explicit update_only, a legacy --allow-new, another signer.
	explicit := ops.AppInstallArgsFor(wAlicePi1.ID, "x.apk", ops.AppInstallIntentUpdateOnly)
	if got := install(explicit, refused("j3", hidden)); got.Reason != hidden {
		t.Fatalf("explicit update_only = %+v", got)
	}
	allowNew := legacy
	allowNew.AllowNew = true
	if got := install(allowNew, refused("j4", hidden)); got.Reason != hidden {
		t.Fatalf("legacy --allow-new = %+v", got)
	}
	signer := "the APK is signed with another key than the installed app"
	if got := install(legacy, refused("j5", signer)); got.Reason != signer {
		t.Fatalf("signer refusal = %+v", got)
	}
	// The legacy meaning is unchanged: the job is recorded as update_only.
	if row, ok, _ := st.AppInstallJob(ctx, wAlicePi1.ID, "j1"); !ok || row.Intent != ops.AppInstallIntentUpdateOnly {
		t.Fatalf("recorded job = %+v, %v", row, ok)
	}
}

// A raw result keeps every field the Worker sent and gains the hint.
func TestLegacyHintKeepsRawFields(t *testing.T) {
	raw := json.RawMessage(`{"outcome":"refused","reason":"x is not installed on this device.","future_field":7}`)
	out, ok := withLegacyHint(raw).(json.RawMessage)
	if !ok {
		t.Fatal("not raw")
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["future_field"] != float64(7) || m["reason"] != "x is not installed on this device; "+legacyUpdateOnlyHint || m["next_action"] == "" {
		t.Fatalf("raw = %s", out)
	}
}

// A Worker with an enrolled controller refuses a request without the APK's
// digest at the Hub; for an older CLI (no intent) the refusal says to update
// the CLI or use Install on the Hub.
func TestLegacyDigestRefusalNamesTheFix(t *testing.T) {
	r := newRig(t, nil)
	r.be.online[wAlicePi1.ID] = Online{WorkerID: wAlicePi1.ID, OwnerID: idAlice, Version: proto.Version{Major: 1, Minor: 0},
		Ops: []string{ops.OpAppInstall}, Features: []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}}
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{wAlicePi1.ID: {ID: wAlicePi1.ID, OwnerID: idAlice}}}
	aj := NewAppJobs(st, &fakeAppAudit{}, nil, nil)
	_, spki := newControllerKey(t)
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{},
		ctl: map[string]store.AndroidControllerRow{wAlicePi1.ID: {WorkerID: wAlicePi1.ID, BindingID: "b-1", KeySPKI: spki}}}
	aj.SetController(cs, newCtlHub(t).signer(), nil)
	r.rt.SetAppJobs(aj)
	ctx := context.Background()
	call := func(a ops.AppInstallArgs) *proto.Error {
		t.Helper()
		s := newFakeStream(resultFrame(t, ops.AppInstallResult{JobID: "j0", Outcome: ops.AppInstallInstalling}))
		r.script(s)
		_, err := r.rt.Call(ctx, CallRequest{Principal: routeAlice(), Op: ops.OpAppInstall, WorkerID: wAlicePi1.ID, Args: a})
		var pe *proto.Error
		if !errors.As(err, &pe) || pe.Code != proto.CodeInvalidArgument || len(s.written) != 0 {
			t.Fatalf("install without a digest: %v (%d frames)", err, len(s.written))
		}
		return pe
	}
	if pe := call(ops.AppInstallArgs{WorkerID: wAlicePi1.ID, Path: "x.apk"}); !strings.Contains(pe.Message, legacyDigestHint) {
		t.Fatalf("legacy = %q", pe.Message)
	}
	if pe := call(ops.AppInstallArgsFor(wAlicePi1.ID, "x.apk", ops.AppInstallIntentInstall)); strings.Contains(pe.Message, "older minion CLI") {
		t.Fatalf("current CLI = %q", pe.Message)
	}
}
