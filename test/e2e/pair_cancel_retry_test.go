//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
)

// A40: a pairing that was cancelled (Ctrl+C) and started again shows a code
// at once, within the first code's lifetime and after it, and never a lone
// "The pairing code expired." without the box of the new code.
func TestACancelledPairingStartedAgainShowsANewCodeAtOnce(t *testing.T) {
	h, ps := newPairingConnHub(t)
	w := newCompWorkerState(t)
	for round := 0; round < 3; round++ {
		var out syncLog
		code := identity.NewPairingCode()
		p := newCompPairer(t, h, w, &out, func() identity.PairingCode { return code })
		run, cancel := runPairer(p)
		eventually(t, "the Hub to hold the Worker as pending", func() bool { return ps().IsPending(code.PairingID()) })
		eventually(t, "the code box", func() bool { return strings.Contains(out.String(), code.String()) })
		if strings.Contains(out.String(), "expired") {
			t.Fatalf("round %d: the box says expired: %s", round, out.String())
		}
		cancel()
		run.wait(t)
		w.restart()
		time.Sleep(50 * time.Millisecond)
	}
}

// Without an expected fingerprint and with a certificate this computer does not
// trust, the Worker does not offer an admission: only its code pairs.
func TestARealWorkerWithoutATrustedHubIsNotAdmittable(t *testing.T) {
	h, ps := newPairingConnHub(t)
	w := newCompWorkerState(t)
	out := &syncLog{}
	code := identity.NewPairingCode()
	run, cancel := runPairer(newCompPairer(t, h, w, out, func() identity.PairingCode { return code }))
	defer cancel()
	eventually(t, "the Hub to hold the Worker", func() bool { return ps().IsPending(code.PairingID()) })
	eventually(t, "the box with the Hub's words", func() bool {
		return strings.Contains(out.String(), "confirmed by the pairing code")
	})
	if strings.Contains(out.String(), "Pairing requests") {
		t.Fatalf("an untrusted Hub may admit:\n%s", out.String())
	}
	if !strings.Contains(out.String(), h.service().Identity().Fingerprint().Words()) {
		t.Fatalf("the box lacks the Hub's words:\n%s", out.String())
	}
	if _, err := ps().Claim(context.Background(), workers.ClaimRequest{UserID: "alice", Code: code.String(), IP: claimIP()}); err != nil {
		t.Fatal(err)
	}
	run.wait(t)
	if run.err != nil {
		t.Fatal(run.err)
	}
}
