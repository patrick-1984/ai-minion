package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// heldValue is a result whose content may only leave through the reply
// boundary's final check (the desktop broker's held reads).
type heldValue struct {
	text     string
	refuse   bool
	held     *int
	released *int
	inside   *bool
}

func (h heldValue) MarshalJSON() ([]byte, error) {
	if *h.held > *h.released {
		*h.inside = true
	}
	return json.Marshal(pingResult{Echo: h.text})
}

func (h heldValue) HoldReply() (func(), error) {
	if h.refuse {
		return nil, NewError(proto.CodeForbidden, "This desktop is not shared with this caller.")
	}
	*h.held++
	return func() { *h.released++ }, nil
}

// Round 2, finding 1 (HTTP): content admitted under a withdrawn grant is
// dropped at the reply boundary, and a current one is written under its hold.
func TestDispatcherReleasesHeldContentOnlyUnderItsHold(t *testing.T) {
	for _, refuse := range []bool{true, false} {
		r := newRig(t)
		held, released, inside := 0, 0, false
		mustHandle(t, r.reg, opPing, func(_ context.Context, _ *Call) (any, error) {
			return heldValue{text: "captured-pixels", refuse: refuse, held: &held, released: &released, inside: &inside}, nil
		})
		w := r.do("POST", "/api/v1/ops/"+opPing, `{"message":"x"}`)
		switch {
		case refuse && (w.Code == 200 || strings.Contains(w.Body.String(), "captured-pixels")):
			t.Fatalf("withdrawn content reached the reply: %d %s", w.Code, w.Body.String())
		case !refuse && (w.Code != 200 || !strings.Contains(w.Body.String(), "captured-pixels") || held != 1 || released != 1 || !inside):
			t.Fatalf("current content: %d %s held=%d released=%d", w.Code, w.Body.String(), held, released)
		}
	}
}
