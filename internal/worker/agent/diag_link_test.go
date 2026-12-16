package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/diag"
)

// AND-10: with remote debug off, the owner (operate) or an administrator
// (manage) reads the diagnostics journal of a prior disconnect through the
// Hub; the in-memory log stays withheld and debug mutation stays refused.
func TestDiagReadWithDebugOff(t *testing.T) {
	d, _, _, _ := newTestDebug(t, false)
	d.journal = diag.New(t.TempDir(), nil)
	d.journal.SetConn("c-old")
	d.journal.Append("connected", "", "")
	d.journal.Append("disconnected", "transport", "read: EOF token=hunter2")
	d.journal.SetConn("")
	for _, act := range []ops.Action{ops.ActionOperate, ops.ActionManage} {
		rq := debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self"})
		rq.Actions = []ops.Action{act}
		res, err := d.handleLogs(context.Background(), rq)
		if err != nil {
			t.Fatalf("%s: %v", act, err)
		}
		r := res.(ops.WorkerLogsResult)
		if r.Diag == nil || len(r.Diag.Records) != 2 {
			t.Fatalf("%s: diag = %+v", act, r.Diag)
		}
		last := r.Diag.Records[1]
		if last.Kind != "disconnected" || last.Conn != "c-old" || strings.Contains(last.Detail, "hunter2") {
			t.Errorf("record = %+v", last)
		}
		if len(r.Lines) != 0 || r.LinesWithheld == "" {
			t.Errorf("the in-memory log is withheld with debug off: %+v", r)
		}
	}
	if _, err := d.handleDebug(context.Background(), debugRequest(ops.OpWorkerDebug, ops.WorkerDebugArgs{WorkerID: "w-self", Enabled: true})); err == nil {
		t.Fatal("debug mutation was allowed with allow_debug_remote off")
	}
	if d.live.Debug() {
		t.Fatal("debug was switched on")
	}
}

// AND-10: a local caller, another Worker's id and a reader without operate
// or manage (a viewer, a delegated terminal) are refused.
func TestDiagReadRefusals(t *testing.T) {
	d, _, _, _ := newTestDebug(t, false)
	d.journal = diag.New(t.TempDir(), nil)
	local := debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self"})
	local.Origin = nil
	if _, err := d.handleLogs(context.Background(), local); err == nil {
		t.Error("a local request was served")
	}
	if _, err := d.handleLogs(context.Background(), debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-other"})); err == nil {
		t.Error("another Worker's id was served")
	}
	viewer := debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self"})
	viewer.Actions = []ops.Action{ops.ActionRead}
	if _, err := d.handleLogs(context.Background(), viewer); err == nil {
		t.Error("a viewer read the diagnostics")
	}
	grant := debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self"})
	grant.Actions = []ops.Action{ops.ActionMessage, ops.ActionRead}
	if _, err := d.handleLogs(context.Background(), grant); err == nil {
		t.Error("a delegated terminal read the diagnostics")
	}
	bad := debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self", Before: "nope"})
	if _, err := d.handleLogs(context.Background(), bad); err == nil {
		t.Error("an invalid cursor was accepted")
	}
}

// AND-10: an owner change purges the journal (the stale owner sees nothing).
func TestDiagPurgedOnIdentityChange(t *testing.T) {
	d, _, _, _ := newTestDebug(t, false)
	d.journal = diag.New(t.TempDir(), nil)
	d.journal.Append("connected", "", "")
	d.identityChanged()
	res, err := d.handleLogs(context.Background(), debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self"}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.(ops.WorkerLogsResult).Diag.Records); n != 0 {
		t.Fatalf("%d records survived the owner change", n)
	}
}

