package ops

import (
	"encoding/json"
	"strings"
	"testing"
)

// C2: each blocked capability carries its layer, reason, time and next
// action; what the document does not report is unknown, never "fine".
func TestDeviceRows(t *testing.T) {
	doc := `{"schema":1,
	 "service":{"wanted":true,"running":false,"last_stop_source":"system","next_start":"network available"},
	 "pause":{"mode":"work","revision":3},
	 "power":{"exempt":false,"charging":true,"background_restricted":true},
	 "notifications":{"permission":false},
	 "install":{"source_permission":false,"capabilities":{
	   "new_app":{"state":"blocked","reason":"source_permission_denied","layer":"Android","at":"2026-12-01T10:00:00Z","next_action":"Allow installs"},
	   "self_update":{"state":"ready"}}},
	 "package":{"installer":"com.example.store","target_sdk":35,"version_code":3501},
	 "dial_override":{"active":true,"last_error":"lookup failed"},
	 "os":{"api":36,"build":"16"}}`
	rows := DeviceRows(json.RawMessage(doc))
	by := map[string]DeviceStateRow{}
	for _, r := range rows {
		by[r.Name] = r
	}
	if r := by["Worker service"]; !r.Blocked || r.Layer != "Android" || r.Reason != "system" || r.NextAction == "" {
		t.Errorf("service = %+v", r)
	}
	if r := by["Pause"]; !r.Blocked || r.NextAction != "Resume work" {
		t.Errorf("pause = %+v", r)
	}
	if r := by["Battery use"]; !r.Blocked || r.Layer != "Android battery optimization" {
		t.Errorf("battery = %+v", r)
	}
	if r := by["Background use"]; !r.Blocked {
		t.Errorf("background = %+v", r)
	}
	if r := by["Notifications"]; !r.Blocked || r.Layer != "Android permission" {
		t.Errorf("notifications = %+v", r)
	}
	if r := by["Install new apps"]; !r.Blocked || r.Layer != "Android" || r.Reason != "source_permission_denied" || r.Since == "" || !strings.HasPrefix(r.NextAction, "Allow installs; or Make hands-off") {
		t.Errorf("new app = %+v", r)
	}
	if r := by["Update Minion"]; r.Blocked || r.State != "ready" {
		t.Errorf("self update = %+v", r)
	}
	if r := by["Update installed apps"]; r.State != "unknown (not reported)" {
		t.Errorf("unreported capability = %+v", r)
	}
	if r := by["Hub address override"]; r.State != "active" || r.Reason != "lookup failed" {
		t.Errorf("override = %+v", r)
	}
	if r := by["Package"]; r.State == "" {
		t.Errorf("package = %+v", r)
	}
	// An old build that reports nothing: the main rows are unknown.
	for _, r := range DeviceRows(json.RawMessage(`{"schema":1}`)) {
		if r.Blocked || r.State != "unknown (not reported)" {
			t.Errorf("empty document row = %+v", r)
		}
	}
	if DeviceRows(json.RawMessage(`[1]`)) != nil || DeviceRows(nil) != nil {
		t.Error("an invalid document gives rows")
	}
}

// AND-10: the read-only diagnostics and the diagnostics status need operate
// or manage on the Worker: a viewer (read) or a delegated terminal (message)
// has neither.
func TestDiagOpsNeedOwnerOrAdmin(t *testing.T) {
	for _, name := range []string{OpWorkerLogs, OpWorkerDiagStatus} {
		op, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s is not in the catalog", name)
		}
		if !op.Actions.Permits(ActionOperate) || !op.Actions.Permits(ActionManage) || op.Actions.Permits(ActionRead) || op.Actions.Permits(ActionMessage, ActionRead) {
			t.Errorf("%s actions = %v", name, op.Actions)
		}
	}
}

// AND-18: the capability states the Android app publishes: silent and
// conditional are no block; Android asking on the device and blocked carry
// their layer, reason, time and next action.
func TestDeviceRowsAndroidCapabilityStates(t *testing.T) {
	doc := `{"schema":1,"install":{"source_permission":true,"capabilities":{
	  "new_app":{"state":"needs_user_action","reason":"first_install_needs_confirmation","layer":"android","at":"2026-12-16T10:00:00Z","next_action":"confirm the install on the device"},
	  "existing_app":{"state":"conditional","reason":"silent_for_apps_minion_installed","layer":"android","at":"2026-12-16T10:00:00Z"},
	  "self_update":{"state":"blocked","reason":"updates_off","layer":"device_setting","at":"2026-12-16T10:00:00Z","next_action":"turn Updates on"}}}}`
	by := map[string]DeviceStateRow{}
	for _, r := range DeviceRows(json.RawMessage(doc)) {
		by[r.Name] = r
	}
	if r := by["Install new apps"]; !r.Blocked || r.Layer != "android" || r.NextAction == "" || r.Since == "" {
		t.Errorf("new app = %+v", r)
	}
	if r := by["Update installed apps"]; r.Blocked || r.State != "conditional" {
		t.Errorf("existing app = %+v", r)
	}
	if r := by["Update Minion"]; !r.Blocked || r.Reason != "updates_off" || r.Layer != "device_setting" {
		t.Errorf("self update = %+v", r)
	}
}

