package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// TestInvitationOpsTools covers the MCP side of the invitation operations of
// epic E1 (C6a): their schema follows the catalog, and invitation_reveal, an
// operation of a browser session, is never a tool, also when a list names it.
func TestInvitationOpsTools(t *testing.T) {
	list := append(ops.InvitationCodeOps(), ops.WorkerEnrollmentReissueOp())
	tools, err := buildTools(list, true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]tool{}
	for _, tl := range tools {
		names = append(names, tl.def.Name)
		byName[tl.def.Name] = tl
	}
	want := []string{ops.OpInvitationCreate, ops.OpInvitationList, ops.OpInvitationRevoke, ops.OpWorkerEnrollmentReissue}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
	// The read-only server offers the list alone.
	ro, err := buildTools(list, false)
	if err != nil || len(ro) != 1 || ro[0].def.Name != ops.OpInvitationList {
		t.Errorf("read-only tools = %v, %v", ro, err)
	}
	// The schema of invitation_create has the members of the code form, with
	// their descriptions, and no key form.
	s := byName[ops.OpInvitationCreate].def.InputSchema
	schema, err := inputSchema(byName[ops.OpInvitationCreate].op)
	if err != nil || s == nil {
		t.Fatal(err)
	}
	for _, m := range []string{"label", "worker_name", "validity", "approve_at_once", "kind", "max_uses"} {
		if _, ok := schema.Properties[m]; !ok {
			t.Errorf("invitation_create has no %s", m)
		}
	}
	if p := schema.Properties["max_uses"]; p == nil || p.Type != "integer" {
		t.Errorf("max_uses = %+v", p)
	}
	for _, m := range []string{"mode", "ttl"} {
		if _, ok := schema.Properties[m]; ok {
			t.Errorf("invitation_create still takes %s", m)
		}
	}
	if d := schema.Properties["validity"].Description; !strings.Contains(d, "unlimited") {
		t.Errorf("validity description = %q", d)
	}
	// The default tools of the server are unchanged: no Hub invitation
	// operation is among them.
	for _, op := range DefaultOps() {
		if op.SessionOnly || strings.HasPrefix(op.Name, "invitation_") || op.Name == ops.OpWorkerEnrollmentReissue {
			t.Errorf("default tool %s", op.Name)
		}
	}
}
