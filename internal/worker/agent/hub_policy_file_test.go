package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Contract C1: the Worker keeps the Hub's Unattended value for the app in
// <state>/device/hub-policy.json, schema 1, rewritten only on a change.
func TestHubPolicyFileKeepsTheLastValue(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadHubPolicyFile(dir); ok {
		t.Fatal("a missing file reads as a value")
	}
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if w, err := WriteHubPolicyFile(dir, HubPolicyValues{Unattended: true}, t0); err != nil || !w {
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
	if w, err := WriteHubPolicyFile(dir, HubPolicyValues{Unattended: true}, t0.Add(time.Hour)); err != nil || w {
		t.Fatalf("same value = %v, %v", w, err)
	}
	if d, ok := ReadHubPolicyFile(dir); !ok || d.UpdatedAt != "2026-12-15T10:00:00.000Z" {
		t.Errorf("after the same value: %+v", d)
	}
	// Removal is a change.
	if w, err := WriteHubPolicyFile(dir, HubPolicyValues{Unattended: false}, t0.Add(2*time.Hour)); err != nil || !w {
		t.Fatalf("removal = %v, %v", w, err)
	}
	if d, ok := ReadHubPolicyFile(dir); !ok || d.Unattended || d.UpdatedAt != "2026-12-15T12:00:00.000Z" {
		t.Errorf("after removal: %+v", d)
	}
	entries, _ := os.ReadDir(dir + "/device")
	if len(entries) != 1 {
		t.Errorf("device folder holds %d entries, want only the file", len(entries))
	}
	if _, err := WriteHubPolicyFile("", HubPolicyValues{Unattended: true}, t0); err == nil {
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

// D10: the receiver stores the frame's value first and acknowledges only
// then; a frame for another Worker or one that cannot be stored is refused;
// a reset or another Hub forgets the stored policy.
func TestHubPolicyReceiver(t *testing.T) {
	dir := t.TempDir()
	r := NewHubPolicyReceiver(dir, func() string { return "w1" })
	ack, perr := r.ApplyHubPolicy(proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w1", Revision: 4, Unattended: true})
	if perr != nil || ack.Revision != 4 {
		t.Fatalf("apply = %+v %v", ack, perr)
	}
	if d, ok := ReadHubPolicyFile(dir); !ok || !d.Unattended {
		t.Fatalf("stored = %+v %v", d, ok)
	}
	if _, perr := r.ApplyHubPolicy(proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w2", Revision: 5}); perr == nil {
		t.Fatal("a frame for another Worker was applied")
	}
	if _, perr := NewHubPolicyReceiver(dir, func() string { return "" }).ApplyHubPolicy(proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w1", Revision: 5}); perr == nil {
		t.Fatal("a frame before the first welcome was applied")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, perr := NewHubPolicyReceiver(blocked, func() string { return "w1" }).ApplyHubPolicy(
		proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w1", Revision: 6, Unattended: true}); perr == nil {
		t.Fatal("a policy that could not be stored was acknowledged")
	}
	ForgetHubPolicy(dir)
	if _, ok := ReadHubPolicyFile(dir); ok {
		t.Fatal("the policy survived ForgetHubPolicy")
	}
}

// The op server answers the frame only with a receiver; without one it is
// refused as unsupported.
func TestOpServerHubPolicyFrame(t *testing.T) {
	for _, withReceiver := range []bool{true, false} {
		e := newEnv(t)
		cfg := OpServerConfig{Executor: e.ex, Policy: e.policy}
		dir := t.TempDir()
		if withReceiver {
			cfg.HubPolicy = NewHubPolicyReceiver(dir, func() string { return "w1" })
		}
		srv, err := NewOpServer(cfg)
		if err != nil {
			t.Fatal(err)
		}
		st := newFakeOpStream(t, proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w1", Revision: 1, Unattended: true})
		srv.ServeStream(withLink(context.Background(), &Link{}), st)
		out := st.frames
		if withReceiver {
			if len(out) != 1 || !strings.Contains(string(out[0]), `"revision":1`) {
				t.Fatalf("answer = %s", out)
			}
			if d, ok := ReadHubPolicyFile(dir); !ok || !d.Unattended {
				t.Fatal("not stored")
			}
		} else if len(out) != 1 || !strings.Contains(string(out[0]), "unsupported_op") {
			t.Fatalf("answer without a receiver = %s", out)
		}
	}
}

// D5: the caller falls back to a push without the digest only when an older
// Hub refuses the member it does not know.
func TestUnknownMemberRefusal(t *testing.T) {
	if !unknownMember(proto.NewError(proto.CodeInvalidArgument, "is not an argument of this operation, which refuses members it does not declare")) {
		t.Fatal("the strict refusal was not recognised")
	}
	if unknownMember(proto.NewError(proto.CodeInvalidArgument, "file_push needs the destination")) || unknownMember(proto.NewError(proto.CodeForbidden, "is not an argument of this operation")) {
		t.Fatal("another refusal was taken for an unknown member")
	}
}

// Gate finding 24: the Hub's side of file transfer is kept for the app and a
// change of it rewrites the file.
func TestHubPolicyFileKeepsTheHubFileRule(t *testing.T) {
	dir := t.TempDir()
	r := NewHubPolicyReceiver(dir, func() string { return "w1" })
	if _, perr := r.ApplyHubPolicy(proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: "w1", Revision: 1,
		FilesSend: "hub_off", FilesReceive: "allowed"}); perr != nil {
		t.Fatal(perr)
	}
	d, ok := ReadHubPolicyFile(dir)
	if !ok || d.FilesSend != "hub_off" || d.FilesReceive != "allowed" {
		t.Fatalf("stored = %+v", d)
	}
	if w, err := WriteHubPolicyFile(dir, HubPolicyValues{FilesSend: "allowed", FilesReceive: "allowed"}, time.Now()); err != nil || !w {
		t.Fatalf("a changed file rule was not written: %v %v", w, err)
	}
}
