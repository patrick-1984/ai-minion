package workers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// heldRead is a desktop read whose content may only leave through the
// reply boundary's final check.
type heldRead struct {
	refuse         bool
	held, released *int
	encodedInHold  *bool
}

func (h heldRead) MarshalJSON() ([]byte, error) {
	if *h.held > *h.released {
		*h.encodedInHold = true
	}
	return json.Marshal(ops.RDPClipboardResult{Text: "captured clipboard marker"})
}

func (h heldRead) HoldReply() (func(), error) {
	if h.refuse {
		return nil, proto.NewError(proto.CodeForbidden, "This desktop is not shared with this caller.")
	}
	*h.held++
	return func() { *h.released++ }, nil
}

// Round 2, finding 1 (Worker calls): clipboard text admitted under a grant
// that was withdrawn before the reply is dropped at the call server's reply
// boundary; a current one is written while its hold is kept.
func TestDesktopReplyIsReleasedOnlyUnderItsHold(t *testing.T) {
	for _, refuse := range []bool{true, false} {
		r := newCallRig(t, nil)
		held, released, inside := 0, 0, false
		if err := r.cs.Handle(ops.OpRDPClipboardGet, func(context.Context, *CallContext, func(any) error) (any, error) {
			return heldRead{refuse: refuse, held: &held, released: &released, encodedInHold: &inside}, nil
		}); err != nil {
			t.Fatal(err)
		}
		args := &ops.RDPClipboardGetArgs{DesktopID: ops.NewUUIDv7()}
		typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, unsignedRequest(ops.OpRDPClipboardGet, args, "")))
		leaked := strings.Contains(string(body), "captured clipboard marker")
		switch {
		case refuse && (typ == proto.TypeOpResult || leaked):
			t.Fatalf("withdrawn content reached the Worker: %s", body)
		case !refuse && (typ != proto.TypeOpResult || !leaked || held != 1 || released != 1 || !inside):
			t.Fatalf("current content: %s held=%d released=%d inside=%t", body, held, released, inside)
		}
	}
}
