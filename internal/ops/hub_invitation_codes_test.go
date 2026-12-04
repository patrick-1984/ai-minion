package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// codeOps is a catalog with the invitation operations of epic E1.
func codeOps(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	for _, op := range InvitationCodeOps() {
		r.Register(op)
	}
	r.Register(WorkerEnrollmentReissueOp())
	return r
}

// TestInvitationOpsDeclarations checks the table of 5.5 against the
// declarations: names, who may run them, what changes state, and that
// invitation_reveal is for a browser session only.
func TestInvitationOpsDeclarations(t *testing.T) {
	r := codeOps(t)
	want := map[string]struct {
		args, result reflect.Type
		actions      string
		write        bool
		mutates      bool
		sessionOnly  bool
	}{
		OpInvitationCreate:        {reflect.TypeFor[InvitationCodeCreateArgs](), reflect.TypeFor[InvitationCodeCreateResult](), "operate", false, true, false},
		OpInvitationList:          {reflect.TypeFor[InvitationCodeListArgs](), reflect.TypeFor[InvitationCodeListResult](), "read", false, false, false},
		OpInvitationRevoke:        {reflect.TypeFor[InvitationCodeRevokeArgs](), reflect.TypeFor[WriteResult](), "operate", true, false, false},
		OpInvitationReveal:        {reflect.TypeFor[InvitationRevealArgs](), reflect.TypeFor[InvitationRevealResult](), "operate", false, true, true},
		OpWorkerEnrollmentReissue: {reflect.TypeFor[WorkerEnrollmentReissueArgs](), reflect.TypeFor[InvitationCodeCreateResult](), "operate", false, true, false},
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
		if op.Scope != ScopeHub || op.Args != w.args || op.Result != w.result || op.Actions.String() != w.actions ||
			op.Write != w.write || op.Mutates != w.mutates || op.SessionOnly != w.sessionOnly || op.Unreleased {
			t.Errorf("%s = %+v", op.Name, op)
		}
		if op.Summary == "" {
			t.Errorf("%s has no summary", op.Name)
		}
	}
	// No key form: no mode or ttl, and no key in a result.
	for _, op := range all {
		for _, m := range []string{"mode", "ttl", "all"} {
			if _, ok := jsonFields(op.Args)[m]; ok {
				t.Errorf("%s takes %s", op.Name, m)
			}
		}
		if _, ok := jsonFields(op.Result)["key"]; ok {
			t.Errorf("%s returns a key", op.Name)
		}
	}
	// Only invitation_create, invitation_reveal and the re-issue return a code.
	for _, op := range all {
		_, code := jsonFields(op.Result)["code"]
		if code != (op.Name == OpInvitationCreate || op.Name == OpInvitationReveal || op.Name == OpWorkerEnrollmentReissue) {
			t.Errorf("%s: code in the result = %v", op.Name, code)
		}
	}
	// The members of the table.
	for name, members := range map[string][]string{
		OpInvitationCreate + " args":   {"label", "worker_name", "validity", "approve_at_once", "kind", "max_uses"},
		OpInvitationCreate + " result": {"id", "pairing_id", "code", "expires_at", "approve_at_once", "kind", "max_uses", "command"},
		OpInvitationList + " row": {"id", "pairing_id", "label", "worker_name", "creator", "state", "kind", "max_uses", "uses",
			"created_at", "expires_at", "approve_at_once", "used_by_worker_id"},
		OpInvitationReveal + " args":        {"id", "password"},
		OpWorkerEnrollmentReissue + " args": {"worker_id"},
	} {
		var typ reflect.Type
		switch name {
		case OpInvitationCreate + " args":
			typ = reflect.TypeFor[InvitationCodeCreateArgs]()
		case OpInvitationCreate + " result":
			typ = reflect.TypeFor[InvitationCodeCreateResult]()
		case OpInvitationList + " row":
			typ = reflect.TypeFor[InvitationCodeInfo]()
		case OpInvitationReveal + " args":
			typ = reflect.TypeFor[InvitationRevealArgs]()
		default:
			typ = reflect.TypeFor[WorkerEnrollmentReissueArgs]()
		}
		got := jsonFields(typ)
		if len(got) != len(members) {
			t.Errorf("%s has %d members, want %v", name, len(got), members)
		}
		for _, m := range members {
			if _, ok := got[m]; !ok {
				t.Errorf("%s lacks %s", name, m)
			}
		}
	}
}

