package transport

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestRetirementPairCodeModeIsRefused (epic E6, item T3): pair_code, the mode
// of the retired pairing code, is no handshake mode any more. A Worker cannot
// be configured with it, and the Hub refuses the hello of an older Worker that
// still runs "minion worker pair" before it sends anything: that Worker fails
// at the first frame, and the Hub claims no code and admits nothing.
func TestRetirementPairCodeModeIsRefused(t *testing.T) {
	const retired = Mode("pair_code")
	if retired.Valid() {
		t.Fatal("pair_code is still a valid mode")
	}

	t.Run("worker", func(t *testing.T) {
		a, b := net.Pipe()
		defer b.Close()
		if _, err := WorkerHandshake(a, WorkerConfig{Key: mustKey(t), Mode: retired, InvitationCode: identity.NewPairingCode()}); !errors.Is(err, ErrConfig) {
			t.Fatalf("worker error %v, want ErrConfig", err)
		}
	})

	t.Run("hub", func(t *testing.T) {
		k := mustKey(t)
		hello := map[string]any{
			"type": "hello", "proto_min": proto.Current.String(), "proto_max": proto.Current.String(), "ops": []string{},
			"worker_pub": identity.B64(k.Public()), "eph_w": identity.B64(make([]byte, 32)),
			"nonce": identity.B64(make([]byte, NonceSize)), "mode": string(retired), "name": "old-worker",
			"pairing_id": identity.NewPairingCode().PairingID(), "features": []string{"pair.admit"},
		}
		a, b := net.Pipe()
		hub := &recConn{Conn: a}
		read := make(chan error, 1)
		go func() {
			_ = proto.WriteFrame(b, proto.HandshakeFrameLimit, hello)
			// The older Worker waits for the Hub hello and meets the end of
			// the connection instead.
			_, err := proto.ReadFrame(b, proto.HandshakeFrameLimit)
			read <- err
		}()
		hc := newHub(t).cfg()
		hc.Timeout = 2 * time.Second
		admitted, claimed := false, false
		hc.Admit = func(WorkerHello) error { admitted = true; return nil }
		hc.EnrollCode = func(WorkerHello) ([]byte, error) { claimed = true; return nil, nil }
		if _, err := HubHandshake(hub, hc); !errors.Is(err, ErrProtocol) {
			t.Fatalf("hub error %v, want the unknown mode refused", err)
		}
		if err := <-read; !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("the older Worker read %v, want the end of the connection before any Hub frame", err)
		}
		if got := hub.written(); len(got) != 0 {
			t.Errorf("the Hub sent %d bytes to a pair_code hello", len(got))
		}
		if admitted || claimed {
			t.Errorf("admitted %v, code claimed %v for a pair_code hello", admitted, claimed)
		}
		_ = b.Close()
	})
}
