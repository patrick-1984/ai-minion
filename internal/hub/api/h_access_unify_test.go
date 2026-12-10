package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// ownersCase: wb-3 on work holds no grant; linux-pc is online, shares no
// session and has the people switch on (the case of 2026-12-10); phone is
// offline.
func ownersCase() AccessFacts {
	all := ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	none := ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeNone}}
	return AccessFacts{
		Now: 1000,
		Workers: []AccessWorker{
			{ID: "work", Name: "work", Owner: "dana", OwnerID: "u-dana", OwnerActive: true, Online: true, AgentOnly: true, Sessions: []string{"wb-3", "boss"}},
			{ID: "linux", Name: "linux-pc", Owner: "dana", OwnerID: "u-dana", OwnerActive: true, Online: true, AgentOnly: true, Sessions: []string{"shell"}},
			{ID: "phone", Name: "phone", Owner: "dana", OwnerID: "u-dana", OwnerActive: true, Online: false, AgentOnly: true},
		},
		Shares:  map[string]ops.ShareDecl{"work": all, "linux": none, "phone": all},
		Control: map[string]store.WorkerControlRow{},
		Admins:  map[string]bool{},
	}
}

// The owner's case: both blockers are named (no grant, shares no session),
// the Workers pass, and the people switch is a note about persons.
func TestAccessExplainOwnersCaseNamesEveryBlocker(t *testing.T) {
	f := ownersCase()
	ex, ok := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux"})
	if !ok {
		t.Fatal("not answered")
	}
	byID := map[string]ops.AccessCheck{}
	for _, c := range ex.Checks {
		byID[c.ID] = c
	}
	if g := byID[ops.AccessCheckGrant]; g.State != ops.AccessCheckFail || g.Code != ops.AccessCodeNoGrant ||
		!strings.Contains(g.Text, "no grant covers linux-pc for wb-3 (wb-3 holds no grant at all)") || g.Fix != accessFixAdd {
		t.Errorf("grant = %+v", g)
	}
	if s := byID[ops.AccessCheckSharing]; s.State != ops.AccessCheckFail || s.Code != ops.AccessCodeNoSharedSession ||
		!strings.Contains(s.Text, "linux-pc shares no session") || s.Fix != "/workers/linux" {
		t.Errorf("sharing = %+v", s)
	}
	if w := byID[ops.AccessCheckWorkers]; w.State != ops.AccessCheckPass {
		t.Errorf("workers = %+v", w)
	}
	if p := byID[ops.AccessCheckPeople]; p.State != ops.AccessCheckInfo || p.Code != ops.AccessCodePeopleOn || !strings.Contains(p.Text, "not about wb-3") {
		t.Errorf("people = %+v", p)
	}
	if byID[ops.AccessCheckAuthority].State != ops.AccessCheckSkip || ex.InEffect != "" || len(ex.Grants) != 0 {
		t.Errorf("explain = %+v", ex)
	}
	// An offline Worker: what it shares is unknown, not "none".
	ex, _ = AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "phone"})
	for _, c := range ex.Checks {
		if c.ID == ops.AccessCheckSharing && (c.State != ops.AccessCheckUnknown || c.Code != ops.AccessCodeShareUnknown) {
			t.Errorf("sharing of an offline Worker = %+v", c)
		}
	}
	// Another owner's viewer is not answered.
	if _, ok := AccessExplain(f, "u-other", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux"}); ok {
		t.Error("a viewer who owns neither end is answered")
	}
	// A grant with Install apps to a Worker that shares nothing: the note.
	f.Grants = []store.SessionGrantRow{{ID: "g-apps", SourceScope: store.GrantSourceSession, SourceWorkerID: "work", SourceSession: "wb-3",
		TargetWorkerID: "linux", Level: 3, Authority: store.GrantAuthorityOwner, GrantedBy: "u-dana", SourceOwnerID: "u-dana",
		TargetOwnerID: "u-dana", AppsInstall: true}}
	ex, _ = AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux"})
	if len(ex.Grants) != 1 || ex.Grants[0].BlockedBy != ops.AccessBlockedNotShared || len(ex.Notes) != 1 || !strings.Contains(ex.Notes[0], "Install apps") {
		t.Errorf("apps grant to a Worker that shares nothing: %+v", ex)
	}
}

