package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid/hubidtest"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// TestInvitationOpsServeTheCodeForms starts the Hub from its own modules: it
// serves the code forms of the invitation operations, invitation_reveal and
// worker_enrollment_reissue, and no key form.
func TestInvitationOpsServeTheCodeForms(t *testing.T) {
	const adminPW = "invitation-codes-switch-pw-1"
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", adminPW)
	data := hubstore.Dir(t)
	hubidtest.Provision(t, data)
	h := startHub(t, &Config{DataDir: data}, DefaultRegistry.Clone())
	hc := newHubClient(t, h, "https")
	code, body, csrf := hc.login("root", adminPW)
	if code != 200 || csrf == "" {
		t.Fatalf("login = %d %s", code, body)
	}
	hdr := map[string]string{session.CSRFHeader: csrf}
	errCode := func(body string) proto.Code {
		var env struct {
			Error struct {
				Code proto.Code `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(body), &env)
		return env.Error.Code
	}

	id := ops.NewUUIDv7()
	_, body, _ = hc.do("POST", "/api/v1/ops/invitation_reveal", map[string]string{"id": id}, hdr)
	if got := errCode(body); got != proto.CodeNotFound {
		t.Errorf("invitation_reveal = %s, want %s", body, proto.CodeNotFound)
	}
	_, body, _ = hc.do("POST", "/api/v1/ops/worker_enrollment_reissue", map[string]string{"worker_id": id}, hdr)
	if got := errCode(body); got == proto.CodeUnsupportedOp {
		t.Errorf("worker_enrollment_reissue = %s", body)
	}
	code, body, _ = hc.do("POST", "/api/v1/ops/invitation_create", map[string]string{"validity": "1h"}, hdr)
	var res ops.InvitationCodeCreateResult
	if code != 200 || json.Unmarshal([]byte(body), &res) != nil || !strings.HasPrefix(res.Code, "MN-") || !strings.HasSuffix(res.Command, " --code "+res.Code) {
		t.Errorf("invitation_create = %d %s", code, body)
	}
	// The key form is not served: a request with its members is refused, and
	// the answer holds neither a key nor a code.
	code, body, _ = hc.do("POST", "/api/v1/ops/invitation_create", map[string]string{"mode": "one_time", "ttl": "1h"}, hdr)
	if errCode(body) != proto.CodeInvalidArgument || strings.Contains(body, "mnk_") || strings.Contains(body, `"code":"MN-`) {
		t.Errorf("invitation_create with the key form = %d %s", code, body)
	}
}
