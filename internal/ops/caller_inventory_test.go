package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// inventoryDoc is the inventory document; it shows the rows as the tables of
// inventoryClassTable and inventoryOpTable.
var inventoryDoc = filepath.Join("..", "..", "docs", "architecture", "proposals", "access-map-caller-inventory.md")

// callOpsOutsideWorkerScope are the call operations that are not Worker
// operations of the catalog: the Hub ops a Worker sends on its call stream
// (and, for workers_list, on its master lane), the private call operations
// of internal/proto and target_resolve, a call operation in no catalog.
var callOpsOutsideWorkerScope = []string{OpWorkersList, OpWorkerRetire, OpFileReceipt, proto.OpLocalAuditV1, proto.OpDiagReportV1, proto.OpMasterCallV1,
	OpTargetResolve, proto.OpAppJobV1}

func TestCallerInventory(t *testing.T) {
	rows := CallerInventory()

	t.Run("every operation that reaches a Worker has one row and no other operation has one", func(t *testing.T) {
		want := map[string]bool{}
		for _, op := range All() {
			// The device control ops that only a local caller may run are
			// never routed by the Hub.
			if RDPClientOp(op.Name) || op.Scope == ScopeWorker && (!slices.Contains(AdbOpNames, op.Name) || slices.Contains(AdbHubOpNames, op.Name)) {
				want[op.Name] = true
			}
		}
		for _, name := range callOpsOutsideWorkerScope {
			want[name] = true
		}
		seen := map[string]bool{}
		for _, r := range rows {
			if seen[r.Op] {
				t.Errorf("%s has two rows", r.Op)
			}
			seen[r.Op] = true
			if !want[r.Op] {
				t.Errorf("%s has a row but never reaches a Worker and is no call operation", r.Op)
			}
		}
		for name := range want {
			if !seen[name] {
				t.Errorf("%s reaches Workers but has no row in the caller inventory: add one (ops/caller_inventory.go and the inventory document)", name)
			}
		}
		if !slices.IsSortedFunc(rows, func(a, b OpCallers) int { return strings.Compare(a.Op, b.Op) }) {
			t.Error("the rows are not sorted by operation")
		}
	})

	t.Run("every row has every fact", func(t *testing.T) {
		for _, r := range rows {
			checkCallerRow(t, r)
		}
	})

	t.Run("every class has its facts", func(t *testing.T) {
		var classes []CallerClass
		for _, c := range CallerClasses() {
			classes = append(classes, c.Class)
			if !knownCallerPath(c.Path) || !knownCallerDevice(c.Device) || !knownOriginSource(c.Source) || len(c.Rules) == 0 {
				t.Errorf("class %s lacks a fact: %+v", c.Class, c)
			}
			switch c.Origin {
			case proto.OriginUser, proto.OriginAPIKey, proto.OriginWorker:
			default:
				t.Errorf("class %s: unknown origin kind %q", c.Class, c.Origin)
			}
			switch c.Proof {
			case "", proto.OriginProofClaimed, proto.OriginProofVerified:
			default:
				t.Errorf("class %s: unknown source proof %q", c.Class, c.Proof)
			}
			for _, k := range c.Rules {
				if !knownRuleKind(k) {
					t.Errorf("class %s: unknown rule kind %q", c.Class, k)
				}
			}
			// A device is a calling Worker exactly when the origin names it.
			if (c.Device == DeviceCallingWorker) != (c.Source == SourceCaller) {
				t.Errorf("class %s: device %s with source Worker %s", c.Class, c.Device, c.Source)
			}
		}
		if want := []CallerClass{CallerUser, CallerAPIKey, CallerWorkerSelf, CallerNomination, CallerDirectGrant,
			CallerBoundKey, CallerMasterLease, CallerHub}; !slices.Equal(classes, want) {
			t.Errorf("classes = %v, want %v", classes, want)
		}
	})

	t.Run("the master lane serves exactly the operations of the master catalog", func(t *testing.T) {
		for _, r := range rows {
			master := slices.Contains(r.Classes, CallerMasterLease)
			if r.Op == proto.OpMasterCallV1 {
				continue
			}
			if master != proto.IsMasterOperation(r.Op) {
				t.Errorf("%s: class K7 is %t, the master catalog says %t", r.Op, master, proto.IsMasterOperation(r.Op))
			}
		}
	})

	t.Run("lookup", func(t *testing.T) {
		r, ok := LookupCallers(OpSendText)
		if !ok || r.Op != OpSendText {
			t.Fatalf("LookupCallers(send_text) = %+v, %t", r, ok)
		}
		r.Classes[0], r.HubMembers[0] = "changed", "changed"
		if again, _ := LookupCallers(OpSendText); again.Classes[0] != CallerUser || again.HubMembers[0] != "agent_only" {
			t.Error("a returned row shares memory with the inventory")
		}
		if _, ok := LookupCallers(OpUserCreate); ok {
			t.Error("an operation that never reaches a Worker has a row")
		}
	})

	t.Run("the inventory document shows the rows", func(t *testing.T) {
		classes, ops := inventoryClassTable(), inventoryOpTable()
		golden(t, "caller_inventory.golden", classes+"\n"+ops)
		doc, err := os.ReadFile(inventoryDoc)
		if err != nil {
			t.Fatal(err)
		}
		for name, table := range map[string]string{"class": classes, "operation": ops} {
			if !strings.Contains(string(doc), table) {
				t.Errorf("%s does not show the %s table of the rows; copy it from testdata/caller_inventory.golden", inventoryDoc, name)
			}
		}
	})
}

