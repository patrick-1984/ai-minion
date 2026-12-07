package workers

import (
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestPolicyMapWelcomeMember: the welcome member enforcement (epic E4) is
// absent unless it is stated, so an older Worker and a Worker of the legacy
// model read the welcome as before; stated, it carries the one value map.
func TestPolicyMapWelcomeMember(t *testing.T) {
	if strings.Contains(string(mustJSON(t, Welcome{Type: proto.TypeWelcome})), `"enforcement"`) {
		t.Error("an unstated enforcement is on the wire")
	}
	body := string(mustJSON(t, Welcome{Type: proto.TypeWelcome, Enforcement: proto.EnforcementMap}))
	if !strings.Contains(body, `"enforcement":"map"`) {
		t.Errorf("welcome = %s", body)
	}
}
