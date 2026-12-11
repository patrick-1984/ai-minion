package store

import (
	"bytes"
	"encoding/json"
	"testing"
)

// Fixtures of the tables of Minion control, for the tests of the conversion
// on a database whose migration 0054 is held (WithAccessRemovalHeld).

func cvExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.DB().Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func cvPub(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, 32) }

// cvUser adds a user; role is "admin", "user" or "" (no role).
func cvUser(t *testing.T, s *Store, id, role string, active bool) {
	t.Helper()
	cvExec(t, s, `INSERT INTO users(id,username,active,created_at,updated_at) VALUES(?,?,?,1,1)`, id, id, active)
	if role != "" {
		cvExec(t, s, `INSERT INTO user_roles(user_id,role,source) VALUES(?,?,'local')`, id, role)
	}
}

func cvWorker(t *testing.T, s *Store, i int, id, owner string, approved bool) {
	t.Helper()
	approval := "pending"
	if approved {
		approval = "approved"
	}
	cvExec(t, s, `INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES(?,?,?,?,'private',1,?)`,
		id, cvPub(i), id, owner, approval)
}

func cvMaster(t *testing.T, s *Store, worker, session string, legacy any) {
	t.Helper()
	cvExec(t, s, `INSERT INTO master_session(worker_id,session_name,legacy_targets_json,created_by,created_at) VALUES(?,?,?,'t',1)`,
		worker, session, legacy)
}

// cvAccept adds an acceptance; sessions nil is SQL NULL (the whole Worker).
func cvAccept(t *testing.T, s *Store, target, source string, sessions any) {
	t.Helper()
	cvExec(t, s, `INSERT INTO control_accept(target_worker_id,source_worker_id,sessions_json,created_by,created_at) VALUES(?,?,?,'t',1)`,
		target, source, sessions)
}

func cvAcceptAll(t *testing.T, s *Store, worker string) {
	t.Helper()
	cvExec(t, s, `INSERT INTO worker_control(worker_id,user_managed,accept_all) VALUES(?,1,1)`, worker)
}

func cvBound(t *testing.T, s *Store, i int, worker, owner, session string, active bool, legacy string) {
	t.Helper()
	cvExec(t, s, `INSERT INTO bound_master_session(worker_id,owner_id,session_name,incarnation_id,worker_pub,generation,active,legacy_targets_json,changed_at)
	 VALUES(?,?,?,?,?,1,?,?,1)`, worker, owner, session, "inc-"+worker+"-"+session, cvPub(i), active, legacy)
}

func cvJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