// AND-10: with debug allowed both parts come back, and the answer is paged.
func TestDiagReadPagesAndKeepsLines(t *testing.T) {
	d, _, log, _ := newTestDebug(t, true)
	d.journal = diag.New(t.TempDir(), nil)
	for i := 0; i < 5; i++ {
		d.journal.Append("tick", "", "")
	}
	log.Info("a log line")
	res, err := d.handleLogs(context.Background(), debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self", Records: 2}))
	if err != nil {
		t.Fatal(err)
	}
	r := res.(ops.WorkerLogsResult)
	if len(r.Lines) == 0 || r.LinesWithheld != "" {
		t.Errorf("lines = %v", r.Lines)
	}
	if len(r.Diag.Records) != 2 || !r.Diag.Truncated || r.Diag.NextBefore == "" {
		t.Fatalf("page 1 = %+v", r.Diag)
	}
	res, err = d.handleLogs(context.Background(), debugRequest(ops.OpWorkerLogs, ops.WorkerLogsArgs{WorkerID: "w-self", Records: 10, Before: r.Diag.NextBefore}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.(ops.WorkerLogsResult).Diag.Records); n != 3 {
		t.Fatalf("page 2 = %d records", n)
	}
}

// AND-29: a restricted Worker serves diagnosis and signed updates only, with
// the precise reason; the lifted state serves again.
func TestExecutorUsageRestricted(t *testing.T) {
	ex := newEnv(t).ex
	ex.Handle(ops.OpWorkerLogs, func(context.Context, Request) (any, error) { return "logs", nil })
	ex.Handle(ops.OpSessionsList, func(context.Context, Request) (any, error) { return "list", nil })
	ex.SetUsageRestricted(RestrictedUsagePending)
	hub := &proto.Origin{Kind: proto.OriginUser, UserID: "owner"}
	if _, err := ex.Execute(context.Background(), Request{Op: ops.OpWorkerLogs, Args: json.RawMessage(`{}`), Origin: hub}); err != nil {
		t.Fatalf("diagnosis refused: %v", err)
	}
	_, err := ex.Execute(context.Background(), Request{Op: ops.OpSessionsList, Args: json.RawMessage(`{}`), Origin: hub})
	var ae *APIError
	if !errors.As(err, &ae) || !strings.Contains(ae.Message, "could not read its usage monitoring state") {
		t.Fatalf("err = %v", err)
	}
	// The local caller on the device is not restricted.
	if _, err := ex.Execute(context.Background(), Request{Op: ops.OpSessionsList, Args: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("local refused: %v", err)
	}
	ex.SetUsageRestricted("")
	if _, err := ex.Execute(context.Background(), Request{Op: ops.OpSessionsList, Args: json.RawMessage(`{}`), Origin: hub}); err != nil {
		t.Fatalf("lifted state still refuses: %v", err)
	}
}

func TestOpServerKeepsTheRestrictionOfItsOwnLink(t *testing.T) {
	ex := &fakeExec{}
	srv := newOpServer(t, ex)
	link := &Link{Restricted: RestrictedUsagePolicy}
	for _, frame := range []map[string]any{
		opRequest(ops.OpSessionsList, allActions, nil),
		{"type": proto.TypeShareProbe},
	} {
		if typ, code := serveOn(t, srv, link, frame); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("restricted link accepted %v: %s %s", frame, typ, code)
		}
	}
	if typ, code := serveOn(t, srv, link, opRequest(ops.OpWorkerLogs, allActions, nil)); typ != proto.TypeOpResult {
		t.Fatalf("restricted link refused diagnosis: %s %s", typ, code)
	}
	if got := ex.requests(); len(got) != 1 || got[0].Op != ops.OpWorkerLogs {
		t.Fatalf("unexpected operations reached the executor: %+v", got)
	}
}

// AND-32: a transient loss is reconnectable; a pause, a missing or
// quarantined enrollment and a changed Hub identity need a person.
func TestReconnectView(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		st   Status
		want string
	}{
		{Status{State: ConnConnected}, ReconnectConnected},
		{Status{State: ConnBackoff, LastError: "connect: EOF"}, ReconnectReconnectable},
		{Status{State: ConnIdle, Reason: ReasonPaused}, ReconnectLocalAction},
		{Status{State: ConnIdle, Reason: ReasonNotEnrolled}, ReconnectEnrollmentAction},
		{Status{State: ConnIdle, Reason: ReasonQuarantined}, ReconnectEnrollmentAction},
		{Status{State: ConnBackoff, Alarm: AlarmHubIdentityChanged}, ReconnectEnrollmentAction},
	} {
		tc.st.LastVerified = at
		v := NewReconnectView(tc.st)
		if v.State != tc.want || v.LastVerifiedAt != "2026-12-01T09:00:00Z" {
			t.Errorf("%+v -> %+v, want %s", tc.st, v, tc.want)
		}
	}
}

// AND-08: the journal ties the welcome, a planned close and the end to the
// connection generation of the link, and a new connection replays the old
// one's tail once.
func TestLinkDiagJournalsTheConnection(t *testing.T) {
	j := diag.New(t.TempDir(), nil)
	d := newLinkDiag(j, nil, nil)
	g := d.Attempt()
	if g.ID == "" || g.ProcStart == "" || g.At == "" {
		t.Fatalf("generation = %+v", g)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Link{Conn: g, ctx: ctx}
	d.Welcomed(l)
	d.Planned(proto.ClosingUpdate, time.Minute)
	cancel()
	d.Ended(l, "EOF", "")
	res, err := j.Read(diag.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, r := range res.Records {
		kinds = append(kinds, r.Kind+"/"+r.Reason+"/"+r.Conn)
	}
	want := []string{"process_start//", "connected//" + g.ID, "planned_close/update/" + g.ID, "disconnected/transport/" + g.ID}
	if strings.Join(kinds, " ") != strings.Join(want, " ") {
		t.Fatalf("records = %q, want %q", kinds, want)
	}
	g2 := d.Attempt()
	if p := j.Begin(*g2); len(p) != 1 || p[0].Conn != g.ID || len(p[0].Records) != 3 {
		t.Fatalf("replay = %+v", p)
	}
}

// Gate findings 21 and 22: the first report of a connection states the
// restriction it negotiated; a replay is acknowledged only when the Hub took
// it, so a reconnect whose report failed replays the old tail again.
func TestLinkDiagReportsRestrictionAndAcksReplays(t *testing.T) {
	j := diag.New(t.TempDir(), nil)
	d := newLinkDiag(j, nil, nil)
	var mu sync.Mutex
	var sent []proto.DiagReportArgs
	fail := true
	d.sendFn = func(_ context.Context, _ *Link, a proto.DiagReportArgs) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, a)
		if fail && a.ReplayConn != "" {
			return errors.New("the link ended")
		}
		return nil
	}
	welcome := func(restricted string) (*Link, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		l := &Link{Conn: d.Attempt(), ctx: ctx, Restricted: restricted, Welcome: HubWelcome{DiagReportV1: true}}
		d.Welcomed(l)
		return l, cancel
	}
	sentFor := func(conn string) []proto.DiagReportArgs {
		var out []proto.DiagReportArgs
		eventually(t, func() bool {
			mu.Lock()
			defer mu.Unlock()
			out = out[:0]
			for _, a := range sent {
				if a.Conn == conn {
					out = append(out, a)
				}
			}
			return len(out) > 0
		})
		return out
	}
	l1, c1 := welcome(RestrictedUsagePolicy)
	if a := sentFor(l1.Conn.ID); a[0].UsageRestricted == nil || *a[0].UsageRestricted != RestrictedUsagePolicy {
		t.Fatalf("first report = %+v", a[0])
	}
	d.Planned(proto.ClosingStop, time.Second)
	c1()
	d.Ended(l1, "EOF", proto.ClosingStop)
	// The reconnect's replay fails: the tail of c1 stays pending.
	l2, c2 := welcome("")
	eventually(t, func() bool {
		for _, a := range sentFor(l2.Conn.ID) {
			if a.ReplayConn == l1.Conn.ID {
				return true
			}
		}
		return false
	})
	c2()
	d.Ended(l2, "EOF", "")
	mu.Lock()
	fail = false
	mu.Unlock()
	l3, c3 := welcome("")
	defer c3()
	var replayed []string
	eventually(t, func() bool {
		replayed = replayed[:0]
		for _, a := range sentFor(l3.Conn.ID) {
			if a.ReplayConn != "" {
				replayed = append(replayed, a.ReplayConn)
			}
		}
		return len(replayed) == 2
	})
	if replayed[0] != l1.Conn.ID || replayed[1] != l2.Conn.ID {
		t.Fatalf("replayed = %v", replayed)
	}
	eventually(t, func() bool { return len(j.Begin(*l3.Conn)) == 0 })
}

// Gate finding 24: a change of the Worker's own file switch on a live
// connection is reported to the Hub (the hello stated the value it had then);
// an unchanged switch sends nothing.
func TestLinkDiagReportsTheFileSwitchLive(t *testing.T) {
	d := newLinkDiag(nil, nil, nil)
	var mode atomic.Value
	mode.Store("on")
	d.fileMode = func() string { return mode.Load().(string) }
	d.fileEvery = 5 * time.Millisecond
	reports := make(chan proto.DiagReportArgs, 8)
	d.sendFn = func(_ context.Context, _ *Link, a proto.DiagReportArgs) error {
		reports <- a
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &Link{Conn: d.Attempt(), ctx: ctx, Welcome: HubWelcome{DiagReportV1: true}}
	d.Welcomed(l)
	select {
	case a := <-reports:
		t.Fatalf("a report without a change: %+v", a)
	case <-time.After(50 * time.Millisecond):
	}
	mode.Store("send_only")
	select {
	case a := <-reports:
		if a.FileTransfer == nil || *a.FileTransfer != "send_only" || a.Conn != l.Conn.ID {
			t.Fatalf("report = %+v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the change was not reported")
	}
}
