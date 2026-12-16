//go:build unix

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func waitHandsoffCode(t *testing.T, f *appFixture, id string) handsoffCode {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.a.tick(context.Background())
		var c handsoffCode
		if readSmallJSON(filepath.Join(f.a.ctlDir(), handsoffCodeFile), &c) && c.RequestID == id {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatal("no answer to the hands-off request")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Make this device hands-off, Worker side (DESIGN-15 item 1): the app's
// request reaches the Hub once per request id; the one-time code, the Hub
// root and the controller APK (downloaded, digest checked) come back; a
// digest that does not match leaves no APK; an older Hub is reported as
// such, before anything changes on the device.
func TestHandsoffCodeRelay(t *testing.T) {
	apk := []byte("PK\x03\x04 controller")
	sum := sha256.Sum256(apk)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(apk) }))
	defer srv.Close()
	handsoffTransport = srv.Client().Transport
	t.Cleanup(func() { handsoffTransport = nil })

	f := newAppFixture(t)
	digest := hex.EncodeToString(sum[:])
	f.hub.set(func(h *fakeAppHub) {
		h.controller = true
		h.decide = func(a proto.AppJobArgs) proto.AppJobAnswer {
			return proto.AppJobAnswer{Allowed: true, Handsoff: &proto.ControllerHandsoff{Binding: "code-1", HubRoot: make([]byte, 32),
				ControllerURL: srv.URL + "/c.apk", ControllerSHA256: digest, ControllerTag: "v9.9.9", ExpiresAtMS: 42}}
		}
	})
	if err := writeJSONFile(f.a.ctlDir(), handsoffRequestFile, handsoffRequest{Schema: 1, ID: "req-00001"}); err != nil {
		t.Fatal(err)
	}
	c := waitHandsoffCode(t, f, "req-00001")
	if c.Result != "ok" || c.Binding != "code-1" || len(c.HubRoot) != 32 || c.APK != handsoffAPKFile || c.APKError != "" || c.ControllerTag != "v9.9.9" {
		t.Fatalf("answer = %+v", c)
	}
	if b, err := os.ReadFile(filepath.Join(f.a.ctlDir(), handsoffAPKFile)); err != nil || string(b) != string(apk) {
		t.Fatalf("apk = %q, %v", b, err)
	}
	for range 5 {
		f.a.tick(context.Background())
	}
	f.hub.mu.Lock()
	n := f.hub.handsoffs
	f.hub.mu.Unlock()
	if n != 1 {
		t.Fatalf("asked the Hub %d times for one request", n)
	}

	// Another digest: no APK, the reason says why.
	_ = os.Remove(filepath.Join(f.a.ctlDir(), handsoffAPKFile))
	f.hub.set(func(h *fakeAppHub) {
		h.decide = func(a proto.AppJobArgs) proto.AppJobAnswer {
			return proto.AppJobAnswer{Allowed: true, Handsoff: &proto.ControllerHandsoff{Binding: "code-2", HubRoot: make([]byte, 32),
				ControllerURL: srv.URL + "/c.apk", ControllerSHA256: digest[:63] + "0"}}
		}
	})
	_ = writeJSONFile(f.a.ctlDir(), handsoffRequestFile, handsoffRequest{Schema: 1, ID: "req-00002"})
	c = waitHandsoffCode(t, f, "req-00002")
	if c.Result != "ok" || c.APK != "" || c.APKError == "" {
		t.Fatalf("wrong digest: %+v", c)
	}
	if _, err := os.Stat(filepath.Join(f.a.ctlDir(), handsoffAPKFile)); err == nil {
		t.Fatal("an APK with another digest was kept")
	}

	// An older Hub (unknown kind).
	f.hub.set(func(h *fakeAppHub) { h.decide = nil; h.controller = false })
	_ = writeJSONFile(f.a.ctlDir(), handsoffRequestFile, handsoffRequest{Schema: 1, ID: "req-00003"})
	c = waitHandsoffCode(t, f, "req-00003")
	if c.Result != "unsupported" || c.Binding != "" {
		t.Fatalf("older Hub: %+v", c)
	}
}

// device_handsoff answers what the app reported, or "requested" when it did
// not answer in time; never that the screen appeared without the app saying
// so.
func TestDeviceHandsoffDelivery(t *testing.T) {
	f := newAppFixture(t)
	f.a.wait = 300 * time.Millisecond
	call := func() ops.DeviceHandsoffResult {
		t.Helper()
		out, err := f.a.handleDeviceHandsoff(context.Background(), Request{Op: ops.OpDeviceHandsoff, Actions: []ops.Action{ops.ActionAppInstall}, Args: []byte(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		return out.(ops.DeviceHandsoffResult)
	}
	if r := call(); r.Delivery != ops.HandsoffRequested {
		t.Fatalf("no app: %+v", r)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			var o handsoffOpen
			if readSmallJSON(filepath.Join(f.a.ctlDir(), handsoffOpenFile), &o) {
				_ = writeJSONFile(f.a.ctlDir(), handsoffOpenAckFile, handsoffOpen{Schema: 1, ID: o.ID, Delivery: ops.HandsoffNotified})
			}
		}
	}()
	f.a.wait = 3 * time.Second
	if r := call(); r.Delivery != ops.HandsoffNotified || r.Message == "" {
		t.Fatalf("notified: %+v", r)
	}
}
