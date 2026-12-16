package web

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/version"
)

type fakeProvisioner struct {
	calls []workers.InvitationCaller
	hub   string
	err   error
}

func (f *fakeProvisioner) Provision(_ context.Context, c workers.InvitationCaller, hub string) (workers.ControllerProvisioning, error) {
	f.calls, f.hub = append(f.calls, c), hub
	if f.err != nil {
		return workers.ControllerProvisioning{}, f.err
	}
	return workers.ControllerProvisioning{QRText: `{"android.app.extra.PROVISIONING_DEVICE_ADMIN_COMPONENT_NAME":"cc.nasz.minion.controller/.AdminReceiver"}`,
		BindingID: "b-1", ExpiresAt: onbNow.Add(24 * time.Hour), PairingID: "ABCD",
		Sources: version.AndroidSources{Tag: "v0.36.0", ControllerSHA256: strings.Repeat("c", 64), WorkerSHA256: strings.Repeat("a", 64)}}, nil
}

// Plan item 2: an administrator makes the provisioning QR code of a
// dedicated Android device with one action on Add worker (no tick, no second
// question); others do not see the panel and cannot post it.
func TestAddWorkerDedicatedAndroid(t *testing.T) {
	withCodes(t)
	connect(t, newFakeOps())
	p := &fakeProvisioner{}
	t.Cleanup(SetControllerProvisioner(p))

	user := mainOf(t, onbGet(t, onbUser(t), pathAddWorker).Body.String())
	mustNotHave(t, user, "data-dedicated-android")
	admin := mainOf(t, onbGet(t, onbAdmin(t), pathAddWorker).Body.String())
	mustHave(t, admin, "data-dedicated-android", `hx-post="/workers/add/dedicated-android"`, "Make the provisioning QR code")
	if strings.Contains(sectionOf(admin, "data-dedicated-android"), `type="checkbox"`) {
		t.Fatal("the dedicated device panel has a checkbox")
	}

	rec := onbPost(t, onbUser(t), pathAddWorkerDedicated, url.Values{})
	if !strings.Contains(rec.Body.String(), "only an administrator") || len(p.calls) != 0 {
		t.Fatalf("user post = %d %s", rec.Code, rec.Body)
	}
	rec = onbPost(t, onbAdmin(t), pathAddWorkerDedicated, url.Values{})
	if rec.Code != 200 || len(p.calls) != 1 || p.hub != codeHub {
		t.Fatalf("admin post = %d %s (%d calls, hub %q)", rec.Code, rec.Body, len(p.calls), p.hub)
	}
	mustHave(t, rec.Body.String(), "data-dedicated-created", "<svg", "release v0.36.0", strings.Repeat("c", 64), "invitation ABCD",
		"cc.nasz.minion.controller/.AdminReceiver")

	p.err = errors.New("release v0.36.0 has no signed minion-android-controller-0.36.0.apk")
	rec = onbPost(t, onbAdmin(t), pathAddWorkerDedicated, url.Values{})
	mustHave(t, rec.Body.String(), "No provisioning code was made", "has no signed minion-android-controller-0.36.0.apk")
}

// sectionOf returns the part of html from the element marked with attr to
// the end of its section.
func sectionOf(html, attr string) string {
	i := strings.Index(html, attr)
	if i < 0 {
		return ""
	}
	j := strings.Index(html[i:], "</section>")
	if j < 0 {
		return html[i:]
	}
	return html[i : i+j]
}
