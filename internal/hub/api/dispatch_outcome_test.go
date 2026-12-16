package api

import (
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A worker_update the Worker did not start is audited as a failure.
func TestWorkerUpdateAuditOutcome(t *testing.T) {
	if got := outcomeOf(ops.WorkerUpdateResult{Accepted: true}); got != AuditOutcomeSuccess {
		t.Errorf("accepted = %q", got)
	}
	if got := outcomeOf(ops.WorkerUpdateResult{Reason: "x"}); got != auditOutcomeError {
		t.Errorf("refused = %q", got)
	}
	if got := outcomeOf(&ops.WorkerUpdateResult{Reason: "x"}); got != auditOutcomeError {
		t.Errorf("refused pointer = %q", got)
	}
	// Already up to date: nothing to install, a success with its detail.
	up := ops.WorkerUpdateResult{UpToDate: true, Reason: "up to date: v0.35.4 (release v0.35.5 carries this build)"}
	if got := outcomeOf(up); got != AuditOutcomeSuccess {
		t.Errorf("up to date = %q", got)
	}
	if got := outcomeOf(&up); got != AuditOutcomeSuccess {
		t.Errorf("up to date pointer = %q", got)
	}
	if d := resultDetail(up); d != "up_to_date=true" {
		t.Errorf("up to date detail = %q", d)
	}
}

// Gate B finding 16: every terminal device_packages outcome reaches the
// dispatcher's audit row as itself, with the operation's details; only a
// verified ok is a success.
func TestDevicePackagesAuditOutcome(t *testing.T) {
	base := ops.DevicePackagesResult{OpID: ops.NewUUIDv7(), Action: ops.DevicePackagesDisable, Package: "org.example.notepad"}
	cases := []struct {
		outcome, code string
		verified      bool
		want          string
	}{
		{ops.DevicePackagesOK, "", true, AuditOutcomeSuccess},
		{ops.DevicePackagesOK, "", false, ops.DevicePackagesFailed},
		{ops.DevicePackagesRefused, ops.DeviceReasonProtected, true, ops.DevicePackagesRefused},
		{ops.DevicePackagesUnsupported, ops.DeviceReasonBackend, false, ops.DevicePackagesUnsupported},
		{ops.DevicePackagesFailed, ops.DeviceReasonUnverified, false, ops.DevicePackagesFailed},
		{"", "", false, ops.DevicePackagesFailed},
	}
	for _, c := range cases {
		r := base
		r.Outcome, r.ReasonCode, r.Verified = c.outcome, c.code, c.verified
		if got := outcomeOf(r); got != c.want {
			t.Errorf("%s verified=%v: outcome %q, want %q", c.outcome, c.verified, got, c.want)
		}
		if got := outcomeOf(&r); got != c.want {
			t.Errorf("%s pointer: outcome %q", c.outcome, got)
		}
		d := resultDetail(r)
		if !strings.Contains(d, "action=disable") || !strings.Contains(d, "package=org.example.notepad") ||
			strings.Contains(d, "verified=true") != c.verified || (c.code != "" && !strings.Contains(d, "reason_code="+c.code)) {
			t.Errorf("%s: detail %q", c.outcome, d)
		}
	}
	if d := resultDetail(ops.DevicePackagesResult{Action: "hide", Package: "a.b", ReasonCode: "x y=\"z\""}); strings.ContainsAny(d, "\"") ||
		!strings.Contains(d, "reason_code=x_y__z_") {
		t.Errorf("unsafe detail %q", d)
	}
}
