package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Gate B finding 18 (AND-35): the Managed packages panel of an Android
// Worker with a controller. A GET runs nothing; Power status, Show packages
// and Hide/Unhide on a listed package are one POST each (no confirmation,
// no tick); disable and enable are not offered; an unverified ok is not
// claimed; another person's Worker is not operated.
func TestWorkerPackagesPanel(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online = "android", true
	w.Features = append(w.Features, proto.FeatureAndroidControllerV1)
	w.Ops = append(w.Ops, ops.OpDevicePackages)
	bob := wBobInfo
	bob.OS, bob.Online, bob.Features, bob.Ops = "android", true, w.Features, w.Ops
	yes, no, pct := true, false, 81
	var last ops.DevicePackagesArgs
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}}).
		on(ops.OpDevicePackages, func(a map[string]any) (any, error) {
			last = ops.DevicePackagesArgs{Action: a["action"].(string)}
			if p, ok := a["package"].(string); ok {
				last.Package = p
			}
			r := ops.DevicePackagesResult{Action: last.Action, Package: last.Package, Outcome: ops.DevicePackagesOK, Verified: true}
			switch last.Action {
			case ops.DevicePackagesPower:
				r.Power = &ops.DevicePower{BatteryPercent: &pct, Charging: &yes, PowerSave: &no}
			case ops.DevicePackagesList:
				r.Packages = []ops.DevicePackage{{Package: "org.example.notepad", VersionName: "2.0", Hidden: &no, Enabled: &yes},
					{Package: "org.example.hidden", Hidden: &yes, State: "hidden"}}
			case ops.DevicePackagesHide:
				r.Effective = &ops.DevicePackage{Package: last.Package, Hidden: &yes, State: "hidden"}
			}
			return r, nil
		})
	connect(t, f)
	s, _ := listServer(t, d, d)

	body := get(t, s, "/w/w1/packages", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, `id="packages-section"`, "Managed packages", `data-control="packages-power"`, `data-control="packages-list"`,
		`hx-post="/w/w1/packages"`)
	if len(f.called(ops.OpDevicePackages)) != 0 {
		t.Fatal("a GET ran a package operation")
	}
	low := strings.ToLower(body)
	if strings.Contains(body, `type="checkbox"`) || strings.Contains(low, "hx-confirm") || strings.Contains(body, `value="disable"`) ||
		strings.Contains(body, `value="enable"`) {
		t.Fatalf("the panel gates or offers unsupported actions: %s", body)
	}

	body = post(t, s, "/w/w1/packages", "alice:user", url.Values{"action": {"power"}}).Body.String()
	mustHave(t, body, "81%", "charging", "Battery saver", "Done: power.")
	body = post(t, s, "/w/w1/packages", "alice:user", url.Values{"action": {"list"}}).Body.String()
	mustHave(t, body, "org.example.notepad", "2.0", `name="pick" value="hide:org.example.notepad"`, `name="pick" value="unhide:org.example.hidden"`)
	if strings.Contains(strings.ToLower(body), "hx-confirm") {
		t.Fatal("a confirmation dialog")
	}
	body = post(t, s, "/w/w1/packages", "alice:user", url.Values{"pick": {"hide:org.example.notepad"}}).Body.String()
	mustHave(t, body, "Done: hide org.example.notepad.")
	if last.Action != ops.DevicePackagesHide || last.Package != "org.example.notepad" {
		t.Fatalf("hide sent %+v", last)
	}
	calls := f.called(ops.OpDevicePackages)
	if len(calls) != 3 || calls[2].Args["worker_id"] != w.ID {
		t.Fatalf("calls = %+v", calls)
	}
	// Unsupported or malformed operations are not sent.
	for _, v := range []url.Values{{"action": {"disable"}, "package": {"org.example.notepad"}}, {"pick": {"hide:not a package"}}} {
		mustHave(t, post(t, s, "/w/w1/packages", "alice:user", v).Body.String(), "Choose an operation")
	}
	// An ok the controller did not sign is not claimed.
	f.on(ops.OpDevicePackages, func(map[string]any) (any, error) {
		return ops.DevicePackagesResult{Action: "hide", Package: "org.example.notepad", Outcome: ops.DevicePackagesOK}, nil
	})
	mustHave(t, post(t, s, "/w/w1/packages", "alice:user", url.Values{"pick": {"hide:org.example.notepad"}}).Body.String(), "Not confirmed")
	n := len(f.called(ops.OpDevicePackages))
	// Bob's Worker: nothing is called and nothing is shown.
	post(t, s, "/w/w2/packages", "alice:user", url.Values{"action": {"list"}})
	if len(f.called(ops.OpDevicePackages)) != n {
		t.Fatal("device_packages was called for a person who may not operate the worker")
	}
	if b := get(t, s, "/w/w2/packages", "X-Test-Session", "alice:user").Body.String(); strings.TrimSpace(b) != "" {
		t.Fatalf("bob's worker shows the panel: %q", b)
	}
	// A Worker without the controller relay: no panel.
	w.Features = nil
	f.reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, bob}})
	if b := get(t, s, "/w/w1/packages", "X-Test-Session", "alice:user").Body.String(); strings.TrimSpace(b) != "" {
		t.Fatalf("a worker without a controller shows the panel: %q", b)
	}
}
