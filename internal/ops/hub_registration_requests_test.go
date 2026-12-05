package ops

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestRegistrationRequestOps: the registration request operations of the
// table of 5.5 (C4): the list for every Hub user (read), the approval a
// change with its own result (Mutates), the rejection a write with a KEEP
// guard; every one on the Hub.
func TestRegistrationRequestOps(t *testing.T) {
	r := NewRegistry()
	for _, op := range RegistrationRequestOps() {
		r.Register(op)
	}
	want := map[string]struct {
		args, result   reflect.Type
		actions        string
		write, mutates bool
	}{
		OpRegistrationRequestList: {reflect.TypeFor[RegistrationRequestListArgs](), reflect.TypeFor[RegistrationRequestListResult](), "read", false, false},
		OpRegistrationRequestApprove: {reflect.TypeFor[RegistrationRequestApproveArgs](), reflect.TypeFor[RegistrationRequestApproveResult](),
			"operate", false, true},
		OpRegistrationRequestReject: {reflect.TypeFor[RegistrationRequestRejectArgs](), reflect.TypeFor[WriteResult](), "operate", true, false},
	}
	all := r.All()
	if len(all) != len(want) {
		t.Fatalf("ops = %d", len(all))
	}
	for _, op := range all {
		w, ok := want[op.Name]
		if !ok {
			t.Errorf("unexpected op %s", op.Name)
			continue
		}
		if op.Scope != ScopeHub || op.Actions.String() != w.actions || op.Write != w.write || op.Mutates != w.mutates ||
			op.SessionOnly || op.Args != w.args || op.Result != w.result || op.Summary == "" {
			t.Errorf("%s = %+v", op.Name, op)
		}
		for _, g := range op.Guards {
			if g.Class != GuardKeep {
				t.Errorf("%s: guard %s is %s", op.Name, g.Name, g.Class)
			}
		}
	}
}

// TestRegistrationRequestOpsFollowTheBuildSwitch: the Default catalog holds
// the operations only while the build switch of epic E2 is on.
func TestRegistrationRequestOpsFollowTheBuildSwitch(t *testing.T) {
	for _, op := range RegistrationRequestOps() {
		if _, ok := Lookup(op.Name); ok != proto.RegisterEnabled {
			t.Errorf("switch %v: %s in the catalog %v", proto.RegisterEnabled, op.Name, ok)
		}
	}
}

// TestRegistrationRequestOpsArguments: the argument checks of the three
// operations.
func TestRegistrationRequestOpsArguments(t *testing.T) {
	for _, s := range []string{"", "awaiting_approval", "approved", "rejected", "expired"} {
		if err := (RegistrationRequestListArgs{State: s}).Validate(); err != nil {
			t.Errorf("state %q: %v", s, err)
		}
	}
	for _, s := range []string{"awaiting_device", "awaiting_login", "open"} {
		invalidOn(t, RegistrationRequestListArgs{State: s}.Validate(), "state")
	}

	id := NewUUIDv7()
	fp := strings.Repeat("a", 52)
	approve := RegistrationRequestApproveArgs{ID: id, WorkerFingerprint: fp}
	if err := approve.Validate(); err != nil {
		t.Errorf("approval without code and owner: %v", err)
	}
	for _, c := range []string{"482-107", "482107", "000-000"} {
		a := approve
		a.ConfirmationCode = c
		if err := a.Validate(); err != nil {
			t.Errorf("code %q: %v", c, err)
		}
	}
	for _, c := range []string{"48-2107", "4821070", "482 107", "abc-def", "482-10"} {
		a := approve
		a.ConfirmationCode = c
		invalidOn(t, a.Validate(), "confirmation_code")
	}
	a := approve
	a.OwnerID = NewUUIDv7()
	if err := a.Validate(); err != nil {
		t.Errorf("owner: %v", err)
	}
	a.OwnerID = "alice"
	invalidOn(t, a.Validate(), "owner_id")
	invalidOn(t, RegistrationRequestApproveArgs{ID: "x", WorkerFingerprint: fp}.Validate(), "id")
	invalidOn(t, RegistrationRequestApproveArgs{ID: id, WorkerFingerprint: "AAAA"}.Validate(), "worker_fingerprint")

	w := WriteArgs{RequestID: rid}
	reject := RegistrationRequestRejectArgs{WriteArgs: w, ID: id, Reason: "not my machine"}
	if err := reject.Validate(); err != nil {
		t.Errorf("rejection: %v", err)
	}
	invalidOn(t, RegistrationRequestRejectArgs{ID: id}.Validate(), "request_id")
	invalidOn(t, RegistrationRequestRejectArgs{WriteArgs: w, ID: "x"}.Validate(), "id")
	for _, bad := range []string{strings.Repeat("x", MaxRegistrationRejectReason+1), "two\nlines", "\xff"} {
		invalidOn(t, RegistrationRequestRejectArgs{WriteArgs: w, ID: id, Reason: bad}.Validate(), "reason")
	}
}

// TestRegistrationRequestOpsDescribeTheirMembers: the members are described
// for the CLI help and the MCP schema, and an empty list is an array.
func TestRegistrationRequestOpsDescribeTheirMembers(t *testing.T) {
	for op, members := range map[string][]string{
		OpRegistrationRequestList:    {"state"},
		OpRegistrationRequestApprove: {"id", "worker_fingerprint", "confirmation_code", "owner_id"},
		OpRegistrationRequestReject:  {"id", "reason"},
	} {
		for _, m := range members {
			if MemberDoc(op, m) == "" {
				t.Errorf("%s.%s has no description", op, m)
			}
		}
	}
	if d := MemberDoc(OpRegistrationRequestApprove, "owner_id"); !strings.Contains(d, "admin") {
		t.Errorf("owner_id = %q", d)
	}
	if b, err := json.Marshal(RegistrationRequestListResult{}); err != nil || string(b) != `{"requests":[]}` {
		t.Errorf("empty list = %s, %v", b, err)
	}
}
