package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// runCodeOps runs args against the commands that the code forms of the
// invitation operations (epic E1) derive, as the generated CLI offers them
// once the build switch is on.
func runCodeOps(t *testing.T, b *fakeOpsBackend, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	addOpCommands(root, appsDeps(b), append(ops.InvitationCodeOps(), ops.WorkerEnrollmentReissueOp()))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// isUsage reports whether err is a usage error (exit status 2).
func isUsage(err error) bool {
	var ue *usageError
	return errors.As(err, &ue)
}

// TestInvitationOpsCommands covers the generated commands of the invitation
// operations (C5): the new arguments are flags, the key forms are unknown,
// and invitation_reveal has no command (a browser session only).
func TestInvitationOpsCommands(t *testing.T) {
	b := &fakeOpsBackend{call: func(op string, _ json.RawMessage) (json.RawMessage, error) {
		switch op {
		case ops.OpInvitationCreate, ops.OpWorkerEnrollmentReissue:
			return json.Marshal(ops.InvitationCodeCreateResult{ID: "i", PairingID: "ABCD", Code: "MN-ABCD-EFGH", Command: "minion worker up --server https://hub.example --code MN-ABCD-EFGH"})
		case ops.OpInvitationList:
			return json.Marshal(ops.InvitationCodeListResult{})
		}
		return nil, proto.NewError(proto.CodeUnsupportedOp, op)
	}}
	out, err := runCodeOps(t, b, "invitation_create", "--validity", "unlimited", "--approve-at-once", "--label", "lab",
		"--max-uses", "20", "--kind", "infrastructure", "--json")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	var a ops.InvitationCodeCreateArgs
	if c := b.last(t); c.Op != ops.OpInvitationCreate || json.Unmarshal(c.Args, &a) != nil ||
		a.Validity != "unlimited" || !a.ApproveAtOnce || a.Label != "lab" || a.MaxUses != 20 || a.Kind != ops.KindInfrastructure {
		t.Errorf("call = %s %s", c.Op, c.Args)
	}
	if !strings.Contains(out, "MN-ABCD-EFGH") {
		t.Errorf("output = %s", out)
	}
	// A validity the catalog does not accept is refused before any call.
	n := len(b.calls)
	if _, err := runCodeOps(t, b, "invitation_create", "--validity", "1y"); !isUsage(err) || len(b.calls) != n {
		t.Errorf("--validity 1y: %v, calls %d", err, len(b.calls)-n)
	}
	// A kind or a number of uses the catalog does not accept is refused
	// before any call.
	for _, bad := range [][]string{{"--kind", "shared"}, {"--max-uses", "-1"}, {"--max-uses", "1000001"}} {
		if _, err := runCodeOps(t, b, append([]string{"invitation_create"}, bad...)...); !isUsage(err) || len(b.calls) != n {
			t.Errorf("%v: %v", bad, err)
		}
	}
	// The old key form is an unknown argument.
	for _, old := range [][]string{{"--mode", "one_time"}, {"--ttl", "1h"}} {
		if _, err := runCodeOps(t, b, append([]string{"invitation_create"}, old...)...); !isUsage(err) || len(b.calls) != n {
			t.Errorf("%v: %v", old, err)
		}
	}
	if _, err := runCodeOps(t, b, "invitation_list", "--state", "used"); err != nil {
		t.Errorf("list: %v", err)
	}
	var l ops.InvitationCodeListArgs
	if c := b.last(t); c.Op != ops.OpInvitationList || json.Unmarshal(c.Args, &l) != nil || l.State != "used" {
		t.Errorf("list call = %s %s", c.Op, c.Args)
	}
	id := ops.NewUUIDv7()
	if _, err := runCodeOps(t, b, "worker_enrollment_reissue", "--worker-id", id); err != nil {
		t.Errorf("re-issue: %v", err)
	}
	var r ops.WorkerEnrollmentReissueArgs
	if c := b.last(t); c.Op != ops.OpWorkerEnrollmentReissue || json.Unmarshal(c.Args, &r) != nil || r.WorkerID != id {
		t.Errorf("re-issue call = %s %s", c.Op, c.Args)
	}
	// invitation_reveal is for a browser session: no command.
	n = len(b.calls)
	if _, err := runCodeOps(t, b, "invitation_reveal", "--id", id); err == nil || len(b.calls) != n {
		t.Errorf("invitation_reveal ran: %v", err)
	}
	// The help names the validity forms.
	help, _ := runCodeOps(t, b, "invitation_create", "--help")
	for _, want := range []string{"--validity", "unlimited", "--approve-at-once", "--label", "--worker-name", "--kind", "--max-uses"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
}
