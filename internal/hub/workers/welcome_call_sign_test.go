package workers

import (
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestCallProofVectorsWelcomeMember: the welcome member call_sign_v1 (epic
// E5) is absent unless it is stated, so an older Worker and a Worker that did
// not announce call.sign read the welcome as before; stated, it is true.
func TestCallProofVectorsWelcomeMember(t *testing.T) {
	if strings.Contains(string(mustJSON(t, Welcome{Type: proto.TypeWelcome})), `"call_sign_v1"`) {
		t.Error("an unstated call_sign_v1 is on the wire")
	}
	body := string(mustJSON(t, Welcome{Type: proto.TypeWelcome, CallSignV1: true}))
	if !strings.Contains(body, `"call_sign_v1":true`) {
		t.Errorf("welcome = %s", body)
	}
}
