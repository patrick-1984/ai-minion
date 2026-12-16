package web

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func diagServer(t *testing.T, w ops.WorkerInfo, st ops.WorkerDiagStatusResult, logs ops.WorkerLogsResult) (*Server, *fakeOps) {
	t.Helper()
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpWorkerDiagStatus, st).
		reply(ops.OpWorkerLogs, logs)
	connect(t, f)
	s, _ := listServer(t, d, d)
	return s, f
}

func ts(s string) *ops.Timestamp {
	t, _ := time.Parse(time.RFC3339, s)
	v := ops.Timestamp(t)
	return &v
}

// AND-08, AND-32, C2: offline, the panel shows the last-known device state
// with the blocking layer and next action, the last disconnect with the
// observed reason apart from the confirmed cause, the last verified
// connection and the removal deadline; it reads no journal and offers no read.
func TestDiagPanelOfflineLastKnown(t *testing.T) {
	w := wAliceInfo
	w.Online = false
	st := ops.WorkerDiagStatusResult{
		WorkerID: "w1", Reconnect: ops.ReconnectReconnectable, ReconnectReason: "it reconnects by itself when it can reach the Hub",
		LastVerified: ts("2026-12-01T09:00:00Z"), RemovalDeadline: ts("2026-12-31T09:00:00Z"),
		DeviceStatus: json.RawMessage(`{"schema":1}`), DeviceStatusAt: ts("2026-12-01T08:59:00Z"),
		Device: []ops.DeviceStateRow{{Name: "Battery use", State: "optimized", Blocked: true, Layer: "Android battery optimization",
			Reason: "battery_optimized", NextAction: "Allow unrestricted battery use for Minion in Android settings"}},
		LastDisconnect: &ops.WorkerDisconnect{Conn: "c-1", EndedAt: ops.Timestamp(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)),
			Observed: ops.ObservedEOF, ObservedDetail: "EOF", Cause: ops.CauseUnknown,
			Evidence: []proto.DiagRecord{{TS: "2026-12-01T09:00:01.000Z", Src: "app", Kind: "process_exit", Detail: "<b>x</b>"}}},
	}
	s, f := diagServer(t, w, st, ops.WorkerLogsResult{})
	rec := get(t, s, "/w/w1/diag", "X-Test-Session", "alice:user")
	body := rec.Body.String()
	mustHave(t, body, `data-diag-reconnect="reconnectable"`, "Reconnects by itself", "2026-12-01 09:00:00 UTC",
		`data-diag-removal`, "2026-12-31 09:00:00 UTC",
		`data-diag-observed="eof"`, `data-diag-cause="unknown"`, "the connection ended (EOF)", "unknown (nothing confirmed a cause)",
		`data-diag-device="last-known"`, "Last known", `data-diag-blocked`, "Android battery optimization",
		"Allow unrestricted battery use", "process_exit", "&lt;b&gt;x&lt;/b&gt;", "can be read when it reconnects")
	mustNotHave(t, body, `data-control="diag-read"`, "<b>x</b>")
	if len(f.called(ops.OpWorkerLogs)) != 0 {
		t.Fatal("a GET read the journal")
	}
}

// AND-10: online with diag.read.v1, one action reads the last hour with
// debug off; older records page back.
func TestDiagPanelReadsTheJournal(t *testing.T) {
	st := ops.WorkerDiagStatusResult{WorkerID: "w1", Online: true, DiagRead: true, Reconnect: ops.ReconnectConnected,
		LastDisconnect: &ops.WorkerDisconnect{Conn: "c-1", Observed: ops.ObservedEOF, Cause: proto.ClosingPause, CauseSource: ops.CauseSourceNotice}}
	logs := ops.WorkerLogsResult{LinesWithheld: "off", Diag: &ops.WorkerDiagJournal{
		Records:   []proto.DiagRecord{{TS: "2026-12-01T09:59:00.000Z", Src: "worker", Kind: "disconnected", Reason: "transport", Detail: "read: EOF", Conn: "c-1"}},
		Truncated: true, NextBefore: "123|worker|4", Partial: true,
	}}
	s, f := diagServer(t, wAliceInfo, st, logs)
	rec := get(t, s, "/w/w1/diag", "X-Test-Session", "alice:user")
	mustHave(t, rec.Body.String(), `data-control="diag-read"`, "Read the last hour of diagnostics", "paused on the device (the Worker said so before it closed)")
	rec = post(t, s, "/w/w1/diag", "alice:user", url.Values{})
	body := rec.Body.String()
	mustHave(t, body, "data-diag-records", "disconnected", "read: EOF", "c-1", "rotated out", `data-control="diag-older"`, `value="123|worker|4"`)
	calls := f.called(ops.OpWorkerLogs)
	if len(calls) != 1 || calls[0].Args["worker_id"] != "w1" || calls[0].User != "alice" {
		t.Fatalf("worker_logs calls = %+v", calls)
	}
	post(t, s, "/w/w1/diag", "alice:user", url.Values{"before": {"123|worker|4"}})
	if calls := f.called(ops.OpWorkerLogs); len(calls) != 2 || calls[1].Args["before"] != "123|worker|4" {
		t.Fatalf("older page = %+v", calls)
	}
}

// AND-10: a person who may not operate the Worker sees nothing and reads
// nothing.
func TestDiagPanelNotTheOwner(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	bob := wBobInfo
	bob.Online = true
	f := newFakeOps().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{bob}})
	connect(t, f)
	s, _ := listServer(t, d, d)
	rec := post(t, s, "/w/w2/diag", "alice:user", url.Values{})
	mustHave(t, rec.Body.String(), "Only the owner of this worker, or an administrator")
	if len(f.called(ops.OpWorkerLogs)) != 0 || len(f.called(ops.OpWorkerDiagStatus)) != 0 {
		t.Fatal("a person who may not operate the Worker got a read")
	}
}