// TestInvitationOpsFollowTheBuildSwitch: the Default catalog holds the key
// forms while the build switch of epic E1 is off, the code forms once it is
// on, and never both.
func TestInvitationOpsFollowTheBuildSwitch(t *testing.T) {
	create, ok := Lookup(OpInvitationCreate)
	if !ok {
		t.Fatal("invitation_create is not in the catalog")
	}
	_, reveal := Lookup(OpInvitationReveal)
	_, reissue := Lookup(OpWorkerEnrollmentReissue)
	codes := create.Args == reflect.TypeFor[InvitationCodeCreateArgs]()
	if codes != proto.EnrollCodeEnabled || reveal != proto.EnrollCodeEnabled || reissue != proto.EnrollCodeEnabled {
		t.Errorf("switch %v: code forms %v, invitation_reveal %v, worker_enrollment_reissue %v", proto.EnrollCodeEnabled, codes, reveal, reissue)
	}
	if !proto.EnrollCodeEnabled && create.Args != reflect.TypeFor[InvitationCreateArgs]() {
		t.Errorf("invitation_create takes %s", create.Args)
	}
}

func TestInvitationOpsValidity(t *testing.T) {
	for in, want := range map[string]struct {
		d         time.Duration
		unlimited bool
	}{
		"":          {0, false},
		"unlimited": {0, true},
		"1h":        {time.Hour, false},
		"36h":       {36 * time.Hour, false},
		"3d":        {72 * time.Hour, false},
		"1w":        {7 * 24 * time.Hour, false},
		"52w":       {52 * 7 * 24 * time.Hour, false},
		"36500d":    {MaxInvitationValidity, false},
	} {
		d, u, err := ParseInvitationValidity(in)
		if err != nil || d != want.d || u != want.unlimited {
			t.Errorf("%q = %v %v %v", in, d, u, err)
		}
	}
	for _, in := range []string{"0h", "01h", "h", "1", "1m", "1y", "-1h", "+1h", "1.5h", "1H", " 1h", "unlimited ", "Unlimited",
		"36501d", "5215w", "876001h", "9999999999h"} {
		if _, _, err := ParseInvitationValidity(in); err == nil {
			t.Errorf("%q accepted", in)
		} else {
			invalidOn(t, err, "validity")
		}
	}
}

func TestInvitationOpsArgumentChecks(t *testing.T) {
	id := NewUUIDv7()
	ok := []Validator{
		InvitationCodeCreateArgs{},
		InvitationCodeCreateArgs{Label: "lab", WorkerName: "pi", Validity: "2w", ApproveAtOnce: true},
		InvitationCodeCreateArgs{Kind: KindPrivate, MaxUses: 1},
		InvitationCodeCreateArgs{Kind: KindInfrastructure, MaxUses: MaxInvitationUses},
		InvitationCodeListArgs{},
		InvitationCodeRevokeArgs{WriteArgs: WriteArgs{RequestID: NewUUIDv7()}, ID: id},
		InvitationRevealArgs{ID: id},
		InvitationRevealArgs{ID: id, Password: strings.Repeat("p", MaxPasswordLen)},
		WorkerEnrollmentReissueArgs{WorkerID: id},
	}
	for _, s := range InvitationCodeStates() {
		ok = append(ok, InvitationCodeListArgs{State: s})
	}
	for _, a := range ok {
		if err := a.Validate(); err != nil {
			t.Errorf("%T %+v: %v", a, a, err)
		}
	}
	for _, c := range []struct {
		a     Validator
		field string
	}{
		{InvitationCodeCreateArgs{Label: strings.Repeat("x", MaxInvitationNameLen+1)}, "label"},
		{InvitationCodeCreateArgs{Label: "a\nb"}, "label"},
		{InvitationCodeCreateArgs{WorkerName: "a b"}, "worker_name"},
		{InvitationCodeCreateArgs{Validity: "1y"}, "validity"},
		{InvitationCodeCreateArgs{Kind: "shared"}, "kind"},
		{InvitationCodeCreateArgs{MaxUses: -1}, "max_uses"},
		{InvitationCodeCreateArgs{MaxUses: MaxInvitationUses + 1}, "max_uses"},
		{InvitationCodeListArgs{State: "exhausted"}, "state"},
		{InvitationCodeRevokeArgs{WriteArgs: WriteArgs{RequestID: NewUUIDv7()}, ID: "nope"}, "id"},
		{InvitationRevealArgs{ID: "nope"}, "id"},
		{InvitationRevealArgs{ID: id, Password: strings.Repeat("p", MaxPasswordLen+1)}, "password"},
		{WorkerEnrollmentReissueArgs{}, "worker_id"},
	} {
		invalidOn(t, c.a.Validate(), c.field)
	}
	if err := (InvitationCodeRevokeArgs{ID: id}).Validate(); err == nil {
		t.Error("revoke without a request id accepted")
	}
}

