package agent

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// The hub_check values of an invitation code (E1) and of trusted TLS (E2)
// are understood wherever a Worker compares hub_check with a list: the status
// line names them, their anchor is the key a fingerprint may name after a
// signed rotation (no quarantine), and verify-hub reports them (C10).
func TestWorkerCodeInputHubCheckValuesInTheAgent(t *testing.T) {
	ctx := context.Background()
	for check, text := range map[string]string{store.HubCheckCode: "invitation code", store.HubCheckTLS: "TLS certificate"} {
		old, _ := identity.GenerateKey()
		f := newCheckFixture(t, check, string(old.Fingerprint()))
		line := hubCheckLine(f.load(t))
		if !strings.Contains(line, text) || strings.Contains(line, "not verified") ||
			!strings.Contains(line, "reached by verified rotation from "+old.Fingerprint().Words()) {
			t.Errorf("%s: status line %q", check, line)
		}
		var out bytes.Buffer
		if err := CheckEnrolledHub(ctx, f.enr, mustMatcher(t, string(old.Fingerprint())), &out, f.log); err != nil {
			t.Fatal(err)
		}
		if enr := f.load(t); enr.Check() != check || out.Len() != 0 {
			t.Errorf("%s: the anchor was not accepted: %+v %q", check, enr, out.String())
		}
		r, err := VerifyHub(ctx, f.enr, mustMatcher(t, string(old.Fingerprint())))
		if err != nil || r.Outcome != VerifyRotated || r.Checked != check {
			t.Errorf("%s: verify-hub with the anchor: %+v %v", check, r, err)
		}
		r, err = VerifyHub(ctx, f.enr, mustMatcher(t, string(f.hub.Fingerprint())))
		if err != nil || r.Outcome != VerifyMatch || r.Checked != check {
			t.Errorf("%s: verify-hub with the pin: %+v %v", check, r, err)
		}
		if enr := f.load(t); enr.Check() != store.HubCheckFingerprint {
			t.Errorf("%s: a match records %q", check, enr.Check())
		}
	}
}