// checkCallerRow reports every fact of r that is missing or does not fit the
// catalog.
func checkCallerRow(t *testing.T, r OpCallers) {
	t.Helper()
	if len(r.Classes) == 0 || !slices.IsSorted(r.Classes) || len(slices.Compact(slices.Clone(r.Classes))) != len(r.Classes) {
		t.Errorf("%s: the classes %v are empty, not sorted or repeated", r.Op, r.Classes)
	}
	for _, c := range r.Classes {
		if !slices.ContainsFunc(CallerClasses(), func(f CallerClassFacts) bool { return f.Class == c }) {
			t.Errorf("%s: unknown class %q", r.Op, c)
		}
	}
	if !knownRuleFlag(r.Flag) || !knownCallResource(r.Resource) || !knownTargetSource(r.Target) || !knownEnforcement(r.Enforcement) {
		t.Errorf("%s: a fact has no known value: %+v", r.Op, r)
	}
	if r.MaxArgs <= 0 || r.MaxArgs > proto.StreamFrameLimit || r.MaxArgs%1024 != 0 {
		t.Errorf("%s: max arguments %d is not a bound in KiB up to the frame limit", r.Op, r.MaxArgs)
	}
	if !slices.IsSorted(r.HubMembers) {
		t.Errorf("%s: the Hub members %v are not sorted", r.Op, r.HubMembers)
	}
	// The map decision of a target assumes one target Worker per request.
	if r.SeveralWorkers {
		t.Errorf("%s: one call reaches several Workers", r.Op)
	}
	if r.HubAnswers != (r.Enforcement == EnforceHub) {
		t.Errorf("%s: the Hub answers it (%t) but the enforcement point is %s", r.Op, r.HubAnswers, r.Enforcement)
	}
	if r.HubAnswers && len(r.HubMembers) > 0 {
		t.Errorf("%s: the Hub answers it, so it sets no member for a target", r.Op)
	}
	if r.TwoEnds && (r.Enforcement != EnforceFileEnd || r.HubAnswers) {
		t.Errorf("%s: an operation with two ends is a transfer that a file end decides", r.Op)
	}
	inner := r.Resource == CallResourceInner || r.Target == TargetFromInner || r.Enforcement == EnforceInner
	if inner && (r.Op != proto.OpMasterCallV1 || r.Resource != CallResourceInner || r.Target != TargetFromInner || r.Enforcement != EnforceInner) {
		t.Errorf("%s: only the master lane envelope has the facts of its inner operation", r.Op)
	}
	if r.Target == TargetFromTarget && r.Resource != CallResourceSession {
		t.Errorf("%s: a target names a session", r.Op)
	}
	op, ok := Lookup(r.Op)
	if !ok {
		if !slices.Contains([]string{proto.OpLocalAuditV1, proto.OpDiagReportV1, proto.OpMasterCallV1, OpTargetResolve, proto.OpAppJobV1}, r.Op) {
			t.Errorf("%s is neither in the catalog nor a call operation outside it", r.Op)
		}
		return
	}
	fields := jsonFields(op.Args)
	for _, m := range r.HubMembers {
		if _, ok := fields[m]; !ok {
			t.Errorf("%s: the Hub member %s is no member of %s", r.Op, m, op.Args.Name())
		}
	}
	switch r.Target {
	case TargetFromTarget:
		if _, ok := fields["target"]; !ok {
			t.Errorf("%s: the target Worker comes from a target member that %s does not have", r.Op, op.Args.Name())
		}
	case TargetFromWorkerID:
		if _, ok := fields["worker_id"]; !ok {
			t.Errorf("%s: the target Worker comes from a worker_id member that %s does not have", r.Op, op.Args.Name())
		}
	}
	// The flag a calling Worker needs at the target follows from the action
	// of the op; an op that no Worker receives reads none at a target.
	want := FlagNone
	switch {
	case r.HubAnswers:
	case op.Actions.Permits(ActionFileWrite):
		want = FlagFilesPush
	case op.Actions.Permits(ActionFileRead):
		want = FlagFilesPull
	case op.Actions.Permits(ActionAppInstall):
		want = FlagAppsInstall
	case op.Name == OpSendText || op.Name == OpSendKeys:
		want = FlagCommandShell
	}
	if r.Flag != want {
		t.Errorf("%s: flag %q, want %q", r.Op, r.Flag, want)
	}
}

