package ops

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestAccessViewOp: worker_access_get is a read of the Hub on one Worker, in
// the Default catalog only with the build switch of epic E4, and its
// declaration builds a valid catalog and API description.
func TestAccessViewOp(t *testing.T) {
	r := NewRegistry()
	r.Register(WorkerAccessGetOp()) // panics on an invalid declaration
	op, _ := r.Lookup(OpWorkerAccessGet)
	if op.Scope != ScopeHub || op.Actions.String() != "read" || op.ChangesState() || op.Stream || op.SessionOnly || op.Unreleased ||
		op.Args != reflect.TypeFor[WorkerAccessGetArgs]() || op.Result != reflect.TypeFor[WorkerAccessGetResult]() || op.Summary == "" {
		t.Fatalf("declaration = %+v", op)
	}
	if _, ok := Lookup(OpWorkerAccessGet); ok != proto.PolicyMapEnabled {
		t.Fatalf("in the Default catalog: %v, switch %v", ok, proto.PolicyMapEnabled)
	}
	if err := (WorkerAccessGetArgs{WorkerID: NewUUIDv7()}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "w1"} {
		if err := (WorkerAccessGetArgs{WorkerID: bad}).Validate(); err == nil {
			t.Errorf("worker_id %q accepted", bad)
		}
	}
	doc, err := r.OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"/api/v1/ops/worker_access_get"`, `"acked_serial"`, `"worker_actions"`, `"verified_source"`} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("the API description lacks %s", want)
		}
	}
	// A Worker that is not approved has no map; the members are absent.
	b, err := json.Marshal(WorkerAccessGetResult{})
	if err != nil || string(b) != "{}" {
		t.Fatalf("empty result = %s (%v)", b, err)
	}
}

// TestAccessViewTexts: the one-line forms of a rule and of actions that both
// views print.
func TestAccessViewTexts(t *testing.T) {
	for _, c := range []struct {
		rule WorkerAccessRule
		want string
	}{
		{WorkerAccessRule{Kind: AccessRuleDirect, Level: "view", Flags: []RuleFlag{}}, "every session -> every session: view (direct grant)"},
		{WorkerAccessRule{SourceSession: "main", TargetSession: "*", Kind: AccessRuleControl, VerifiedSource: true, Level: "control",
			Flags: []RuleFlag{FlagFilesPull, FlagFilesPush}},
			`session "main" -> session "*": control (session control, verified calling session only); files_pull, files_push`},
		{WorkerAccessRule{TargetSession: "a\"b", Kind: AccessRuleDirect, Level: "control", Flags: []RuleFlag{FlagCommandShell}},
			`every session -> session "a\"b": control (direct grant); command_shell`},
	} {
		if got := c.rule.Text(); got != c.want {
			t.Errorf("Text() = %q, want %q", got, c.want)
		}
	}
	if got := ActionsText(nil); got != "none" {
		t.Errorf("ActionsText(nil) = %q", got)
	}
	if got := ActionsText([]Action{ActionMessage, ActionRead}); got != "message, read" {
		t.Errorf("ActionsText = %q", got)
	}
}
