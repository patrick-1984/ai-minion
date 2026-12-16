package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// accessViewMap is a map of the rig's Worker with a peer that has a rule, a
// peer that holds a bound key, and a person with two keys.
func accessViewMap(serial uint64) policymap.Map {
	m := mapOf(serial, policymap.User{UserID: "user-1", Name: "alice", Actions: []ops.Action{ops.ActionRead, ops.ActionOperate},
		Keys: []policymap.Key{
			{KeyID: "key-1", Name: "ci", Actions: []ops.Action{ops.ActionRead}},
			{KeyID: "key-2", Name: "bot", Actions: []ops.Action{ops.ActionRead}, WorkerID: "w-3"},
		}})
	pub := bytes.Repeat([]byte{7}, 32)
	m.Peers = []policymap.Peer{
		{WorkerID: "w-2", WorkerPub: pub, Name: "build", OwnerID: "user-2", Rules: []policymap.Rule{
			{SourceSession: "main", Kind: policymap.KindDirect, Level: policymap.LevelControl, Flags: []ops.RuleFlag{ops.FlagCommandShell}},
		}},
		{WorkerID: "w-3", WorkerPub: pub, Name: "phone", OwnerID: "user-1"},
	}
	return m
}

// askAccess runs OpLocalAccess through the local socket's executor.
func askAccess(t *testing.T, l localExecutor) AccessReply {
	t.Helper()
	raw, err := l.Execute(context.Background(), localapi.Request{Op: OpLocalAccess}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var reply AccessReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("reply %s: %v", raw, err)
	}
	return reply
}

// TestAccessViewLocal: the local action "who can access this Worker" returns
// the enforcement model of the connection, the map it holds in readable form
// (the one the Hub signed, without the Workers' keys) and the newest rows of
// the policy log with what verifies each.
func TestAccessViewLocal(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	l := localExecutor{conn: r.f.conn, policyLog: r.f.st, stateDir: "/state", log: r.f.conn.log}

	reply := askAccess(t, l)
	if reply.StateDir != "/state" || reply.Enforcement != AccessMapEnforced || reply.Map != nil || reply.Log == nil || len(reply.Log) != 0 {
		t.Fatalf("before the first map: %+v", reply)
	}

	m := accessViewMap(5)
	f := r.seal(m)
	r.sendMap(0, m)
	reply = askAccess(t, l)
	want := m.View()
	got, _ := json.Marshal(reply.Map)
	wantJSON, _ := json.Marshal(want)
	if reply.Enforcement != AccessMapEnforced || !bytes.Equal(got, wantJSON) {
		t.Fatalf("map = %s, want %s", got, wantJSON)
	}
	if strings.Contains(string(got), "pub") {
		t.Fatalf("the readable map carries a key: %s", got)
	}
	if v := reply.Map; v.Serial != 5 || len(v.Peers) != 2 || v.Peers[0].Name != "build" || len(v.Peers[0].Rules) != 1 ||
		v.Peers[0].Rules[0].Text() != `session "main" -> every session: control (direct grant); command_shell` ||
		len(v.Users) != 1 || len(v.Users[0].Keys) != 2 || v.Users[0].Keys[1].WorkerID != "w-3" {
		t.Fatalf("map = %+v", v)
	}
	doc, sig, err := f.Decode()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(doc)
	if len(reply.Log) != 1 {
		t.Fatalf("log = %+v", reply.Log)
	}
	if e := reply.Log[0]; e.Verdict != store.PolicyApplied || e.Serial != 5 || e.MapSHA256 != hex.EncodeToString(digest[:]) ||
		!bytes.Equal(e.Sig, sig) || e.CertSerial != mapCertSerial || !strings.HasPrefix(e.Summary, "first map") || e.At.IsZero() {
		t.Fatalf("log row = %+v", e)
	}

	// A change adds a row, newest first.
	m2 := accessViewMap(6)
	m2.Users[0].Keys = m2.Users[0].Keys[:1]
	r.sendMap(0, m2)
	reply = askAccess(t, l)
	if len(reply.Log) != 2 || reply.Log[0].Serial != 6 || !strings.Contains(reply.Log[0].Summary, "API key removed: bot (key-2)") ||
		reply.Map.Serial != 6 {
		t.Fatalf("after a change: map %+v log %+v", reply.Map, reply.Log)
	}

	t.Run("legacy", func(t *testing.T) {
		r := newMapRig(t, 1, func(*HubWelcome) {})
		if reply := askAccess(t, localExecutor{conn: r.f.conn, policyLog: r.f.st, log: r.f.conn.log}); reply.Enforcement != AccessLegacy || reply.Map != nil {
			t.Fatalf("legacy: %+v", reply)
		}
	})
	t.Run("offline", func(t *testing.T) {
		f := newConnFixture(t)
		if reply := askAccess(t, localExecutor{conn: f.conn, log: f.conn.log}); reply.Enforcement != AccessOffline || reply.Map != nil || len(reply.Log) != 0 {
			t.Fatalf("offline: %+v", reply)
		}
		if reply := askAccess(t, localExecutor{log: f.conn.log}); reply.Enforcement != AccessOffline {
			t.Fatalf("no connector: %+v", reply)
		}
	})
}

