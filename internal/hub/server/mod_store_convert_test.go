package server

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// seedMasters writes a data directory whose database holds a master session
// by name and an acceptance, as a Hub of v0.33 left it.
func seedMasters(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO users(id,username,active,created_at,updated_at) VALUES('root','root',1,1,1)`, nil},
		{`INSERT INTO user_roles(user_id,role,source) VALUES('root','admin','local')`, nil},
		{`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES('w1',?,'w1','root','private',1,'approved')`, []any{bytes.Repeat([]byte{1}, 32)}},
		{`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES('w2',?,'w2','root','private',1,'approved')`, []any{bytes.Repeat([]byte{2}, 32)}},
		{`INSERT INTO master_session(worker_id,session_name,legacy_targets_json,created_by,created_at) VALUES('w1','boss',NULL,'root',5)`, nil},
		{`INSERT INTO control_accept(target_worker_id,source_worker_id,sessions_json,created_by,created_at) VALUES('w2','w1',NULL,'root',5)`, nil},
	} {
		if _, err := st.DB().Exec(q.q, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startStoreHub starts a Hub with the core and store modules only and
// returns its store.
func startStoreHub(t *testing.T, cfg *Config) (*store.Store, *running) {
	t.Helper()
	r := NewRegistry()
	var st *store.Store
	for _, err := range []error{registerCore(r), registerStore(r),
		r.Register("grab-store", OrderStore+1, func(_ context.Context, env *Env) error {
			var err error
			st, err = Require[*store.Store](env)
			return err
		})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	h := startHub(t, cfg, r)
	return st, h
}

// The Hub of v0.34.0 converts the master sessions at its first start, before
// the withdrawal list is applied; a second start converts nothing.
func TestHubStartConvertsTheMasterSessions(t *testing.T) {
	dir := seedMasters(t)
	st, h := startStoreHub(t, &Config{DataDir: dir})
	if !st.AccessConverted() || st.AccessOldRulesReason() != "" {
		t.Fatalf("converted %t, reason %q", st.AccessConverted(), st.AccessOldRulesReason())
	}
	id := store.ConvertedGrantID("w1", "boss", "", "w2", "")
	g, err := st.SessionGrant(context.Background(), id)
	if err != nil || !g.Pipe || g.ConvertedFrom != store.GrantConvertedFromMaster {
		t.Fatalf("converted grant = %+v, %v", g, err)
	}
	if !strings.Contains(h.logs.String(), "master sessions converted into grants") {
		t.Errorf("no log line of the conversion:\n%s", h.logs.String())
	}
	h.stop(t)
	st2, _ := startStoreHub(t, &Config{DataDir: dir})
	rows, err := st2.ListSessionGrants(context.Background(), store.SessionGrantFilter{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("grants after a second start = %d, %v", len(rows), err)
	}
}

// MINION_ACCESS_CONVERSION=defer keeps the database on the old rules, and
// says why.
func TestHubStartDefersTheConversion(t *testing.T) {
	dir := seedMasters(t)
	st, _ := startStoreHub(t, &Config{DataDir: dir, DeferAccessConversion: true})
	if st.AccessConverted() || st.AccessOldRulesReason() != AccessReasonDeferred {
		t.Fatalf("converted %t, reason %q", st.AccessConverted(), st.AccessOldRulesReason())
	}
	if _, err := st.SessionControl(context.Background(), "w1", "boss"); err != nil {
		t.Fatalf("the old rules do not decide: %v", err)
	}
	if rows, _ := st.ListSessionGrants(context.Background(), store.SessionGrantFilter{}); len(rows) != 0 {
		t.Fatalf("grants of a deferred conversion: %d", len(rows))
	}
}
