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

// TestInvitationOpsFollowTheBuildSwitch starts the Hub from its own modules.
// While the build switch of epic E1 (proto.EnrollCodeEnabled) is off the Hub
// serves the key forms of the invitation operations and answers
// invitation_reveal and worker_enrollment_reissue unsupported_op; once it is
// on, it serves the code forms and both operations.
func TestInvitationOpsFollowTheBuildSwitch(t *testing.T) {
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
	if got, want := errCode(body), map[bool]proto.Code{false: proto.CodeUnsupportedOp, true: proto.CodeNotFound}[proto.EnrollCodeEnabled]; got != want {
		t.Errorf("invitation_reveal = %s, want %s", body, want)
	}
	_, body, _ = hc.do("POST", "/api/v1/ops/worker_enrollment_reissue", map[string]string{"worker_id": id}, hdr)
	if got := errCode(body); (got == proto.CodeUnsupportedOp) == proto.EnrollCodeEnabled {
		t.Errorf("worker_enrollment_reissue = %s", body)
	}
	code, body, _ = hc.do("POST", "/api/v1/ops/invitation_create", map[string]string{"validity": "1h"}, hdr)
	if proto.EnrollCodeEnabled {
		var res ops.InvitationCodeCreateResult
		if code != 200 || json.Unmarshal([]byte(body), &res) != nil || !strings.HasPrefix(res.Code, "MN-") || !strings.HasSuffix(res.Command, " --code "+res.Code) {
			t.Errorf("invitation_create = %d %s", code, body)
		}
	} else if errCode(body) != proto.CodeInvalidArgument || !strings.Contains(body, "mode") {
		// The key form wants a mode: it is the form that is served.
		t.Errorf("invitation_create = %d %s", code, body)
	}
}