// Overlapping grants: a Claimed View grant, a grant tied to a terminal and a
// pipe grant cover one pair; Why? lists each with what it gives by itself, so
// it is plain what survives the revoke of one.
func TestAccessExplainListsEveryCoveringGrant(t *testing.T) {
	f := ownersCase()
	f.Shares["linux"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	base := store.SessionGrantRow{SourceScope: store.GrantSourceSession, SourceWorkerID: "work", SourceSession: "wb-3",
		TargetWorkerID: "linux", Authority: store.GrantAuthorityOwner, GrantedBy: "u-dana", SourceOwnerID: "u-dana", TargetOwnerID: "u-dana"}
	view, tied, pipe := base, base, base
	view.ID, view.Level, view.TargetSession = "g-view", 1, "shell"
	tied.ID, tied.Level, tied.SourceIncarnation = "g-tied", 3, "inc-1"
	pipe.ID, pipe.Level, pipe.Pipe, pipe.ConvertedFrom = "g-pipe", 3, true, store.GrantConvertedFromMaster
	f.Grants = []store.SessionGrantRow{view, tied, pipe}
	f.Leases = map[[3]string]bool{{"work", "wb-3", "inc-1"}: true}
	args := ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux", TargetSession: "shell"}
	ex, ok := AccessExplain(f, "u-dana", false, args)
	if !ok || ex.InEffect != ops.AccessLevelControl || ex.Via != "g-pipe" || len(ex.Grants) != 3 {
		t.Fatalf("explain = %+v", ex)
	}
	got := map[string]ops.AccessGrantReach{}
	for _, g := range ex.Grants {
		got[g.ID] = g
	}
	if g := got["g-view"]; g.InEffect != ops.AccessLevelView || g.Proof != ops.AccessProofClaimed || g.Serves != "read" {
		t.Errorf("view = %+v", g)
	}
	if g := got["g-tied"]; g.InEffect != ops.AccessLevelMessage || g.Proof != ops.AccessProofVerified || !strings.Contains(g.Serves, "list, read and prompts") {
		t.Errorf("tied = %+v", g)
	}
	if g := got["g-pipe"]; g.InEffect != ops.AccessLevelControl || !g.Pipe || g.ConvertedFrom != "master" || !strings.Contains(g.Serves, "pipe") {
		t.Errorf("pipe = %+v", g)
	}
	// Revoke the pipe grant: the tied grant keeps Message for its terminal,
	// the View grant keeps View; the matrix and Why? agree.
	f.Grants = []store.SessionGrantRow{view, tied}
	ex, _ = AccessExplain(f, "u-dana", false, args)
	if ex.InEffect != ops.AccessLevelMessage || len(ex.Grants) != 2 {
		t.Errorf("after the revoke of the pipe grant: %+v", ex)
	}
	m := AccessMatrix(f, "u-dana", false, "")
	if len(m.Cells) != 1 || m.Cells[0].InEffect != ops.AccessLevelMessage || m.Sources[0].Master {
		t.Errorf("matrix = %+v", m)
	}
	// The terminal is gone: the tied grant says so, the View grant remains.
	f.Leases = nil
	ex, _ = AccessExplain(f, "u-dana", false, args)
	if ex.InEffect != ops.AccessLevelView {
		t.Errorf("without the terminal: %+v", ex)
	}
	for _, g := range ex.Grants {
		if g.ID == "g-tied" && g.BlockedBy != ops.AccessBlockedSourceIncarnation {
			t.Errorf("tied grant without its terminal = %+v", g)
		}
	}
}

// The details of a failed conversion name Workers and sessions of every
// owner: only an administrator reads them in the matrix.
func TestAccessMatrixOldRulesDetailsForAdministratorsOnly(t *testing.T) {
	f := ownersCase()
	f.OldRules = "the conversion to grants did not pass its check and was not committed: w1:secret -> w9:other: old [read], new []"
	if res := AccessMatrix(f, "u-dana", false, ""); strings.Contains(res.OldRules, "secret") || !strings.Contains(res.OldRules, "did not pass its check") {
		t.Errorf("owner sees %q", res.OldRules)
	}
	if res := AccessMatrix(f, "u-root", true, ""); !strings.Contains(res.OldRules, "secret") {
		t.Errorf("administrator sees %q", res.OldRules)
	}
	f.OldRules = "the conversion to grants was deferred by the operator (MINION_ACCESS_CONVERSION=defer)"
	if res := AccessMatrix(f, "u-dana", false, ""); res.OldRules != f.OldRules {
		t.Errorf("deferred, owner sees %q", res.OldRules)
	}
}

// Why? keeps every layer of each grant, and does not take a share rule as
// proof that a source session exists; the matrix skips the master reach that
// a Hub on the old rules skips after a restore; a View grant tied to a
// terminal serves list and read only, and the app note is for grants by name.
func TestAccessExplainGateFixesOfSliceC(t *testing.T) {
	f := ownersCase()
	f.Shares["linux"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	past := int64(500)
	g := store.SessionGrantRow{ID: "g-1", SourceScope: store.GrantSourceSession, SourceWorkerID: "work", SourceSession: "wb-3",
		TargetWorkerID: "linux", Level: 3, Authority: store.GrantAuthorityAdmin, GrantedBy: "u-root", SourceOwnerID: "u-dana",
		TargetOwnerID: "u-dana", SuspendedAt: &past, ExpiresAt: &past}
	f.Grants = []store.SessionGrantRow{g}
	ex, _ := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux", TargetSession: "shell"})
	if len(ex.Grants) != 1 || !slices.Contains(ex.Grants[0].Blockers, ops.AccessBlockedSuspended) || !slices.Contains(ex.Grants[0].Blockers, ops.AccessBlockedExpired) {
		t.Errorf("blockers of a suspended and expired grant = %+v", ex.Grants)
	}
	for _, c := range ex.Checks {
		if c.ID == ops.AccessCheckTime && !strings.Contains(c.Text, "also expired") {
			t.Errorf("time = %+v", c)
		}
	}

	// A Worker-wide grant and a session name that the Worker does not list.
	wide := store.SessionGrantRow{ID: "g-wide", SourceScope: store.GrantSourceWorker, SourceWorkerID: "work", TargetWorkerID: "linux",
		Level: 3, Authority: store.GrantAuthorityOwner, GrantedBy: "u-dana", SourceOwnerID: "u-dana", TargetOwnerID: "u-dana"}
	f.Grants = []store.SessionGrantRow{wide}
	if ex, _ := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "gone", TargetWorkerID: "linux", TargetSession: "shell"}); ex.InEffect != "" || len(ex.Grants) != 0 {
		t.Errorf("a gone source session under a Worker-wide grant: %+v", ex)
	}
	if ex, _ := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux", TargetSession: "shell"}); ex.InEffect != ops.AccessLevelControl {
		t.Errorf("a listed source session under a Worker-wide grant: %+v", ex)
	}

	// A tied View grant: list and read; a tied apps grant: no app note.
	tied := g
	tied.ID, tied.SuspendedAt, tied.ExpiresAt, tied.SourceIncarnation, tied.Level = "g-tied", nil, nil, "inc-1", 1
	if s := accessServes(tied); s != "list and read (the verified path of one terminal)" {
		t.Errorf("tied view serves %q", s)
	}
	tied.Level, tied.AppsInstall, tied.TargetSession = 3, true, ""
	f.Grants = []store.SessionGrantRow{tied}
	f.Shares["linux"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeNone}}
	if ex, _ := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux"}); len(ex.Notes) != 0 {
		t.Errorf("app note for a tied grant: %+v", ex.Notes)
	}
}

