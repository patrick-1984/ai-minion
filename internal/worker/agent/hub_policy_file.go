package agent

// The Hub policy file of the Android app (contract C1). The Hub states in its
// welcome whether an administrator made this Android Worker unattended; the
// Worker keeps the last value in <state>/device/hub-policy.json, which the
// app reads (its wake lock decision, a primary screen without Pause):
//
//	{"schema":1,"unattended":true,"updated_at":"2026-12-15T10:00:00.000Z"}
//
// updated_at is when the value last changed. The file is replaced atomically
// (temporary file and rename) and only when the value changes.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// HubPolicyFileName is the file name under <state>/device.
const HubPolicyFileName = "hub-policy.json"

// HubPolicyDoc is the content of hub-policy.json, schema 1.
type HubPolicyDoc struct {
	Schema     int    `json:"schema"`
	Unattended bool   `json:"unattended"`
	UpdatedAt  string `json:"updated_at"`
}

// HubPolicyPath is <stateDir>/device/hub-policy.json.
func HubPolicyPath(stateDir string) string {
	return filepath.Join(stateDir, "device", HubPolicyFileName)
}

// ReadHubPolicyFile reads hub-policy.json; ok is false when it is missing or
// unreadable (the app then treats the Worker as not unattended).
func ReadHubPolicyFile(stateDir string) (HubPolicyDoc, bool) {
	b, err := os.ReadFile(HubPolicyPath(stateDir))
	if err != nil {
		return HubPolicyDoc{}, false
	}
	var d HubPolicyDoc
	if json.Unmarshal(b, &d) != nil || d.Schema != 1 {
		return HubPolicyDoc{}, false
	}
	return d, true
}

// WriteHubPolicyFile stores the Hub's Unattended value for the app. It
// writes nothing when the file already holds the same value; written reports
// whether it replaced the file.
func WriteHubPolicyFile(stateDir string, unattended bool, now time.Time) (written bool, err error) {
	if stateDir == "" {
		return false, errors.New("agent: no state directory for the hub policy file")
	}
	if cur, ok := ReadHubPolicyFile(stateDir); ok && cur.Unattended == unattended {
		return false, nil
	}
	dir := filepath.Dir(HubPolicyPath(stateDir))
	if err := os.MkdirAll(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("agent: create the device folder: %w", err)
	}
	b, err := json.Marshal(HubPolicyDoc{Schema: 1, Unattended: unattended, UpdatedAt: now.UTC().Format("2006-01-02T15:04:05.000Z07:00")})
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, ".hub-policy-*.tmp")
	if err != nil {
		return false, fmt.Errorf("agent: write the hub policy file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("agent: write the hub policy file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("agent: write the hub policy file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("agent: write the hub policy file: %w", err)
	}
	if err := os.Rename(tmp.Name(), HubPolicyPath(stateDir)); err != nil {
		return false, fmt.Errorf("agent: write the hub policy file: %w", err)
	}
	return true, nil
}
