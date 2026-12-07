//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid/hubidtest"
	"github.com/patrick-1984/ai-minion/internal/identity"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// v0.11.0 trust ceremony, end to end: the real Hub, the production connect
// dialer and connector, the Worker state on disk. The cases that paired with a
// pairing code went with it (epic E6).

func hubFP(t *testing.T, h *connHub) identity.Fingerprint {
	t.Helper()
	f, err := identity.FingerprintOf(h.service().Identity().Public())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func matcher(t *testing.T, in string) identity.FingerprintMatcher {
	t.Helper()
	m, err := identity.ParseFingerprintInput(in)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// 3. The Hub identity changes after pairing: box M5 once, no connection, the
// pin is unchanged, and the Worker reconnects when the first Hub is back.
func TestHubIdentitySwapAfterPairing(t *testing.T) {
	h := newConnHub(t)
	w := newPersistentWorker(t, h)
	row := h.enrol(w.key.Public(), "pi")
	pin := h.pin()
	impostor := newConnHub(t)
	impostor.enrol(w.key.Public(), "pi")

	h.mu.Lock()
	addr := h.addr
	h.mu.Unlock()
	h.stop()
	impostor.stop()
	impostor.start(addr)

	var out syncLog
	conn, err := wagent.NewConnector(wagent.ConnectorConfig{
		HubURL: h.url(), Name: "pi", Ops: func() []string { return []string{"sessions_list"} },
		Key: w.enr.LoadKey, Enrollment: w.enr, Policy: wagent.NewPolicy(w.st), Dialer: wagent.NewHubDialer(),
		Backoff: fastBackoff(), IdlePoll: 20 * time.Millisecond, Out: &out,
		Logger: slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); conn.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	eventually(t, "the identity alarm", func() bool { return conn.Status().Alarm == wagent.AlarmHubIdentityChanged })
	eventually(t, "a few more refused attempts", func() bool {
		return strings.Count(w.logs.String(), "cannot connect to the hub") >= 1 && conn.Status().Attempts >= 3
	})
	if n := strings.Count(out.String(), "HUB IDENTITY CHANGED - NOT CONNECTING"); n != 1 {
		t.Fatalf("box M5 shown %d times:\n%s", n, out.String())
	}
	if enr, _, _ := w.enr.Load(context.Background()); !bytes.Equal(enr.Pin.Pub, pin.Pub) {
		t.Fatal("the pin changed")
	}

	impostor.stop()
	h.start(addr)
	eventually(t, "the Worker to reconnect to its Hub", func() bool { return h.service().Registry().IsOnline(row.ID) })
	eventually(t, "the alarm to clear", func() bool { return conn.Status().Alarm == "" })
}

// 4. Rotation: a Worker checked with the fingerprint follows rotate-master and
// keeps the check; a start with the old setting warns and connects; a start
// with the new setting is silent and moves the anchor.
func TestCheckedWorkerFollowsARotation(t *testing.T) {
	h := newConnHub(t)
	w := newPersistentWorker(t, h)
	row := h.enrol(w.key.Public(), "pi")
	ctx := context.Background()
	oldFP := hubFP(t, h)
	log := slog.New(slog.NewTextHandler(w.logs, nil))
	if err := wagent.CheckEnrolledHub(ctx, w.enr, matcher(t, oldFP.Words()), io.Discard, log); err != nil {
		t.Fatal(err)
	}

	actor := hubid.Actor{ID: "admin-1", Channel: hubid.ChannelUI}
	const pass2 = "second passphrase for the Hub"
	if _, err := h.id.RotateMaster(ctx, actor, hubidtest.Passphrase, pass2, pass2, hubid.IssueOptions{}); err != nil {
		t.Fatal(err)
	}
	newFP := hubFP(t, h)
	w.start()
	eventually(t, "the Worker to follow the rotation", func() bool {
		enr, ok, _ := w.enr.Load(ctx)
		return ok && enr.Pin.Seq == 1 && h.service().Registry().IsOnline(row.ID)
	})
	w.stop()
	enr, _, _ := w.enr.Load(ctx)
	if enr.Check() != wstore.HubCheckFingerprint || enr.HubCheckAnchor != string(oldFP) {
		t.Fatalf("after the rotation: %+v", enr)
	}

	var box bytes.Buffer
	if err := wagent.CheckEnrolledHub(ctx, w.enr, matcher(t, string(oldFP)), &box, log); err != nil {
		t.Fatal(err)
	}
	if enr, _, _ = w.enr.Load(ctx); enr.Check() != wstore.HubCheckFingerprint || box.Len() != 0 ||
		!strings.Contains(w.logs.String(), "Update the setting to "+string(newFP)) {
		t.Fatalf("old setting: %+v\n%s", enr, w.logs.String())
	}
	w.start()
	eventually(t, "the Worker to connect with the old setting", func() bool { return h.service().Registry().IsOnline(row.ID) })
	w.stop()

	if err := wagent.CheckEnrolledHub(ctx, w.enr, matcher(t, newFP.Words()), &box, log); err != nil {
		t.Fatal(err)
	}
	if enr, _, _ = w.enr.Load(ctx); enr.Check() != wstore.HubCheckFingerprint || enr.HubCheckAnchor != string(newFP) || box.Len() != 0 {
		t.Fatalf("new setting: %+v", enr)
	}
}
