package agent

import (
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// RC2 release-gate reproducers (Worker side).

// --- W5: an expired welcome must not leave its restriction applied ---------

// On a reconnect with the same certificate neither the pin nor the ratchet
// moves, so no ratchet commit runs before the welcome. The deadline passes
// while the welcome write waits for the state lock: nothing is stored and the
// in-memory policy is unchanged.
func TestAnExpiredWelcomeWithoutRatchetChangeLeavesThePolicyUnchanged(t *testing.T) {
	wm := newFakeWM()
	exp := wm.expiryAfter(time.Hour)
	f := newConnFixture(t, func(cfg *ConnectorConfig) { cfg.WallMono = wm })
	f.dial.script(func(p ConnectParams) (*Attempt, error) {
		release := holdStateLock(t, f.dir)
		go func() {
			time.Sleep(150 * time.Millisecond)
			wm.set(time.UnixMilli(exp.WallMs).UTC(), wm.Mono())
			release()
		}()
		e := exp
		w := okWelcome()
		w.Policy.PreviewOnly = true
		return &Attempt{
			Pin: p.Pin, OpPub: p.Pin.Pub, TranscriptHash: randomHash(), Version: proto.Current, Expiry: &e,
			Ratchet:        p.Ratchet,
			RatchetChanged: false, PinChanged: false,
			Reply: Reply{Type: proto.TypeWelcome, Welcome: w}, Session: newFakeSession(),
		}, nil
	})
	f.run()
	eventually(t, func() bool { return f.conn.Status().LastError != "" })
	got := f.storedEnrollment()
	if got.WorkerID != "" || got.Policy.PreviewOnly {
		t.Fatalf("an expired welcome was committed: %+v", got)
	}
	if f.policy.HubPreviewOnly() {
		t.Fatal("an expired welcome left its restriction applied in memory")
	}
	if f.conn.Status().State == ConnConnected {
		t.Fatal("an expired welcome was served")
	}
}
