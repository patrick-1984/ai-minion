package workers

import (
	"context"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// A person on a Worker that is not user-managed is refused with a text that
// says what still reaches the Worker: on a converted Hub sessions with a
// grant (E12), on a Hub on the old rules also master sessions.
func TestNotUserManagedRefusalNamesGrants(t *testing.T) {
	for _, converted := range []bool{true, false} {
		r := newRig(t, func(c *RouterConfig) {
			c.UserManaged = func(context.Context, string) (bool, error) { return false, nil }
			c.AccessConverted = func() bool { return converted }
		})
		_, err := r.rt.Call(context.Background(), CallRequest{Principal: routeAlice(), Op: ops.OpSessionSnapshot,
			WorkerID: wAlicePi1.ID, Session: "main", Args: ops.SessionSnapshotArgs{Target: ops.Target{WorkerID: wAlicePi1.ID, SessionName: "main"}}})
		if proto.CodeOf(err) != proto.CodeForbidden || !strings.Contains(err.Error(), "grant") {
			t.Fatalf("converted %t: %v", converted, err)
		}
		if strings.Contains(err.Error(), "master sessions") == converted {
			t.Errorf("converted %t: %v", converted, err)
		}
	}
}
