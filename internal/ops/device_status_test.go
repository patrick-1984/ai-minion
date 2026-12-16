package ops

import (
	"encoding/json"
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
	if r := by["Install new apps"]; !r.Blocked || r.Layer != "Android" || r.Reason != "source_permission_denied" || r.Since == "" || r.NextAction != "Allow installs" {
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
