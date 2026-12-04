//go:build e2e && linux

package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The app's Worker runs beside the normal Worker of the same OS user: both
// are online, each on its own socket, and the app reaches the sessions of
// that normal Worker only through a grant, like any other Worker's.
func TestClaudeDesktopAppBesideANormalWorker(t *testing.T) {
	ph := startShareHub(t)
	e := &shareE2E{t: t, ph: ph}
	ownerID, owner := e.user("olivia")
	w1 := startController(t, ph, ownerID, "w1", "boss")
	app := newAppInstallIn(t, ph, w1.rt, w1.home)
	appID := app.enroll(ph, ownerID, "w1-claude")
	srv := app.server()
	session := srv.waitState("connected")["session"]
	// A call names its session as its source: the Hub has to list it first.
	waitFor(t, "the app's session in the Hub", func() bool {
		ws, ok := ph.events.Sessions(appID)
		return ok && len(ws.Sessions) == 1 && ws.Sessions[0].Name == session
	})
	if !ph.wsv.Registry().IsOnline(w1.wid) || !ph.wsv.Registry().IsOnline(appID) {
		t.Fatal("both Workers must be online")
	}
	if app.socket() == filepath.Join(w1.rt, "minion", "worker.sock") || !w1.socketUp() {
		t.Fatal("the app's Worker took the normal Worker's socket")
	}
	if code, out := w1.cli(t, "boss", "sessions_list", "--json"); code != 0 || !strings.Contains(out, `"boss"`) || strings.Contains(out, "app-") {
		t.Fatalf("the normal Worker's own listing: %d %s", code, out)
	}
	if r := srv.call(ops.OpSessionSnapshot, map[string]any{"target": targetOf(w1.wid, "boss")}); !r.IsError {
		t.Fatalf("a snapshot of the same PC's session without a grant: %s", r.text())
	}
	code, body := ph.do("POST", "/api/v1/ops/"+ops.OpGrantSet, ops.GrantSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		SourceScope: ops.GrantSourceWorker, SourceWorkerID: appID, TargetWorkerID: w1.wid, Level: ops.GrantLevelView}, owner)
	if code != http.StatusOK {
		t.Fatalf("grant_set: %d %s", code, body)
	}
	if r := srv.call(ops.OpSessionsList, map[string]any{"worker_id": w1.wid}); r.IsError || !strings.Contains(r.text(), `"boss"`) {
		t.Fatalf("sessions_list of the normal Worker with a grant: %s", r.text())
	}
}
