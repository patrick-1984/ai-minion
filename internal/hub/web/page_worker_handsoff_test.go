package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// DESIGN-15 item 1: the Hands-off panel of an Android Worker that offers
// device_handsoff. A GET calls nothing; Make hands-off is one POST (no
// confirmation, no tick) whose result says what reached the device; another
// person's Worker is not operated; the page never mentions a reset.
func TestWorkerHandsoffPanel(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online = "android", true
	w.Features = append(w.Features, proto.FeatureAndroidControllerV1)
	w.Ops = append(w.Ops, ops.OpDeviceHandsoff)
	bob := wBobInfo
	bob.OS, bob.Online, bob.Features, bob.Ops = "android", true, w.Features, w.Ops
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}}).
		reply(ops.OpDeviceHandsoff, ops.DeviceHandsoffResult{Delivery: ops.HandsoffNotified,
			Message: "The device shows a notification: tapping it opens Make this device hands-off."})
	connect(t, f)
	s, _ := listServer(t, d, d)

	body := get(t, s, "/w/w1/handsoff", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, `id="handsoff-section"`, `data-control="handsoff"`, `hx-post="/w/w1/handsoff"`, "Only the taps Android requires")
	if strings.Contains(strings.ToLower(body), "reset") {
		t.Fatal("the Hands-off panel mentions a reset")
	}
	if len(f.called(ops.OpDeviceHandsoff)) != 0 {
		t.Fatal("a GET asked the device")
	}
	rec := post(t, s, "/w/w1/handsoff", "alice:user", url.Values{})
	mustHave(t, rec.Body.String(), "tapping it opens Make this device hands-off")
	if calls := f.called(ops.OpDeviceHandsoff); len(calls) != 1 || calls[0].Args["worker_id"] != w.ID {
		t.Fatalf("calls = %+v", calls)
	}
	post(t, s, "/w/w2/handsoff", "alice:user", url.Values{})
	if len(f.called(ops.OpDeviceHandsoff)) != 1 {
		t.Fatal("device_handsoff was called for a person who may not operate the worker")
	}
	// A Worker without the op: no panel.
	w.Ops = nil
	f.reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}})
	if body := get(t, s, "/w/w1/handsoff", "X-Test-Session", "alice:user").Body.String(); strings.TrimSpace(body) != "" {
		t.Fatalf("a worker without device_handsoff shows the panel: %q", body)
	}
}
