package workers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// Gate findings 1 and 21: the whole path through the real connect handler
// and CleanFacts. The signed hello's connection generation and device status
// reach the diagnostics; a live status update, the negotiated restriction
// and a close notice on that generation apply; the disconnect is recorded
// with the observed reason and the confirmed cause; offline, the stored
// last-known status and end are shown.
func TestDiagThroughTheConnectHandler(t *testing.T) {
	h := newTestHub(t, nil)
	d := NewDiag(h.st, h.svc.Registry(), nil, nil)
	if err := d.Bind(h.svc); err != nil {
		t.Fatal(err)
	}
	key := newKey(t)
	w := h.enrol(key, "owner-1", "tablet")

	cfg := h.workerConfig(key, "send_text")
	cfg.Features = []string{proto.FeatureDiagReportV1, proto.FeatureAndroidStatusV1, proto.FeatureDiagReadV1}
	status := json.RawMessage(`{"schema":1,"power":{"exempt":true}}`)
	cfg.Facts = transport.WorkerFacts{OS: "android", Conn: &proto.ConnGeneration{ID: "conn-a", BootID: "boot-1", At: "2026-12-01T10:00:00.000Z"},
		AndroidStatus: &status}
	res, err := h.dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !decodeWelcome(t, res).DiagReportV1 {
		t.Fatal("the welcome did not offer diag_report_v1")
	}
	sess, err := transport.NewSession(res.Channel, transport.RoleWorker, transport.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(w.ID) })
	on, _ := h.svc.Registry().Get(w.ID)
	if on.Facts.Conn == nil || on.Facts.Conn.ID != "conn-a" || on.Facts.AndroidStatus == nil {
		t.Fatalf("CleanFacts dropped the generation or the status: %+v", on.Facts)
	}
	st, err := d.Status(context.Background(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !st.DeviceLive || st.CurrentConn != "conn-a" || string(st.DeviceStatus) != `{"power":{"exempt":true},"schema":1}` {
		t.Fatalf("live status from the hello = %+v", st)
	}

	report := func(a proto.DiagReportArgs) {
		t.Helper()
		id := ops.NewUUIDv7()
		if typ, body := callOnce(t, sess, map[string]any{"type": proto.TypeOpRequest, "op": proto.OpDiagReportV1, "request_id": id, "args": a}); typ != proto.TypeOpResult {
			t.Fatalf("report answered %s: %s", typ, body)
		}
	}
	newer := json.RawMessage(`{"schema":1,"power":{"exempt":false}}`)
	restricted := "usage_policy_newer"
	report(proto.DiagReportArgs{Conn: "conn-a", AndroidStatus: &newer, UsageRestricted: &restricted})
	st, _ = d.Status(context.Background(), w.ID)
	if string(st.DeviceStatus) != `{"power":{"exempt":false},"schema":1}` || st.UsageRestricted != restricted || st.UsageRestrictedText == "" {
		t.Fatalf("live update = %+v", st)
	}
	report(proto.DiagReportArgs{Conn: "conn-a", Closing: &proto.DiagClosing{Reason: proto.ClosingPause, WithinSeconds: 30}})
	_ = sess.Close()
	eventually(t, "the Worker to go offline", func() bool { return !h.svc.Registry().IsOnline(w.ID) })
	eventually(t, "the end to be stored", func() bool {
		st, _ = d.Status(context.Background(), w.ID)
		return st.LastDisconnect != nil
	})
	if st.Online || st.DeviceLive || string(st.DeviceStatus) != `{"power":{"exempt":false},"schema":1}` {
		t.Fatalf("offline last known = %+v", st)
	}
	if d := st.LastDisconnect; d.Conn != "conn-a" || d.Cause != proto.ClosingPause || d.CauseSource != ops.CauseSourceNotice || d.Observed == "" {
		t.Fatalf("stored end = %+v", d)
	}
	if st.Reconnect != ops.ReconnectLocalAction || st.LastVerified == nil {
		t.Fatalf("reconnect = %+v", st)
	}
}
