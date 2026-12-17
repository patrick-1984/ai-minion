package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestRDPPasswordReleaseIsBoundToOneOpen(t *testing.T) {
	id := ops.NewUUIDv7()
	const testSecret = "unique-synthetic-password"
	var calls int
	ask := func() (string, error) { calls++; return testSecret, nil }
	q := request{Type: "open", ID: 7, DesktopID: id, Open: &rdpclient.Config{Password: testSecret, PasswordPrompt: ask}}
	b, err := json.Marshal(q)
	if err != nil || bytes.Contains(b, []byte(testSecret)) || calls != 0 {
		t.Fatal("password included with first frame")
	}
	for _, mode := range []string{"late", "wrong_id", "inspect", "cancelled", "denied", "active"} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		p := &Process{ctx: ctx, id: id, send: make(chan outbound, 1), pending: map[uint64]chan reply{7: make(chan reply, 1)}, login: &credentialRequest{ctx: ctx, id: 7, ask: ask}}
		switch mode {
		case "late":
			delete(p.pending, 7)
		case "wrong_id":
			p.login.id = 6
		case "inspect":
			p.id = ""
		case "cancelled":
			cancel()
		case "denied":
			p.login.ask = func() (string, error) { return "", errors.New("withdrawn") }
		}
		if sent := p.supplyCredentials(7); sent != (mode == "active") || p.supplyCredentials(7) {
			t.Errorf("invalid release for %s", mode)
		}
		if mode == "active" {
			o := <-p.send
			data, err := proto.ReadFrame(bytes.NewReader(o.wire), proto.StreamFrameLimit)
			var r request
			if err != nil || json.Unmarshal(data, &r) != nil || r.Type != "credentials" || r.ID != 7 || r.Secret != testSecret || r.DesktopID != id {
				t.Fatal("wrong credential frame")
			}
		}
		if len(p.send) != 0 {
			t.Errorf("unexpected send for %s", mode)
		}
		cancel()
	}
	if calls != 1 {
		t.Fatal("incorrect number of credential prompts")
	}
}

func TestRDPChildIsStrictAndSilent(t *testing.T) {
	id := ops.NewUUIDv7()
	for _, q := range []request{
		{Type: "credentials", DesktopID: id, Secret: "metadata-marker", ID: 1, Expires: time.Now().Add(time.Second).UnixMilli()},
		{Type: "open", Open: &rdpclient.Config{Username: "metadata-marker"}, ID: 1},
		{Type: "inspect", Address: "invalid//metadata-marker", ID: 1},
	} {
		var in, out bytes.Buffer
		if err := proto.WriteFrame(&in, proto.StreamFrameLimit, q); err != nil {
			t.Fatal(err)
		}
		ServeChild(t.Context(), &in, &out)
		if strings.Contains(out.String(), "metadata-marker") {
			t.Fatal("reflected input in child error")
		}
	}
}

func TestRDPChildRevisionMonotonicAcrossConcurrentObservations(t *testing.T) {
	id := ops.NewUUIDv7()
	p := &Process{id: id, pending: map[uint64]chan reply{3: make(chan reply, 1)}}
	ch := p.pending[3]
	var buf bytes.Buffer
	for _, r := range []reply{
		{Info: &Info{Layout: 2, Revision: 3, Width: 600, Height: 400}},
		{Frame: &ops.RDPObserveResult{DesktopID: id, Layout: 2, Revision: 5}},
		{Info: &Info{Layout: 2, Revision: 4, Width: 600, Height: 400}},
		{Frame: &ops.RDPObserveResult{DesktopID: id, Layout: 1, Revision: 9, Image: "obsolete"}, ID: 3},
	} {
		r.Type = "rdp.result"
		if err := proto.WriteFrame(&buf, proto.StreamFrameLimit, r); err != nil {
			t.Fatal(err)
		}
	}
	p.readLoop(&buf)
	if v := p.Info(); v.Revision != 5 || v.Layout != 2 {
		t.Fatalf("info moved backwards: %+v", v)
	}
	if r := <-ch; r.Err != "stale_layout" || r.Frame != nil {
		t.Fatal("released old pixels")
	}
}