func knownCallerPath(p CallerPath) bool {
	return slices.Contains([]CallerPath{PathREST, PathCallStream, PathMasterLane, PathHub}, p)
}

func knownCallerDevice(d CallerDevice) bool {
	return slices.Contains([]CallerDevice{DeviceNone, DeviceCallingWorker, DeviceHub}, d)
}

func knownOriginSource(s OriginSource) bool {
	return slices.Contains([]OriginSource{SourceNone, SourceCaller, SourceReceiver}, s)
}

func knownRuleKind(k RuleKind) bool {
	return slices.Contains([]RuleKind{RuleUser, RuleAPIKey, RuleOwnWorker, RuleNomination, RuleBoundNomination,
		RuleAcceptanceFlags, RuleDirectGrant, RulePinnedGrant, RuleHub}, k)
}

func knownRuleFlag(f RuleFlag) bool {
	return slices.Contains([]RuleFlag{FlagNone, FlagCommandShell, FlagFilesPull, FlagFilesPush, FlagAppsInstall}, f)
}

func knownCallResource(r CallResource) bool {
	return slices.Contains([]CallResource{CallResourceSession, CallResourceWorker, CallResourceCaller,
		CallResourceWorkers, CallResourceDesktop, CallResourceInner}, r)
}

func knownTargetSource(s TargetSource) bool {
	return slices.Contains([]TargetSource{TargetFromTarget, TargetFromWorkerID, TargetFromRequest, TargetFromCaller,
		TargetFromTransfer, TargetFromNone, TargetFromInner}, s)
}

func knownEnforcement(e EnforcementPoint) bool {
	return slices.Contains([]EnforcementPoint{EnforceOpServer, EnforceFileEnd, EnforceHub, EnforceInner}, e)
}

// inventoryClassTable renders the caller classes as the Markdown table of the
// inventory document.
func inventoryClassTable() string {
	var b strings.Builder
	b.WriteString("| Class | Path | Device | Origin | Source Worker | Source proof | Rules |\n")
	b.WriteString("|---|---|---|---|---|---|---|\n")
	for _, c := range CallerClasses() {
		rules := make([]string, len(c.Rules))
		for i, k := range c.Rules {
			rules[i] = string(k)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
			c.Class, c.Path, c.Device, c.Origin, c.Source, orDash(c.Proof), strings.Join(rules, ", "))
	}
	return b.String()
}

// inventoryOpTable renders the rows as the Markdown table of the inventory
// document.
func inventoryOpTable() string {
	var b strings.Builder
	b.WriteString("| Operation | Classes | Flag | Resource | Target Worker from | Hub members | Hub answers | Two ends | Several Workers | Max arguments | Enforcement |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	yesNo := func(v bool) string {
		if v {
			return "yes"
		}
		return "no"
	}
	for _, r := range CallerInventory() {
		classes := make([]string, len(r.Classes))
		for i, c := range r.Classes {
			classes[i] = string(c)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %d KiB | %s |\n",
			r.Op, strings.Join(classes, " "), orDash(string(r.Flag)), r.Resource, r.Target, orDash(strings.Join(r.HubMembers, ", ")),
			yesNo(r.HubAnswers), yesNo(r.TwoEnds), yesNo(r.SeveralWorkers), r.MaxArgs>>10, r.Enforcement)
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
