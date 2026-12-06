package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// The sessions of a Claude app host (no screens) carry the kind and state the
// host reports, in sessions_list and on the event stream alike, and no screen
// is ever read or classified.
func TestAppHostSessionsReportTheirOwnState(t *testing.T) {
	app := claude.New()
	e := newEnv(t, func(c *Config) { c.Host = app })
	tok := strings.Repeat("a", claude.TokenLength)
	name, end, err := app.Attach(tok)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	busy := app.Begin(tok)

	list := func() ops.SessionInfo {
		t.Helper()
		raw, err := e.call(ops.OpSessionsList, allActions, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var res ops.SessionsListResult
		if err := json.Unmarshal(raw, &res); err != nil || len(res.Sessions) != 1 || res.Sessions[0].Pane == nil {
			t.Fatalf("sessions_list = %s, %v", raw, err)
		}
		return res.Sessions[0]
	}
	s := list()
	if s.Name != name || s.Pane.Kind != claude.Kind || s.Pane.State != ops.PaneStateBusy || !strings.HasPrefix(s.InstanceID, claude.InstancePrefix) {
		t.Fatalf("listed %+v pane %+v", s, *s.Pane)
	}
	obs, err := NewHostObserver(HostObserverConfig{Host: app, Classifier: e.cls, Policy: e.policy})
	if err != nil {
		t.Fatal(err)
	}
	v, err := obs.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st := v[name]; st.Kind != claude.Kind || st.State != ops.PaneStateBusy || st.ScreenHash != "" {
		t.Fatalf("observed %+v", st)
	}
	busy()
	if s := list(); s.Pane.State != ops.PaneStateStable {
		t.Fatalf("after the call: %+v", *s.Pane)
	}
	v2, _ := obs.Observe(context.Background())
	if ch := Diff(v, v2); len(ch) != 1 || ch[0].Event != EventStateChanged || ch[0].Session.State != ops.PaneStateStable {
		t.Fatalf("diff %+v", ch)
	}
	// A read of the session returns the host's status card with the host's
	// kind and state, and no dialog (gate v3 finding 7).
	for _, op := range []string{ops.OpSessionSnapshot, ops.OpSessionCapture} {
		raw, err := e.call(op, allActions, map[string]any{"target": map[string]any{"session_name": name}})
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		var res ops.SessionSnapshotResult
		if err := json.Unmarshal(raw, &res); err != nil || len(res.Screen.Lines) == 0 || !strings.Contains(res.Screen.Lines[0], name) ||
			res.Pane.Kind != claude.Kind || res.Pane.State != ops.PaneStateStable || res.Pane.DialogDigest != "" || res.Pane.SessionCreated != 0 {
			t.Fatalf("%s = %s, %v", op, raw, err)
		}
	}
	e.cls.mu.Lock()
	defer e.cls.mu.Unlock()
	if len(e.cls.inputs) != 0 {
		t.Fatalf("a screen of the app host was classified: %d", len(e.cls.inputs))
	}
}
