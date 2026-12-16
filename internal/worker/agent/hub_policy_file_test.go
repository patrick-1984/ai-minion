package agent

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Contract C1: the Worker keeps the Hub's Unattended value for the app in
// <state>/device/hub-policy.json, schema 1, rewritten only on a change.
func TestHubPolicyFileKeepsTheLastValue(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadHubPolicyFile(dir); ok {
		t.Fatal("a missing file reads as a value")
	}
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if w, err := WriteHubPolicyFile(dir, true, t0); err != nil || !w {
		t.Fatalf("first write = %v, %v", w, err)
	}
	raw, err := os.ReadFile(HubPolicyPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m["schema"] != float64(1) || m["unattended"] != true || m["updated_at"] != "2026-12-15T10:00:00.000Z" {
		t.Fatalf("file = %s (%v)", raw, err)
	}
	if fi, err := os.Stat(HubPolicyPath(dir)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", fi.Mode(), err)
	}
	// The same value again does not touch the file (updated_at stays).
	if w, err := WriteHubPolicyFile(dir, true, t0.Add(time.Hour)); err != nil || w {
		t.Fatalf("same value = %v, %v", w, err)
	}
	if d, ok := ReadHubPolicyFile(dir); !ok || d.UpdatedAt != "2026-12-15T10:00:00.000Z" {
		t.Errorf("after the same value: %+v", d)
	}
	// Removal is a change.
	if w, err := WriteHubPolicyFile(dir, false, t0.Add(2*time.Hour)); err != nil || !w {
		t.Fatalf("removal = %v, %v", w, err)
	}
	if d, ok := ReadHubPolicyFile(dir); !ok || d.Unattended || d.UpdatedAt != "2026-12-15T12:00:00.000Z" {
		t.Errorf("after removal: %+v", d)
	}
	entries, _ := os.ReadDir(dir + "/device")
	if len(entries) != 1 {
		t.Errorf("device folder holds %d entries, want only the file", len(entries))
	}
	if _, err := WriteHubPolicyFile("", true, t0); err == nil {
		t.Error("an empty state directory was accepted")
	}
}

// An older Hub omits the member: the welcome decodes as not unattended.
func TestHubWelcomeUnattendedMember(t *testing.T) {
	var w HubWelcome
	if err := json.Unmarshal([]byte(`{"type":"welcome","policy":{"preview_only":false,"unattended":true}}`), &w); err != nil || !w.Policy.Unattended {
		t.Fatalf("new Hub: %+v %v", w.Policy, err)
	}
	w = HubWelcome{}
	if err := json.Unmarshal([]byte(`{"type":"welcome","policy":{"preview_only":true}}`), &w); err != nil || w.Policy.Unattended || !w.Policy.PreviewOnly {
		t.Fatalf("old Hub: %+v %v", w.Policy, err)
	}
}