// TestAccessViewLocalLogRows: the local action returns the newest
// AccessLogRows rows of the policy log.
func TestAccessViewLocalLogRows(t *testing.T) {
	f := newConnFixture(t)
	for i := range AccessLogRows + 5 {
		if err := f.st.AppendPolicyLog(context.Background(), store.PolicyLogRow{Serial: uint64(i + 1), Verdict: store.PolicyApplied, Summary: "change"}); err != nil {
			t.Fatal(err)
		}
	}
	reply := askAccess(t, localExecutor{conn: f.conn, policyLog: f.st, log: f.conn.log})
	if len(reply.Log) != AccessLogRows || reply.Log[0].Serial != AccessLogRows+5 || reply.Log[0].MapSHA256 != "" || reply.Log[0].Sig != nil {
		t.Fatalf("log = %d rows, first %+v", len(reply.Log), reply.Log[0])
	}
}

// brokenPolicyLog is a policy log that cannot be read.
type brokenPolicyLog struct{}

func (brokenPolicyLog) ListPolicyLog(context.Context, int) ([]store.PolicyLogRow, error) {
	return nil, errors.New("database is locked")
}

// TestAccessViewLocalMapWithoutItsLog: a policy log that cannot be read
// does not hide the map the connection holds (C20): the reply has the map,
// no rows and why the log was not read.
func TestAccessViewLocalMapWithoutItsLog(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	r.sendMap(0, accessViewMap(5))
	reply := askAccess(t, localExecutor{conn: r.f.conn, policyLog: brokenPolicyLog{}, stateDir: "/state", log: r.f.conn.log})
	if reply.Enforcement != AccessMapEnforced || reply.Map == nil || reply.Map.Serial != 5 {
		t.Fatalf("map with an unreadable log: %+v", reply)
	}
	if len(reply.Log) != 0 || !strings.Contains(reply.LogError, "database is locked") {
		t.Fatalf("log %+v, log error %q", reply.Log, reply.LogError)
	}
}

