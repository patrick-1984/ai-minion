//go:build e2e && unix

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Exercise the actual CLI without the fixture's usual --accept-usage flag.
// Approval must admit ordinary authorized calls, with baseline metadata and no fabricated acceptance.
func TestFirstConnectionWithoutUsageAcceptance(t *testing.T) {
	ctx := context.Background()
	h := newInviteHub(t)
	// The invitation fixture creates a user, but no role. A real user
	// must have the ordinary user role to operate their Worker.
	if _, err := h.st.DB().ExecContext(ctx, "INSERT INTO user_roles (user_id,role,source) VALUES ('alice','user','local')"); err != nil {
		t.Fatal(err)
	}
	key := h.newKey(t, 1)
	keyPath := filepath.Join(t.TempDir(), "invitation")
	if err := os.WriteFile(keyPath, []byte(key.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	w := startWorkerWithUsage(t, h.url(), state, keyPath, false)
	var id string
	eventually(t, "pending runtime connection", func() bool {
		rows, err := h.st.ListWorkers(ctx)
		if err != nil || len(rows) != 1 {
			return false
		}
		id = rows[0].ID
		on, ok := h.service().Registry().Get(id)
		return ok && on.Pending && on.Announces(ops.OpSessionsList)
	})
	approver, err := workers.NewApprover(workers.ApproverConfig{Store: h.st, Connections: h.service().Registry()})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := approver.Approve(ctx, workers.Actor{ID: "alice"}, id, ""); err != nil || !res.Changed {
		t.Fatalf("approval failed: %v", err)
	}
	check := func() {
		t.Helper()
		eventually(t, "approved runtime with acknowledged access map", func() bool {
			on, ok := h.service().Registry().Get(id)
			_, acked := h.service().Registry().AckedMap(id)
			return ok && !on.Pending && acked && on.Announces(ops.OpSessionsList)
		})
		if typ, code := hubAsk(t, h.service(), id, "alice"); typ != proto.TypeOpResult {
			t.Fatalf("approved owner session list: %s %s", typ, code)
		}
		if typ, code := hubAsk(t, h.service(), id, "unrelated"); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("unrelated user: %s %s", typ, code)
		}
		cmd := exec.Command(w.cmd.Path, "worker", "config", "usage", "--json", "--state-dir", state)
		cmd.Env = w.cmd.Env
		b, err := cmd.Output()
		var usage struct {
			Enrolled bool
			Accepted bool
			Enabled  bool
			Source   string
			WorkerID string `json:"worker_id"`
		}
		if err != nil || json.Unmarshal(b, &usage) != nil || !usage.Enrolled || usage.Accepted || !usage.Enabled || usage.Source != "default_on" || usage.WorkerID != id {
			t.Fatalf("unexpected enrollment usage status: %v", err)
		}
	}
	check()
	if err := w.stop(t); err != nil {
		t.Fatal(err)
	}
	eventually(t, "original connection closed", func() bool { return !h.service().Registry().IsOnline(id) })
	restarted := startWorkerWithUsage(t, h.url(), state, "", false)
	check()
	if err := restarted.stop(t); err != nil {
		t.Fatal(err)
	}
}