// The matrix of a Hub on the old rules skips a master pair whose converted
// grant was revoked (after a restore), as dispatch does.
func TestAccessMatrixSkipsWithdrawnMasterPairs(t *testing.T) {
	f := accessFixture("u-admin", "u-alice", "u-bob")
	f.Now = 1000
	before := accessCells(AccessMatrix(f, "u-admin", true, ""))
	if _, ok := before["B:lead>C:c1"]; !ok {
		t.Fatalf("fixture: %v", before)
	}
	f.Withdrawn = store.ConvertWithdrawn{Pairs: []store.GrantPair{{SourceWorkerID: "B", SourceSession: "lead", TargetWorkerID: "C"}}}
	after := accessCells(AccessMatrix(f, "u-admin", true, ""))
	if _, ok := after["B:lead>C:c1"]; ok {
		t.Errorf("the withdrawn pair is still shown: %v", after)
	}
	if _, ok := after["A:boss>C:c1"]; !ok {
		t.Errorf("another master lost its reach: %v", after)
	}
}

// A grant whose target session is not listed names that beside its own
// layers (the blockers are computed after the target is checked).
func TestAccessExplainBlockersIncludeAMissingTarget(t *testing.T) {
	f := ownersCase()
	f.Shares["linux"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	past := int64(500)
	f.Grants = []store.SessionGrantRow{{ID: "g-1", SourceScope: store.GrantSourceSession, SourceWorkerID: "work", SourceSession: "wb-3",
		TargetWorkerID: "linux", TargetSession: "gone", Level: 3, Authority: store.GrantAuthorityOwner, GrantedBy: "u-dana",
		SourceOwnerID: "u-dana", TargetOwnerID: "u-dana", SuspendedAt: &past}}
	ex, _ := AccessExplain(f, "u-dana", false, ops.AccessExplainArgs{SourceWorkerID: "work", SourceSession: "wb-3", TargetWorkerID: "linux", TargetSession: "gone"})
	if len(ex.Grants) != 1 || !slices.Contains(ex.Grants[0].Blockers, ops.AccessBlockedSuspended) || !slices.Contains(ex.Grants[0].Blockers, ops.AccessBlockedNotShared) {
		t.Fatalf("blockers = %+v", ex.Grants)
	}
}

// A grant from every shared session of a Worker, and one from everyone, are
// cells of the matrix for each session they cover now (the rows of the
// Grants list read their effect there); a session they cover on no target is
// no row.
func TestAccessMatrixListsWorkerWideAndEveryoneSources(t *testing.T) {
	f := ownersCase()
	f.Shares["linux"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	f.Admins["u-root"] = true
	f.Grants = []store.SessionGrantRow{
		{ID: "g-wide", SourceScope: store.GrantSourceWorker, SourceWorkerID: "work", TargetWorkerID: "linux", Level: 3,
			Authority: store.GrantAuthorityOwner, GrantedBy: "u-dana", SourceOwnerID: "u-dana", TargetOwnerID: "u-dana"},
		{ID: "g-every", SourceScope: store.GrantSourceEveryone, TargetWorkerID: "work", TargetSession: "boss", Level: 1,
			Authority: store.GrantAuthorityAdmin, GrantedBy: "u-root", TargetOwnerID: "u-dana"},
	}
	m := AccessMatrix(f, "u-dana", true, "")
	via := map[string][]string{}
	for _, c := range m.Cells {
		s, tg := m.Sources[c.Source], m.Targets[c.Target]
		via[c.Via] = append(via[c.Via], s.WorkerID+":"+s.Session+">"+tg.WorkerID+":"+tg.Session+"="+c.InEffect)
	}
	if got := strings.Join(via["g-wide"], ","); got != "work:boss>linux:shell=control,work:wb-3>linux:shell=control" {
		t.Errorf("g-wide cells = %q", got)
	}
	if got := strings.Join(via["g-every"], ","); got != "linux:shell>work:boss=view" {
		t.Errorf("g-every cells = %q", got)
	}
	for _, s := range m.Sources {
		if s.WorkerID == "phone" {
			t.Errorf("an offline Worker's sessions are rows: %+v", m.Sources)
		}
	}
}
