package api

import (
	"context"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// app_install is a Worker op that mutates, so the dispatcher audits every
// request, denied ones included, with the outcome the Worker reported and the
// package, version and signer of the APK.
func TestAppInstallIsAudited(t *testing.T) {
	op, ok := ops.Lookup(ops.OpAppInstall)
	if !ok || !auditedMutation(op) {
		t.Fatalf("app_install is not audited by the dispatcher: %+v", op)
	}
	for _, c := range []struct{ outcome, want string }{
		{ops.AppInstallInstalled, "installed"},
		{ops.AppInstallNeedsConfirmation, "needs_confirmation_on_device"},
		{ops.AppInstallRefused, "refused"},
		{ops.AppInstallFailed, "failed"},
		{"", auditOutcomeError},
	} {
		r := &ops.AppInstallResult{Outcome: c.outcome}
		if got := outcomeOf(r); got != c.want {
			t.Errorf("outcome %q audited as %q, want %q", c.outcome, got, c.want)
		}
	}
	d := resultDetail(&ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Package: "org.example.app", VersionCode: 3,
		SignerSHA256: strings.Repeat("ab", 32)})
	if !strings.Contains(d, "package=org.example.app") || !strings.Contains(d, "version_code=3") ||
		!strings.Contains(d, "signer="+strings.Repeat("ab", 32)) {
		t.Errorf("detail = %q", d)
	}
	// A refusal with a reason in words (and a version name with a space)
	// still fits the audit grammar: the row is written, not refused.
	for _, r := range []ops.AppInstallResult{
		{Outcome: ops.AppInstallRefused, Package: "org.example.app", VersionName: "1.2 beta", Reason: `the APK is signed with "another" key: a=b`},
		{Outcome: ops.AppInstallFailed, Reason: "Android said: INSTALL_FAILED_INSUFFICIENT_STORAGE"},
	} {
		d := proto.AppendDetail("proof=bound", resultDetail(r))
		if !audit.ValidDetail(d) || !strings.Contains(d, "reason=") {
			t.Errorf("detail %q is not a valid audit detail", d)
		}
	}
	if resultDetail(ops.WriteResult{}) != "" {
		t.Error("another result got an app install detail")
	}
}

type recordedAudit struct{ events []audit.Event }

func (r *recordedAudit) Record(_ context.Context, ev audit.Event) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	r.events = append(r.events, ev)
	return nil
}

// AND-06: a job that finished after app_install answered is audited once by
// its id, with its final phase, when app_install_status first shows it; a
// running job is not; the cancel op is audited as a write.
func TestAppInstallResultsAreAuditedByID(t *testing.T) {
	if op, ok := ops.Lookup(ops.OpAppInstallCancel); !ok || !auditedMutation(op) {
		t.Fatalf("app_install_cancel is not audited by the dispatcher: %+v", op)
	}
	rec := &recordedAudit{}
	d := &Dispatcher{Audit: rec}
	op, _ := ops.Lookup(ops.OpAppInstallStatus)
	worker := ops.NewUUIDv7()
	c := &Call{Op: op, Identity: Identity{Actor: "user:alice"}, Resource: authz.WorkerResource{ID: worker}}
	st := ops.AppInstallStatus{Jobs: []ops.AppInstallResult{
		{JobID: "j-running", Phase: ops.AppJobWaitingForAndroid, Outcome: ops.AppInstallNeedsConfirmation},
		{JobID: "j-late", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled, Package: "org.example.app", VersionCode: 4},
	}, Job: &ops.AppInstallResult{JobID: "j-expired", Phase: ops.AppJobExpired, Outcome: ops.AppInstallFailed, Reason: "nobody confirmed"}}
	d.auditAppResults(context.Background(), c, st)
	d.auditAppResults(context.Background(), c, &st)
	if len(rec.events) != 2 {
		t.Fatalf("events = %+v", rec.events)
	}
	for _, ev := range rec.events {
		if ev.Action != AuditActionAppInstallResult || ev.Target != worker || ev.Actor != "user:alice" || !strings.Contains(ev.Detail, "job=j-") {
			t.Errorf("event = %+v", ev)
		}
	}
	if !strings.Contains(rec.events[0].Detail, "phase=installed") || rec.events[0].Outcome != ops.AppInstallInstalled ||
		!strings.Contains(rec.events[1].Detail, "phase=expired") || rec.events[1].Outcome != ops.AppInstallFailed {
		t.Errorf("events = %+v", rec.events)
	}
	// Another op's result is not read.
	other, _ := ops.Lookup(ops.OpAppInstall)
	d.auditAppResults(context.Background(), &Call{Op: other, Resource: authz.WorkerResource{ID: worker}}, st)
	if len(rec.events) != 2 {
		t.Fatal("an app_install result was audited as a late outcome")
	}
}