// AND-11: the controller's state is a row of its own: absent is no block,
// ready is ready, any other state is blocked by the controller with its
// reason and next action.
func TestDeviceRowsController(t *testing.T) {
	find := func(raw string) DeviceStateRow {
		for _, r := range DeviceRows(json.RawMessage(raw)) {
			if r.Name == "Device controller" {
				return r
			}
		}
		return DeviceStateRow{}
	}
	if r := find(`{"controller":{"state":"absent"}}`); r.Blocked || r.State != "not set up" || !strings.Contains(r.NextAction, "Make hands-off") {
		t.Fatalf("absent = %+v", r)
	}
	if r := find(`{"controller":{"state":"ready","device_owner":true}}`); r.Blocked || r.State != "ready (device owner)" {
		t.Fatalf("ready = %+v", r)
	}
	r := find(`{"controller":{"state":"unenrolled","reason":"the Hub has not confirmed the controller yet","next_action":"Nothing"}}`)
	if !r.Blocked || r.Layer != "Minion controller" || r.State != "unenrolled" || r.NextAction != "Nothing" {
		t.Fatalf("unenrolled = %+v", r)
	}
	if r := find(`{}`); r.Name != "" {
		t.Fatalf("no controller block gave %+v", r)
	}
}

// Gate B finding 17: with the controller ready on the device and enrolled
// at the Hub, installing and updating apps is ready through it; the
// ordinary install permission stays visible but blocks nothing. Without the
// Hub's enrollment (or with the controller not ready) the ordinary rows
// stay as they are.
func TestDeviceRowsManagedInstallCapabilities(t *testing.T) {
	doc := `{"schema":1,"controller":{"state":"ready","device_owner":true},"install":{"source_permission":false,"capabilities":{
	  "new_app":{"state":"needs_user_action","reason":"source_permission_denied","layer":"android","next_action":"allow installing unknown apps"},
	  "existing_app":{"state":"needs_user_action","reason":"source_permission_denied","layer":"android"},
	  "self_update":{"state":"blocked","reason":"updates_off","layer":"device_setting"}}}}`
	rows := func(raw string, enrolled bool) map[string]DeviceStateRow {
		by := map[string]DeviceStateRow{}
		for _, r := range DeviceRowsManaged(json.RawMessage(raw), enrolled) {
			by[r.Name] = r
		}
		return by
	}
	by := rows(doc, true)
	for _, n := range []string{"Install new apps", "Update installed apps"} {
		if r := by[n]; r.Blocked || !strings.HasPrefix(r.State, "ready") {
			t.Errorf("%s = %+v", n, r)
		}
	}
	if r := by["Install permission"]; r.Blocked || r.Reason != "source_permission_denied" || !strings.Contains(r.State, "ordinary installs") {
		t.Errorf("source permission = %+v", r)
	}
	if r := by["Update Minion"]; !r.Blocked || r.Reason != "updates_off" {
		t.Errorf("self update = %+v", r)
	}
	if by := rows(doc, false); !by["Install new apps"].Blocked || !by["Install permission"].Blocked {
		t.Errorf("not enrolled at the Hub = %+v", by)
	}
	if r := rows(strings.Replace(doc, `"state":"ready"`, `"state":"unenrolled"`, 1), true)["Install new apps"]; !r.Blocked {
		t.Errorf("controller not ready: new app = %+v", r)
	}
}

// Items 2 and 6 (DESIGN-15): the installer of record and the update owner
// are always shown with what they mean for the next Minion update, and the
// app's Set up this device list is shown read-only.
func TestDeviceRowsInstallerAndSetup(t *testing.T) {
	rows := func(raw string) map[string]DeviceStateRow {
		by := map[string]DeviceStateRow{}
		for _, r := range DeviceRows(json.RawMessage(raw)) {
			by[r.Name] = r
		}
		return by
	}
	by := rows(`{"package":{"installer":"com.google.android.packageinstaller"}}`)
	if r := by["Installer of record"]; !strings.HasPrefix(r.State, "com.google.android.packageinstaller; update owner: none (Android asks") {
		t.Fatalf("other installer = %+v", r)
	}
	by = rows(`{"package":{"installer":"cc.nasz.minion"}}`)
	if r := by["Installer of record"]; !strings.Contains(r.State, "later Minion updates are silent") {
		t.Fatalf("own installer = %+v", r)
	}
	by = rows(`{"package":{}}`)
	if r := by["Installer of record"]; r.State != "unknown; update owner: none" {
		t.Fatalf("unknown installer = %+v", r)
	}
	by = rows(`{"setup":{"rows":[{"id":"battery","title":"Battery unrestricted","state":"done"},` +
		`{"id":"autostart","title":"Autostart","state":"done","marked":true},{"id":"recents","title":"Lock in Recents","state":"not_available"},` +
		`{"id":"notifications","title":"Notifications","state":"needed"},{"id":"x","title":"Other","state":"unknown"}]}}`)
	want := map[string]string{"Setup: Battery unrestricted": "done", "Setup: Autostart": "done (marked on the device)",
		"Setup: Lock in Recents": "not on this device (marked on the device)", "Setup: Notifications": "needed",
		"Setup: Other": "unknown (Android does not report it)"}
	for name, state := range want {
		if by[name].State != state {
			t.Errorf("%s = %+v", name, by[name])
		}
	}
	if !by["Setup: Notifications"].Blocked {
		t.Error("a needed step is not shown as blocking")
	}
}