// TestInvitationOpsKeepSecretsOutOfLogs: the password of invitation_reveal
// and the code of a result never reach a log line or a formatted value.
func TestInvitationOpsKeepSecretsOutOfLogs(t *testing.T) {
	const pw, code = "hunter2-secret", "MN-ABCD-EFGH"
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	args := InvitationRevealArgs{ID: NewUUIDv7(), Password: pw}
	created := InvitationCodeCreateResult{ID: "i", Code: code, Command: "minion worker up --server https://hub.example --code " + code}
	log.Info("x", "args", args, "created", created, "revealed", InvitationRevealResult{Code: code})
	out := buf.String() + fmt.Sprintf("%v %+v %#v %s", args, args, args, args)
	if strings.Contains(out, pw) || strings.Contains(out, code) {
		t.Errorf("a secret leaked: %s", out)
	}
	// The JSON form carries them: it is the wire form.
	b, _ := json.Marshal(args)
	if !strings.Contains(string(b), pw) {
		t.Error("the wire form lost the password")
	}
}

func TestInvitationOpsListResultIsNeverNull(t *testing.T) {
	b, err := json.Marshal(InvitationCodeListResult{})
	if err != nil || string(b) != `{"invitations":[]}` {
		t.Errorf("empty list = %s %v", b, err)
	}
}

// TestInvitationOpsDescribeTheirMembers: the members only the code forms
// have are described for the CLI help and the MCP schema; kind and max_uses,
// which the key forms have too, are described as the code forms mean them
// while the catalog holds the code forms.
func TestInvitationOpsDescribeTheirMembers(t *testing.T) {
	for op, members := range map[string][]string{
		OpInvitationCreate: {"label", "validity", "approve_at_once"},
		OpInvitationList:   {"state"},
	} {
		for _, m := range members {
			if MemberDoc(op, m) == "" {
				t.Errorf("%s.%s has no description", op, m)
			}
		}
	}
	if !strings.Contains(MemberDoc(OpInvitationCreate, "validity"), "unlimited") {
		t.Errorf("validity = %q", MemberDoc(OpInvitationCreate, "validity"))
	}
	shared := invitationCodeSharedMemberDocs[OpInvitationCreate]
	if d := shared["kind"]; !strings.Contains(d, KindInfrastructure) || !strings.Contains(d, "admins only") {
		t.Errorf("kind = %q", d)
	}
	if d := shared["max_uses"]; !strings.Contains(d, "1 when omitted") || !strings.Contains(d, "100") || !strings.Contains(d, "MN-XXXX-XXXX-XXXX") {
		t.Errorf("max_uses = %q", d)
	}
	for _, m := range []string{"kind", "max_uses"} {
		if got := MemberDoc(OpInvitationCreate, m) == shared[m]; got != proto.EnrollCodeEnabled {
			t.Errorf("switch %v: the description of %s is the code form's: %v", proto.EnrollCodeEnabled, m, got)
		}
	}
}

// TestInvitationOpsOpenAPI: the API description of the code forms (G5) marks
// invitation_reveal as session-only and offers no GET for an op that changes
// state.
func TestInvitationOpsOpenAPI(t *testing.T) {
	b, err := codeOps(t).OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for name, get := range map[string]bool{
		OpInvitationCreate: false, OpInvitationList: true, OpInvitationRevoke: false, OpInvitationReveal: false, OpWorkerEnrollmentReissue: false,
	} {
		p, ok := doc.Paths[RESTPrefix+name]
		if !ok {
			t.Errorf("no path for %s", name)
			continue
		}
		if _, ok := p["get"]; ok != get {
			t.Errorf("%s: GET %v", name, ok)
		}
		var post map[string]any
		if err := json.Unmarshal(p["post"], &post); err != nil {
			t.Fatal(err)
		}
		if post["x-minion-session-only"] != (name == OpInvitationReveal) {
			t.Errorf("%s: x-minion-session-only = %v", name, post["x-minion-session-only"])
		}
	}
}
