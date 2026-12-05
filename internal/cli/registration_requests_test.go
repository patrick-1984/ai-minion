package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// runRegistrationOps runs args against the commands that the registration
// request operations (epic E2) derive, as the generated CLI offers them.
func runRegistrationOps(t *testing.T, b *fakeOpsBackend, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	deps := appsDeps(b)
	deps.newID = ops.NewUUIDv7
	addOpCommands(root, deps, ops.RegistrationRequestOps())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// TestRegistrationRequestOpsCommands covers the generated commands of the
// registration request operations (C5): the arguments are flags with their
// help, and a malformed one is refused before any call.
func TestRegistrationRequestOpsCommands(t *testing.T) {
	b := &fakeOpsBackend{call: func(op string, _ json.RawMessage) (json.RawMessage, error) {
		switch op {
		case ops.OpRegistrationRequestList:
			return json.Marshal(ops.RegistrationRequestListResult{})
		case ops.OpRegistrationRequestApprove:
			return json.Marshal(ops.RegistrationRequestApproveResult{WorkerID: "w-1", OwnerID: "u-1"})
		case ops.OpRegistrationRequestReject:
			return json.Marshal(ops.WriteResult{Outcome: ops.OutcomeDelivered})
		}
		return nil, proto.NewError(proto.CodeUnsupportedOp, op)
	}}
	id := ops.NewUUIDv7()
	fp := strings.Repeat("a", 52)
	out, err := runRegistrationOps(t, b, "registration_request_approve", "--id", id, "--worker-fingerprint", fp,
		"--confirmation-code", "482-107", "--json")
	if err != nil {
		t.Fatalf("approve: %v\n%s", err, out)
	}
	var a ops.RegistrationRequestApproveArgs
	if c := b.last(t); c.Op != ops.OpRegistrationRequestApprove || json.Unmarshal(c.Args, &a) != nil ||
		a != (ops.RegistrationRequestApproveArgs{ID: id, WorkerFingerprint: fp, ConfirmationCode: "482-107"}) {
		t.Errorf("call = %s %s", c.Op, c.Args)
	}
	if !strings.Contains(out, "w-1") {
		t.Errorf("output = %s", out)
	}
	n := len(b.calls)
	if _, err := runRegistrationOps(t, b, "registration_request_approve", "--id", id, "--worker-fingerprint", fp,
		"--confirmation-code", "48-2107"); !isUsage(err) || len(b.calls) != n {
		t.Errorf("malformed code: %v", err)
	}
	if _, err := runRegistrationOps(t, b, "registration_request_list", "--state", "rejected"); err != nil {
		t.Errorf("list: %v", err)
	}
	var l ops.RegistrationRequestListArgs
	if c := b.last(t); c.Op != ops.OpRegistrationRequestList || json.Unmarshal(c.Args, &l) != nil || l.State != "rejected" {
		t.Errorf("list call = %s %s", c.Op, c.Args)
	}
	if _, err := runRegistrationOps(t, b, "registration_request_reject", "--id", id, "--reason", "not mine"); err != nil {
		t.Errorf("reject: %v", err)
	}
	var r ops.RegistrationRequestRejectArgs
	if c := b.last(t); c.Op != ops.OpRegistrationRequestReject || json.Unmarshal(c.Args, &r) != nil || r.ID != id || r.Reason != "not mine" {
		t.Errorf("reject call = %s %s", c.Op, c.Args)
	}
	help, _ := runRegistrationOps(t, b, "registration_request_approve", "--help")
	for _, want := range []string{"--id", "--worker-fingerprint", "--confirmation-code", "--owner-id", "admin"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
}
