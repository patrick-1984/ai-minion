package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// TestRegistrationRequestOpsTools covers the MCP side of the registration
// request operations of epic E2 (C6b): their schema follows the catalog, the
// read-only server offers the list alone, and the default tools are
// unchanged.
func TestRegistrationRequestOpsTools(t *testing.T) {
	list := ops.RegistrationRequestOps()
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
	want := []string{ops.OpRegistrationRequestApprove, ops.OpRegistrationRequestList, ops.OpRegistrationRequestReject}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
	ro, err := buildTools(list, false)
	if err != nil || len(ro) != 1 || ro[0].def.Name != ops.OpRegistrationRequestList {
		t.Errorf("read-only tools = %v, %v", ro, err)
	}
	for op, members := range map[string][]string{
		ops.OpRegistrationRequestList:    {"state"},
		ops.OpRegistrationRequestApprove: {"id", "worker_fingerprint", "confirmation_code", "owner_id"},
		ops.OpRegistrationRequestReject:  {"id", "reason"},
	} {
		schema, err := inputSchema(byName[op].op)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range members {
			if p := schema.Properties[m]; p == nil || p.Description == "" {
				t.Errorf("%s.%s = %+v", op, m, p)
			}
		}
	}
	for _, op := range DefaultOps() {
		if strings.HasPrefix(op.Name, "registration_request_") {
			t.Errorf("default tool %s", op.Name)
		}
	}
}
