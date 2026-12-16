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

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// HubPolicyFileName is the file name under <state>/device.
const HubPolicyFileName = "hub-policy.json"

// HubPolicyDoc is the content of hub-policy.json, schema 1.
type HubPolicyDoc struct {
	Schema     int  `json:"schema"`
	Unattended bool `json:"unattended"`
	// MigrateAsk: the Hub mapped the device's legacy Ask to Hub Manual
	// (AND-38); the app switches its own setting to Automatic once.
	MigrateAsk bool `json:"migrate_ask,omitempty"`
	// FilesSend and FilesReceive are the Hub's side of file transfer for
	// this device (gate finding 24, ops.HubFileRule values); absent when the
	// Hub did not say. The app shows the effective direction with them.
	FilesSend    string `json:"files_send,omitempty"`
	FilesReceive string `json:"files_receive,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

// HubPolicyValues is what the Hub states for the app.
type HubPolicyValues struct {
	Unattended, MigrateAsk  bool
	FilesSend, FilesReceive string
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
func WriteHubPolicyFile(stateDir string, v HubPolicyValues, now time.Time) (written bool, err error) {
	if stateDir == "" {
		return false, errors.New("agent: no state directory for the hub policy file")
	}
	if cur, ok := ReadHubPolicyFile(stateDir); ok && cur.Unattended == v.Unattended && cur.MigrateAsk == v.MigrateAsk &&
		cur.FilesSend == v.FilesSend && cur.FilesReceive == v.FilesReceive {
		return false, nil
	}
	dir := filepath.Dir(HubPolicyPath(stateDir))
	if err := os.MkdirAll(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("agent: create the device folder: %w", err)
	}
	b, err := json.Marshal(HubPolicyDoc{Schema: 1, Unattended: v.Unattended, MigrateAsk: v.MigrateAsk,
		FilesSend: v.FilesSend, FilesReceive: v.FilesReceive,
		UpdatedAt: now.UTC().Format("2006-01-02T15:04:05.000Z07:00")})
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

// HubPolicyReceiver persists the Hub's private hub.policy control frame (D10)
// for the app and acknowledges it only after the value was stored. It is set
// up by the Android app build, which announces proto.FeatureHubPolicyV1.
type HubPolicyReceiver struct {
	stateDir string
	workerID func() string
	now      func() time.Time
}

// NewHubPolicyReceiver returns a receiver that keeps the policy in stateDir.
// workerID is the id the Hub gave this Worker ("" before the first welcome).
func NewHubPolicyReceiver(stateDir string, workerID func() string) *HubPolicyReceiver {
	return &HubPolicyReceiver{stateDir: stateDir, workerID: workerID, now: time.Now}
}

// ApplyHubPolicy stores f for the app. A frame for another Worker, or one that
// cannot be stored, is refused and nothing is acknowledged.
func (r *HubPolicyReceiver) ApplyHubPolicy(f proto.HubPolicyApply) (proto.HubPolicyAck, *proto.Error) {
	if perr := f.Check(); perr != nil {
		return proto.HubPolicyAck{}, perr
	}
	if r.workerID != nil {
		if id := r.workerID(); id == "" || id != f.WorkerID {
			return proto.HubPolicyAck{}, proto.NewError(proto.CodeForbidden, "the hub.policy frame is for another Worker")
		}
	}
	if _, err := WriteHubPolicyFile(r.stateDir, HubPolicyValues{Unattended: f.Unattended, MigrateAsk: f.MigrateAsk,
		FilesSend: f.FilesSend, FilesReceive: f.FilesReceive}, r.now()); err != nil {
		return proto.HubPolicyAck{}, proto.NewError(proto.CodeInternal, "the Worker could not store the Hub policy")
	}
	return proto.HubPolicyAck{Revision: f.Revision}, nil
}

// ForgetHubPolicy removes the stored policy (a reset, another Hub): the app
// then treats the device as not unattended until a Hub says otherwise.
func ForgetHubPolicy(stateDir string) {
	if stateDir != "" {
		_ = os.Remove(HubPolicyPath(stateDir))
	}
}
