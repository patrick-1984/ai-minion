//go:build e2e && unix

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Release A gate finding 16: an ordinary session with the apps_install flag
// of a grant cancels an install job by its id on its call stream: the
// cancellation is routed by its Worker and audited with the grant, never
// answered with an internal error.
func TestAppInstallCancelFromAnOrdinarySession(t *testing.T) {
	e := startFilesE2E(t)
	a := e.startWorker("coder-box", fxWorkerOptions{master: true}, "wb-2")
	b := e.startWorker("phone", fxWorkerOptions{apps: true}, "build")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	yes := true
	args := ops.GrantSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, SourceScope: ops.GrantSourceSession,
		SourceWorkerID: a.id, SourceSession: "wb-2", Targets: []ops.GrantTarget{{WorkerID: b.id}},
		Level: ops.GrantLevelControl, AppsInstall: &yes}
	code, body := e.ph.do("POST", "/api/v1/ops/"+ops.OpGrantSet, args, e.owner)
	var res ops.GrantSetResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &res) != nil || len(res.CreatedIDs) != 1 {
		t.Fatalf("grant_set: %d %s", code, body)
	}
	g := res.Grant

	// The cancellation reaches the Worker, which answers for its own jobs
	// (before the fix the Hub answered internal: unreadable arguments).
	if err := ordinaryCall(ctx, a, "wb-2", ops.OpAppInstallCancel, ops.AppInstallCancelArgs{WorkerID: b.id, ID: "nojob"}, nil); codeOf(err) != proto.CodeNotFound {
		t.Fatalf("cancel from an ordinary session = %v", err)
	}
	code, body = e.ph.do("POST", "/api/v1/ops/"+ops.OpAuditList, ops.AuditListArgs{Action: ops.OpAppInstallCancel}, e.ph.admin)
	var list ops.AuditListResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil {
		t.Fatalf("audit_list: %d %s", code, body)
	}
	found := false
	for _, ev := range list.Events {
		found = found || ev.Source == a.id+":wb-2" && ev.Target == b.id && strings.Contains(ev.GrantID, g.ID)
	}
	if !found {
		t.Fatalf("no audit row of the cancellation with its grant: %s", body)
	}
}