// TestAccessViewStatusText: the section "Who can access this Worker" of
// `minion worker status` in every state, and the member access of --json.
func TestAccessViewStatusText(t *testing.T) {
	m := accessViewMap(42)
	m.IssuedAt = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC).UnixMilli()
	m.Self.PreviewOnly = true
	v := m.View()
	text := func(r StatusReport) string {
		var b strings.Builder
		if err := r.WriteText(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	out := text(StatusReport{Connection: StatusConnection{Live: true}, Access: &StatusAccess{Enforcement: AccessMapEnforced, Map: &v}})
	for _, want := range []string{
		"Who can access this Worker: access map serial 42 of 2026-12-06T10:00:00Z\n",
		"\n  This Worker itself: message, read; preview only (the Hub restricts this Worker)\n",
		"\n  Worker build (w-2):\n    session \"main\" -> every session: control (direct grant); command_shell\n",
		"\n  Worker phone (w-3):\n    no session rules: it holds a bound API key listed here\n",
		"\n  Person alice (user-1): operate, read\n",
		"\n    API key ci (key-1): read\n",
		"\n    API key bot (key-2): read; held by phone (w-3)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	var js strings.Builder
	if err := (StatusReport{Access: &StatusAccess{Enforcement: AccessMapEnforced, Map: &v}}).WriteJSON(&js); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Access StatusAccess `json:"access"`
	}
	if err := json.Unmarshal([]byte(js.String()), &decoded); err != nil || decoded.Access.Enforcement != AccessMapEnforced ||
		decoded.Access.Map == nil || decoded.Access.Map.Serial != 42 {
		t.Fatalf("json = %s (%v)", js.String(), err)
	}
	if strings.Contains(text(StatusReport{}), "Who can access") {
		t.Fatal("a report without the section prints it")
	}
	js.Reset()
	if err := (StatusReport{}).WriteJSON(&js); err != nil || strings.Contains(js.String(), `"access"`) {
		t.Fatalf("json without the section = %s", js.String())
	}

	empty := policymap.Map{Serial: 3, WorkerID: "w-1"}.View()
	for _, c := range []struct {
		access StatusAccess
		live   bool
		want   string
	}{
		{StatusAccess{Enforcement: AccessUnknown}, false, "Who can access this Worker: unknown (only a running Worker knows it)\n"},
		{StatusAccess{Enforcement: AccessUnknown}, true, "Who can access this Worker: unknown (the running Worker does not report it)\n"},
		{StatusAccess{Enforcement: AccessOffline}, true, "Who can access this Worker: unknown (the Worker is not connected to its Hub; the access map comes with each connection)\n"},
		{StatusAccess{Enforcement: AccessLegacy}, true, "Who can access this Worker: the Hub decides (it states no map enforcement for this connection)\n"},
		{StatusAccess{Enforcement: AccessMapEnforced}, true, "Who can access this Worker: nobody yet (no access map has arrived on this connection; the Worker refuses every request of the Hub until one does)\n"},
		{StatusAccess{Enforcement: AccessMapEnforced, Map: &empty}, true, "  This Worker itself: none\n  Nobody else: the map lists no Worker and no person\n"},
	} {
		a := c.access
		if out := text(StatusReport{Connection: StatusConnection{Live: c.live}, Access: &a}); !strings.Contains(out, c.want) {
			t.Errorf("%+v live %v:\n%s\nwant %q", c.access, c.live, out, c.want)
		}
	}

	// Labels of the Hub cannot reach the terminal as control characters.
	bad := policymap.Map{Serial: 1, WorkerID: "w-1", Users: []policymap.User{{UserID: "user-1", Name: "ev\x1b]52;c;x\x07il",
		Actions: []ops.Action{ops.ActionRead}, Keys: []policymap.Key{}}}}.View()
	if out := text(StatusReport{Access: &StatusAccess{Enforcement: AccessMapEnforced, Map: &bad}}); strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("control characters reached the text: %q", out)
	}
}

// TestStatusAccessRuleKeepsItsFlags: a rule between two of the longest
// session names, every byte escaped, still shows its flags (e4 followups 13).
func TestStatusAccessRuleKeepsItsFlags(t *testing.T) {
	long := strings.Repeat("\x01", proto.MaxPolicyLabelLen)
	v := ops.WorkerAccessMap{Serial: 1, WorkerID: "w1", Peers: []ops.WorkerAccessPeer{{WorkerID: "w2", Name: "peer", Rules: []ops.WorkerAccessRule{{
		SourceSession: long, TargetSession: long, Kind: ops.AccessRuleControl, Level: "control",
		Flags: []ops.RuleFlag{ops.FlagFilesPull, ops.FlagFilesPush}}}}}}
	var b strings.Builder
	if err := (StatusReport{Connection: StatusConnection{Live: true}, Access: &StatusAccess{Enforcement: AccessMapEnforced, Map: &v}}).WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "files_pull, files_push") {
		t.Fatalf("the rule's flags are cut:\n%s", b.String())
	}
}
