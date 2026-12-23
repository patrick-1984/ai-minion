package web

// Access > Grants (session grants): which sessions may reach which sessions
// of another Worker, at which level, and with which of the three boxes
// (receive files, send files, install apps). The list comes from grant_list;
// every row action is one small form whose answer is the row as the Hub has
// it now (never optimistic), with a status line inside the row. Adding grants
// is one form in a dialog, saved with one button: From (one session, every
// shared session on a Worker, or everyone), To (several sessions, or every
// shared session on one Worker), the access and its boxes. The operations
// decide what a user sees and may change; this page only hides what cannot
// work.
// Design: docs/minion-session-grants/DESIGN.md 11.3 and 11.5.

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const pathAccessGrants = "/access/grants"

// grantsChangedEvent asks the list to reload itself from the Hub.
const grantsChangedEvent = "grants-changed"

const grantConflictText = "Changed by someone else. This is the current state."

// grantUnconfirmedEvent tells the page that the row of one grant may no
// longer show what the Hub has: its controls stay off until the list reloads.
const grantUnconfirmedEvent = "grant-unconfirmed"

// GrantsPage is what access_grants.html sees as .Data.
type GrantsPage struct {
	Rows  []GrantRow
	Admin bool
	// Sources are the Workers a grant may start from (the caller's own for a
	// non-administrator); Targets are every Worker the caller sees.
	Sources []GrantWorkerOption
	Targets []GrantWorkerOption
	// Worker limits the list to the grants that touch one Worker (?worker=);
	// WorkerName names it for the "Showing grants of" line.
	Worker, WorkerName string
	// SourceWorker and SourceSession preselect the one source session of the
	// Add form (?from=<worker id>|<session>); the form then opens by itself.
	SourceWorker, SourceSession string
	// ToWorker preselects one target Worker of the Add form (?to=<worker
	// id>, "Add access to X"); the form then opens by itself.
	ToWorker string
	// Converted is true when the Hub runs on the one access model: the pipe
	// box exists only there.
	Converted bool
	// Error says that the grants could not be read.
	Error string
}

// ListURL is the address the list reloads itself from: it keeps the Worker
// filter of the page.
func (p GrantsPage) ListURL() string {
	if p.Worker == "" {
		return pathAccess
	}
	return pathAccess + "?worker=" + url.QueryEscape(p.Worker)
}

// OpenAdd is true when the page was asked to open the Add form with a source
// or a target.
func (p GrantsPage) OpenAdd() bool {
	return p.SourceWorker != "" && p.SourceSession != "" || p.ToWorker != ""
}

// GrantWorkerOption is one Worker of the Add dialog with the sessions it
// shares now.
type GrantWorkerOption struct {
	ID, Name, Owner string
	Sessions        []string
	// Codes are the session codes ("5-667") of Sessions, by name.
	Codes map[string]string
	// Android is true for the Minion Android app: Install apps is offered
	// for its sessions only.
	Android bool
	// Online is false while the Worker is not connected. Known is false
	// while what it shares is not known (offline).
	Online, Known bool
	// NoSessions is true when it shares nothing only because no session
	// runs on it yet (ops.AccessWorkerFacts.NoSessions).
	NoSessions bool
}

// SharesText is what the Worker shares now, beside its name in the To list.
func (o GrantWorkerOption) SharesText() string {
	switch n := len(o.Sessions); {
	case !o.Known:
		return "(offline: what it shares is not known)"
	case n == 0 && o.NoSessions:
		return "(no session yet !)"
	case n == 0:
		return "(shares 0 sessions !)"
	case n == 1:
		return "(shares 1 session)"
	default:
		return "(shares " + strconv.Itoa(n) + " sessions)"
	}
}

// SessionLabel is a session as the pickers show it: its code, then its name.
func (o GrantWorkerOption) SessionLabel(name string) string {
	if c := o.Codes[name]; c != "" {
		return c + " · " + name
	}
	return name
}

// GrantRow is one grant of the table.
type GrantRow struct {
	ops.Grant
	// Admin is true when the viewer is an administrator: Approve and the
	// History link are offered.
	Admin bool
	// Viewer and ViewerID name the viewer (the user acted as, for an
	// administrator acting as a user): CanEdit and CanRevoke read them.
	Viewer, ViewerID string
	// DecidedBy is the name of the user in GrantedBy; empty when the viewer
	// cannot know it (the id is shown then).
	DecidedBy string
	// Gone is true when the grant is no longer listed (after a revoke).
	Gone  bool
	Saved string
	Error string
	// Effect is what the access matrix says about the pair of this grant.
	Effect GrantEffect
	// Confirm is the sentence of the second step of a change that widens
	// access; ConfirmLevel is the level it would set and ConfirmFlags the
	// boxes sent with it.
	Confirm      string
	ConfirmLevel string
	ConfirmFlags *grantFlags
	// ConfirmUntil and ConfirmNote are the Until choice and the note of
	// Edit, carried to the second step (empty: keep).
	ConfirmUntil string
	ConfirmNote  *string
	// TargetAndroid is true when the target Worker is the Minion Android
	// app: Edit offers Install apps.
	TargetAndroid bool
	// Converted is true when the Hub runs on the one access model.
	Converted bool
	// TargetShares is what the target Worker shares now; TargetKnown is
	// false while it is offline or not visible.
	TargetShares int
	TargetKnown  bool
	// TieAll are the grants of the same source session, shown in the same
	// list, that the viewer may tie to the terminal running now in one step,
	// each at the revision the list shows (this row's own included).
	// TieShown is set when the list shows the grants of one Worker only: the
	// button then says that it ties only the grants shown.
	TieAll   []ops.GrantRevisionRef
	TieShown bool
}

// Imported is true for a grant the conversion of a master session wrote.
func (g GrantRow) Imported() bool { return g.ConvertedFrom == "master" }

// ImportedText says where an imported grant comes from and who it stands on.
func (g GrantRow) ImportedText() string {
	who := g.DecidedBy
	if who == "" {
		who = "another user"
	}
	s := "Imported from Minion control"
	if g.Revision == 1 && !g.UpdatedAt.IsZero() {
		s += " on " + g.UpdatedAt.Time().Format("2 Jan 2006")
	}
	if g.Authority == ops.GrantAuthorityAdmin {
		return s + "; it stands on " + who + "'s administrator role."
	}
	return s + "; it stands on " + who + ", who owns both Workers."
}

// OffersPipe is true when Edit shows the pipe box: an administrator, on a
// converted Hub, for a grant from one session that is not tied.
func (g GrantRow) OffersPipe() bool {
	return g.Admin && g.Converted && g.SourceScopeKey() == ops.GrantSourceSession && !g.Verified() && !g.Masked()
}

// TerminalGone is true for a grant tied to a terminal that is not running,
// as grant_list reports it (terminal_running), whatever cell of the matrix
// the grant is credited with.
func (g GrantRow) TerminalGone() bool {
	// The Hub gives the state of the terminal only to a viewer who sees the
	// source session: for anyone else it is unknown, not gone.
	return g.Verified() && !g.TerminalRunning && !g.SourceMasked
}

// CanTie is true when the row offers "Tie to the terminal running now": a
// tied grant whose terminal is gone while another prepared terminal of its
// source session runs (terminal_ready), for an administrator or the owner of
// both Workers (the rule of grant_bind).
func (g GrantRow) CanTie() bool {
	return g.TerminalGone() && g.TerminalReady && !g.IsSuspended() && g.mayTie()
}

// TieAllCount is the number of grants "Tie all" ties; TieAllRefs are the
// grant ids with the revisions the list shows, as the form sends them.
func (g GrantRow) TieAllCount() int { return len(g.TieAll) }

func (g GrantRow) TieAllRefs() []string {
	out := make([]string, 0, len(g.TieAll))
	for _, ref := range g.TieAll {
		out = append(out, ref.ID+"@"+strconv.FormatUint(ref.IfRevision, 10))
	}
	return out
}

func (g GrantRow) mayTie() bool {
	return !g.Masked() && (g.Admin || g.Viewer != "" && g.SourceOwner == g.Viewer && g.TargetOwner == g.Viewer)
}

// Warnings are the sentences of the row that say why it may give nothing.
func (g GrantRow) Warnings() []string {
	var out []string
	switch {
	case g.TerminalGone() && g.TerminalReady:
		out = append(out, "This grant works only from one terminal, which is not running. Tie it to the terminal running now, or revoke it.")
	case g.TerminalGone():
		out = append(out, "This grant works only from one terminal, which is not running, and no other prepared terminal of "+g.SourceSession+" runs now. Once one runs it can be tied to it; or revoke the grant.")
	}
	if g.TargetSession == "" && g.TargetKnown && g.TargetShares == 0 && g.TargetAndroid {
		out = append(out, g.TargetWorker()+" shares no terminal sessions now. The grant reaches a terminal once the Worker shares it.")
	} else if g.TargetSession == "" && g.TargetKnown && g.TargetShares == 0 {
		out = append(out, g.TargetWorker()+" shares no session now: this grant reaches nothing until it shares one.")
	}
	if g.IsSuspended() && g.SuspendCause == "converted_owner_rule" {
		out = append(out, "Imported from Minion control, where it gave nothing (the owner of the source Worker may not reach this Worker): an administrator approves or revokes it.")
	}
	return out
}

// OffersApps is true when Edit shows the Install apps box: on an Android
// target, or when the grant has it on.
func (g GrantRow) OffersApps() bool { return g.TargetAndroid || g.AppsInstall }

// Permissions are the enabled boxes of the grant in words.
func (g GrantRow) Permissions() []string {
	var out []string
	if g.FilesPull {
		out = append(out, "Receive files")
	}
	if g.FilesPush {
		out = append(out, "Send files")
	}
	if g.AppsInstall {
		out = append(out, "Install apps on "+g.TargetWorker())
	}
	if g.Pipe {
		out = append(out, "Pipe")
	}
	return out
}

// SourceScopeKey is the source scope, "session" for a grant of an older Hub.
func (g GrantRow) SourceScopeKey() string {
	if g.SourceScope == "" {
		return ops.GrantSourceSession
	}
	return g.SourceScope
}

// SourceText is the source of the grant in words.
func (g GrantRow) SourceText() string {
	switch g.SourceScopeKey() {
	case ops.GrantSourceEveryone:
		return "Everyone"
	case ops.GrantSourceWorker:
		return "every shared session on " + g.SourceWorker()
	}
	return g.SourceSession
}

// GrantEffect is the result of a grant as the access matrix has it: the
// stored state of a grant alone never says that it works.
type GrantEffect struct {
	// Known is false when the matrix could not be read or has no such pair.
	Known bool
	// Level is the level that works now; empty while a layer blocks it.
	Level string
	// BlockedBy is the first failing layer (ops.AccessBlocked...).
	BlockedBy string
	// Reached of Covered target sessions work now (a wildcard grant covers
	// several).
	Reached, Covered int
}

// EffectLabel is the level in effect, with the count for a wildcard grant
// that reaches only some of the sessions it covers.
func (g GrantRow) EffectLabel() string {
	l := grantLevelLabel(g.Effect.Level)
	if g.Effect.Covered > 1 {
		return l + " on " + strconv.Itoa(g.Effect.Reached) + " of " + strconv.Itoa(g.Effect.Covered) + " sessions"
	}
	return l
}

// BlockedText names the blocking layer for people.
func (g GrantRow) BlockedText() string { return accessBlockText(g.Effect.BlockedBy) }

// CanEdit is the one rule of who may change the level of a grant, for the
// row and for the handler alike (the Hub's rule of grant_set): an
// administrator, or the owner of both Workers of a grant of owner authority.
func (g GrantRow) CanEdit() bool {
	if g.Masked() {
		return false
	}
	if g.Admin {
		return true
	}
	return g.Authority == ops.GrantAuthorityOwner && g.Viewer != "" && g.SourceOwner == g.Viewer && g.TargetOwner == g.Viewer
}

// CanRevoke is the one rule of who may revoke a grant: an administrator, the
// owner of either Worker, and the person who decided the grant (the Hub lets
// them withdraw it).
func (g GrantRow) CanRevoke() bool {
	if g.Admin {
		return true
	}
	if g.Viewer != "" && (g.SourceOwner == g.Viewer || g.TargetOwner == g.Viewer) {
		return true
	}
	return g.ViewerID != "" && g.GrantedBy == g.ViewerID
}

// CanBeShell is true for a grant whose target may be marked as a command
// shell of its source (A116): Control from one named session on one named
// session.
func (g GrantRow) CanBeShell() bool {
	return g.Level == ops.GrantLevelControl && g.TargetSession != "" && !g.TargetMasked && g.SourceScopeKey() == ops.GrantSourceSession
}

// ShellText explains a command shell mark on the row.
func (g GrantRow) ShellText() string {
	return "Command shell: typing here from " + g.SourceSession + " is allowed without force. Every other check still applies."
}

// WhyURL is the Why? answer of the grant's pair: its named source session
// and its target session, or the whole target Worker. Empty for a source of
// a whole Worker or everyone, and where the viewer does not see both ends.
func (g GrantRow) WhyURL() string {
	if g.SourceScopeKey() != ops.GrantSourceSession {
		return ""
	}
	return whyViewer{Admin: g.Admin, User: g.Viewer}.whyLink(
		whyEnd{WorkerID: g.SourceWorkerID, Session: g.SourceSession, Owner: g.SourceOwner, Masked: g.SourceMasked},
		whyEnd{WorkerID: g.TargetWorkerID, Session: g.TargetSession, Owner: g.TargetOwner, Masked: g.TargetMasked})
}

// Masked is true when the grant names a session the viewer may not see: the
// row shows the name as the Hub gives it and offers nothing but Revoke.
func (g GrantRow) Masked() bool { return g.SourceMasked || g.TargetMasked }

// TargetText is the target of the grant in words.
func (g GrantRow) TargetText() string {
	if g.TargetSession == "" {
		return "every shared session on " + g.TargetWorker()
	}
	return g.TargetSession
}

func (g GrantRow) SourceWorker() string {
	if g.SourceWorkerName != "" {
		return g.SourceWorkerName
	}
	return g.SourceWorkerID
}

func (g GrantRow) TargetWorker() string {
	if g.TargetWorkerName != "" {
		return g.TargetWorkerName
	}
	return g.TargetWorkerID
}

// StateKey is the state of the grant: the Hub's word, or the same derived
// from the row when an older Hub does not send it.
func (g GrantRow) StateKey() string {
	switch {
	case g.State != "":
		return g.State
	case g.Suspended:
		return ops.GrantStateSuspended
	case g.ExpiresAt != nil && !g.ExpiresAt.IsZero() && g.ExpiresAt.Time().Before(time.Now()):
		return ops.GrantStateExpired
	}
	return ops.GrantStateActive
}

// StateLabel is the stored state of the grant. "Active" is not "works now":
// the column "In effect" says that, from the access matrix.
func (g GrantRow) StateLabel() string {
	switch g.StateKey() {
	case ops.GrantStateSuspended:
		return "Suspended"
	case ops.GrantStateExpired:
		return "Expired"
	}
	return "Active"
}

func (g GrantRow) StateTone() string {
	switch g.StateKey() {
	case ops.GrantStateSuspended:
		return "danger"
	case ops.GrantStateExpired:
		return "warning"
	}
	return "info"
}

func (g GrantRow) IsSuspended() bool { return g.StateKey() == ops.GrantStateSuspended }

// Off is true for a grant that does not work now (suspended or expired).
func (g GrantRow) Off() bool { return g.StateKey() != ops.GrantStateActive }

// Between is true for a grant between Workers of two different owners.
func (g GrantRow) Between() bool {
	return g.SourceOwner != "" && g.TargetOwner != "" && g.SourceOwner != g.TargetOwner
}

func (g GrantRow) Verified() bool { return g.SourceProof == ops.GrantProofVerified }

func (g GrantRow) LevelLabel() string { return grantLevelLabel(g.Level) }

func (g GrantRow) AuthorityLabel() string {
	if g.Authority == ops.GrantAuthorityAdmin {
		return "administrator"
	}
	return "owner"
}

func (g GrantRow) UntilText() string {
	if g.ExpiresAt == nil || g.ExpiresAt.IsZero() {
		return "no end"
	}
	return g.ExpiresAt.Time().Format("2 Jan 2006")
}

// HasEnd is true for a grant with an end date.
func (g GrantRow) HasEnd() bool { return g.ExpiresAt != nil && !g.ExpiresAt.IsZero() }

// ExpiresAtValue is the end of the grant in the form the operations read, so
// that a change of the level keeps it.
func (g GrantRow) ExpiresAtValue() string {
	if g.ExpiresAt == nil || g.ExpiresAt.IsZero() {
		return ""
	}
	return g.ExpiresAt.Time().Format("2006-01-02T15:04:05.000Z")
}

// FilterText is what the filter box searches.
func (g GrantRow) FilterText() string {
	by := g.DecidedBy
	if by == "" {
		by = g.GrantedBy
	}
	return strings.Join([]string{g.SourceText(), g.SourceWorker(), g.SourceOwner, g.TargetSession, g.TargetWorker(), g.TargetOwner, g.Level, by}, " ")
}

// HistoryURL is the audit log of this grant (administrators only).
func (g GrantRow) HistoryURL() string { return pathAdminAudit + "?grant=" + url.QueryEscape(g.ID) }

func grantLevelLabel(level string) string {
	switch level {
	case ops.GrantLevelView:
		return "View"
	case ops.GrantLevelMessage:
		return "Message"
	case ops.GrantLevelControl:
		return "Control"
	}
	return level
}

var grantTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/_icons.html", "templates/_access_grants.html", "templates/_grant_row.html"))
})

// grantEffect looks a grant up in the access matrix. m is nil when the matrix
// could not be read. A suspended or expired grant is blocked whatever the
// matrix says. Only the cells the matrix credits to this grant (Via is its id)
// count: a cell of the same endpoints reached through another grant or a
// master says nothing about this one. An active grant without such a cell is
// "unknown".
func grantEffect(g GrantRow, m *ops.AccessMatrixResult) GrantEffect {
	switch g.StateKey() {
	case ops.GrantStateSuspended:
		return GrantEffect{Known: true, BlockedBy: ops.AccessBlockedSuspended}
	case ops.GrantStateExpired:
		return GrantEffect{Known: true, BlockedBy: ops.AccessBlockedExpired}
	}
	var e GrantEffect
	if m != nil && g.ID != "" {
		// What the grant gives by itself (v0.34.1): the cells name only the
		// grant that wins each pair.
		for _, ge := range m.Grants {
			if ge.ID != g.ID {
				continue
			}
			e = GrantEffect{Known: true, Level: ge.InEffect, BlockedBy: ge.BlockedBy, Reached: ge.Reached, Covered: ge.Covered}
			if e.Level != "" {
				e.BlockedBy = ""
				return e
			}
			if e.BlockedBy == "" {
				return GrantEffect{}
			}
			return e
		}
	}
	if m != nil && g.ID != "" && len(m.Grants) == 0 {
		// A Hub before v0.34.1 has no grant effects: the cells it credits
		// to this grant.
		for _, c := range m.Cells {
			if c.Via != g.ID || c.Source < 0 || c.Source >= len(m.Sources) || c.Target < 0 || c.Target >= len(m.Targets) {
				continue
			}
			e.Known = true
			e.Covered++
			if c.InEffect != "" {
				e.Reached++
				if ra, _ := ops.GrantLevelRank(c.InEffect); e.Level == "" || ra > grantRank(e.Level) {
					e.Level = c.InEffect
				}
			} else if e.BlockedBy == "" {
				e.BlockedBy = c.BlockedBy
			}
		}
	}
	if e.Level != "" {
		e.BlockedBy = ""
		return e
	}
	if !e.Known || e.BlockedBy == "" {
		// Nothing says that it works, and nothing names a blocking layer.
		return GrantEffect{}
	}
	return e
}

// grantEffectOfWorkers names the layer that blocks an active grant that the
// matrix credits with no cell, when the Workers say it: the target (or the
// source) Worker is offline, or the target Worker shares no session. Else
// the effect stays unknown.
func grantEffectOfWorkers(g GrantRow, facts map[string]ops.AccessWorkerFacts) GrantEffect {
	t, tok := facts[g.TargetWorkerID]
	s, sok := facts[g.SourceWorkerID]
	switch {
	case tok && !t.Online, g.SourceScopeKey() != ops.GrantSourceEveryone && sok && !s.Online:
		return GrantEffect{Known: true, BlockedBy: ops.AccessBlockedWorkerOffline}
	case tok && t.SharesKnown && (t.Shares == 0 || g.TargetSession != "" && !slices.Contains(t.Sessions, g.TargetSession)):
		return GrantEffect{Known: true, BlockedBy: ops.AccessBlockedNotShared}
	}
	return GrantEffect{}
}

func grantRank(level string) int {
	r, _ := ops.GrantLevelRank(level)
	return r
}

// grantUserNames maps the user ids of granted_by to names: the viewer's own,
// and for an administrator every user of users_list. A user who is no
// administrator cannot list users, so another decider keeps the id.
func grantUserNames(r *http.Request, c OpCaller, u pageUser, grants []ops.Grant) map[string]string {
	names := map[string]string{}
	if u.ID != "" && u.Username != "" {
		names[u.ID] = u.Username
	}
	if !u.Admin {
		return names
	}
	for _, g := range grants {
		if _, ok := names[g.GrantedBy]; g.GrantedBy != "" && !ok {
			var res ops.UsersListResult
			if err := c.CallOp(r, ops.OpUsersList, ops.UsersListArgs{}, &res); err == nil {
				for _, x := range res.Users {
					names[x.ID] = x.Username
				}
			}
			break
		}
	}
	return names
}

// grantRows lists the grants as rows; workerID limits them to one Worker.
func grantRows(r *http.Request, c OpCaller, u pageUser, workerID string) ([]GrantRow, error) {
	admin := u.Admin
	var res ops.GrantListResult
	if err := c.CallOp(r, ops.OpGrantList, ops.GrantListArgs{WorkerID: workerID}, &res); err != nil {
		return nil, err
	}
	// The matrix is the read model of "works now". Without it the rows say
	// "unknown" rather than claim an effect from the stored state.
	var matrix *ops.AccessMatrixResult
	if len(res.Grants) > 0 {
		var m ops.AccessMatrixResult
		if err := c.CallOp(r, ops.OpAccessMatrix, ops.AccessMatrixArgs{}, &m); err == nil {
			matrix = &m
		}
	}
	names := grantUserNames(r, c, u, res.Grants)
	_, workers := grantChoices(r, u, matrix)
	facts := map[string]ops.AccessWorkerFacts{}
	converted := false
	if matrix != nil {
		converted = matrix.Converted
		for _, w := range matrix.Workers {
			facts[w.WorkerID] = w
		}
	}
	rows := make([]GrantRow, 0, len(res.Grants))
	for _, g := range res.Grants {
		row := GrantRow{Grant: g, Admin: admin, Viewer: u.Username, ViewerID: u.ID, DecidedBy: names[g.GrantedBy], Converted: converted}
		if o, ok := findGrantWorker(workers, g.TargetWorkerID); ok {
			row.TargetAndroid = o.Android
		}
		if w, ok := facts[g.TargetWorkerID]; ok && w.SharesKnown {
			row.TargetShares, row.TargetKnown = w.Shares, true
		}
		row.Effect = grantEffect(row, matrix)
		if !row.Effect.Known && row.StateKey() == ops.GrantStateActive {
			row.Effect = grantEffectOfWorkers(row, facts)
		}
		rows = append(rows, row)
	}
	// "Tie all grants of this session": the grants of one source session in
	// this list that the viewer may tie now, with the revisions shown. The
	// button sends exactly these; a list of one Worker says so.
	tie := map[[2]string][]ops.GrantRevisionRef{}
	for _, g := range rows {
		if g.CanTie() {
			k := [2]string{g.SourceWorkerID, g.SourceSession}
			tie[k] = append(tie[k], ops.GrantRevisionRef{ID: g.ID, IfRevision: g.Revision})
		}
	}
	for i := range rows {
		if rows[i].CanTie() {
			rows[i].TieAll = tie[[2]string{rows[i].SourceWorkerID, rows[i].SourceSession}]
			rows[i].TieShown = workerID != ""
		}
	}
	return rows, nil
}

// grantChoices are the Workers and shared sessions of the Add form, and the
// facts of its "shares N" warnings. They come from the Workers of the access
// matrix m, which the Hub filters by ownership (an administrator sees every
// Worker, anyone else their own) and which keeps a Worker whose People and
// API keys are off. The session list of the dashboard only decorates them
// with session codes and the Android flag: a Worker missing there stays a
// choice. m is nil when the matrix could not be read: there is no choice
// then. A non-administrator may start a grant only from a Worker of their own.
func grantChoices(r *http.Request, u pageUser, m *ops.AccessMatrixResult) (sources, targets []GrantWorkerOption) {
	if m == nil || len(m.Workers) == 0 {
		return nil, nil
	}
	android := map[string]bool{}
	codes := map[string]map[string]string{}
	if src := currentLiveSource(); src != nil {
		if d, err := src.Snapshot(r, u.Admin); err == nil {
			for _, w := range d.Workers {
				android[w.ID] = w.Android
			}
			for _, s := range d.Sessions {
				if s.Code == "" {
					continue
				}
				if codes[s.WorkerID] == nil {
					codes[s.WorkerID] = map[string]string{}
				}
				codes[s.WorkerID][s.Name] = s.Code
			}
		}
	}
	for _, w := range m.Workers {
		o := GrantWorkerOption{ID: w.WorkerID, Name: w.WorkerName, Owner: w.Owner, Sessions: slices.Clone(w.Sessions),
			Codes: codes[w.WorkerID], Android: android[w.WorkerID], Online: w.Online, Known: w.SharesKnown, NoSessions: w.NoSessions}
		slices.SortFunc(o.Sessions, ops.NaturalCompare)
		targets = append(targets, o)
		if u.Admin || w.Owner == u.Username {
			sources = append(sources, o)
		}
	}
	return sources, targets
}

// readAccessMatrix reads the access matrix for the choices of a form; nil
// when it cannot be read.
func readAccessMatrix(r *http.Request, c OpCaller) *ops.AccessMatrixResult {
	var m ops.AccessMatrixResult
	if err := c.CallOp(r, ops.OpAccessMatrix, ops.AccessMatrixArgs{}, &m); err != nil {
		return nil
	}
	return &m
}

// grantsPage builds the Grants section of the Access page from the matrix m
// of the same request (nil when it could not be read).
func grantsPage(r *http.Request, c OpCaller, u pageUser, m *ops.AccessMatrixResult) (GrantsPage, error) {
	p := GrantsPage{Admin: u.Admin, Converted: m != nil && m.Converted}
	p.Sources, p.Targets = grantChoices(r, u, m)
	q := r.URL.Query()
	// ?worker=<id>: a Worker the page knows, or a well-formed id (the
	// operation decides what it lists); anything else shows every grant.
	if w := strings.TrimSpace(q.Get("worker")); w != "" {
		if o, ok := findGrantWorker(p.Targets, w); ok {
			p.Worker, p.WorkerName = w, o.Name
		} else if ops.ValidUUIDv7(w) {
			p.Worker = w
		}
	}
	rows, err := grantRows(r, c, u, p.Worker)
	if err != nil {
		return GrantsPage{}, err
	}
	p.Rows = rows
	if p.Worker != "" && p.WorkerName == "" {
		p.WorkerName = p.Worker
		for _, g := range rows {
			switch {
			case g.SourceWorkerID == p.Worker && g.SourceWorkerName != "":
				p.WorkerName = g.SourceWorkerName
			case g.TargetWorkerID == p.Worker && g.TargetWorkerName != "":
				p.WorkerName = g.TargetWorkerName
			default:
				continue
			}
			break
		}
	}
	// ?from=<worker id>|<session>: only a live session the viewer may start
	// a grant from is preselected. ?to=<worker id>: a Worker the viewer sees.
	if to := q.Get("to"); to != "" {
		if _, ok := findGrantWorker(p.Targets, to); ok {
			p.ToWorker = to
		}
	}
	if sw, ss := splitSession(q.Get("from")); sw != "" && ss != "" {
		if o, ok := findGrantWorker(p.Sources, sw); ok && slices.Contains(o.Sessions, ss) {
			p.SourceWorker, p.SourceSession = sw, ss
		}
	}
	return p, nil
}

func findGrantWorker(list []GrantWorkerOption, id string) (GrantWorkerOption, bool) {
	for _, o := range list {
		if o.ID == id {
			return o, true
		}
	}
	return GrantWorkerOption{}, false
}

// grantFailure is the sentence for a refused change. Only a revision conflict
// of a row is "changed by someone else"; every other refusal (a duplicate, a
// Worker waiting for approval, a suspended grant) keeps the words of the
// operation. The operations answer all of them with the code "conflict", so
// the revision conflict is told apart by its field or its message.
func grantFailure(err error, row bool) string {
	if row && grantRevisionConflict(err) {
		return grantConflictText
	}
	return failureText(err)
}

// grantRevisionConflict tells whether err is the Hub's "the grant was changed
// meanwhile" (a revision that is not the stored one).
func grantRevisionConflict(err error) bool {
	var oe *OpError
	return errors.As(err, &oe) && (oe.Status == http.StatusConflict || oe.Code == "conflict") &&
		(oe.Field == "if_revision" || strings.Contains(oe.Message, "changed meanwhile") || strings.Contains(oe.Message, "revision"))
}

// grantStale tells whether a change of several grants was refused because
// the list it was decided on is no longer current: a grant changed (another
// revision) or is gone.
func grantStale(err error) bool {
	var oe *OpError
	return grantRevisionConflict(err) || errors.As(err, &oe) && (oe.Status == http.StatusNotFound || oe.Code == "not_found")
}

// splitSession reads a session choice "<worker id>|<session>" (ids never
// hold "|").
func splitSession(v string) (worker, session string) {
	if i := strings.IndexByte(v, '|'); i > 0 {
		return v[:i], v[i+1:]
	}
	return "", v
}

// grantWidens reports whether a grant needs the explicit second step of
// DESIGN.md 11.3: Control, a wildcard target, or two owners (also when an
// owner is not known). View and Message for one session of one owner need none.
func grantWidens(level, targetSession, sourceOwner, targetOwner string) bool {
	return level == ops.GrantLevelControl || targetSession == "" || sourceOwner == "" || targetOwner == "" || sourceOwner != targetOwner
}

// grantSentence names source, target and level of a change in one sentence.
// sourceSession is empty for every shared session of the source Worker, and
// sourceWorker too for everyone.
func grantSentence(sourceSession, sourceWorker, sourceOwner, targetSession, targetWorker, targetOwner, level, until string) string {
	who := func(worker, owner string) string {
		if owner == "" {
			return worker
		}
		return worker + " (" + owner + ")"
	}
	can := "see"
	switch level {
	case ops.GrantLevelMessage:
		can = "see and send prompts to"
	case ops.GrantLevelControl:
		can = "see, send prompts to and type into"
	}
	target := "the session " + targetSession + " on " + who(targetWorker, targetOwner)
	if targetSession == "" {
		target = "every session that " + who(targetWorker, targetOwner) + " shares, now and later"
	}
	source := sourceSession + " on " + who(sourceWorker, sourceOwner)
	switch {
	case sourceWorker == "":
		source = "Everyone"
	case sourceSession == "":
		source = "Every shared session on " + who(sourceWorker, sourceOwner)
	}
	return source + " will get " + grantLevelLabel(level) + ": it can " + can + " " + target + ", " + until + "."
}

// writeGrantNote answers a row action without replacing the row: the text
// goes to the status region of the page. unconfirmed marks the row as possibly
// stale (a change was sent and the list could not be read back).
func writeGrantNote(w http.ResponseWriter, id, text string, unconfirmed bool) {
	h := w.Header()
	h.Set("HX-Retarget", "#grant-status")
	h.Set("HX-Reswap", "innerHTML")
	if unconfirmed {
		if b, err := json.Marshal(map[string]any{grantUnconfirmedEvent: map[string]string{"id": id}}); err == nil {
			h.Set("HX-Trigger", string(b))
		}
	}
	writeFragmentTemplate(w, grantTemplates(), "grant_note", text)
}

func findGrantRow(rows []GrantRow, id string) (GrantRow, bool) {
	for _, g := range rows {
		if g.ID == id {
			return g, true
		}
	}
	return GrantRow{}, false
}

// handleGrantChange applies one action. A row action answers the row as the
// Hub has it now; "add" answers a status line for the dialog and asks the
// list to reload.
func handleGrantChange(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	f := r.PostForm
	action := r.PathValue("action")
	switch action {
	case "add":
		handleGrantAdd(w, r, c, u)
		return
	case "summary":
		handleGrantSummary(w, r, c, u)
		return
	case "set-level", "set-shell", "revoke", "approve", "show", "tie":
	case "tie-all":
		handleGrantTieAll(w, r, c, u)
		return
	default:
		http.NotFound(w, r)
		return
	}
	if action == "approve" && !u.Admin {
		http.NotFound(w, r)
		return
	}
	// Every row action names its grant and, to write, the revision it saw.
	// Without them nothing is sent: grant_set would create a grant and
	// grant_revoke would delete whatever is there.
	id := strings.TrimSpace(f.Get("id"))
	if id == "" {
		writeGrantNote(w, "", "Nothing was changed: the row did not name its grant. Reload the list.", false)
		return
	}
	rev, revErr := strconv.ParseUint(f.Get("if_revision"), 10, 64)
	if action != "show" && (revErr != nil || rev == 0) {
		writeGrantNote(w, id, "Nothing was changed: the row did not say which version of the grant it shows. Reload the list.", false)
		return
	}
	var (
		callErr error
		saved   = "Saved"
	)
	switch action {
	case "show":
		saved = ""
	case "set-level":
		level := f.Get("level")
		// flags=1: the form carries the three boxes of Edit.
		flagsSent, flags := f.Get("flags") == "1", formGrantFlags(f)
		if _, ok := ops.GrantLevelRank(level); !ok {
			writeGrantNote(w, id, "Nothing was changed: choose a level.", false)
			return
		}
		// The change is built from the grant as the Hub lists it, not from
		// what the form carried; Until and Note are the choices of Edit.
		untilChoice := f.Get("until")
		if !slices.Contains([]string{"", "keep", "none", "7", "30"}, untilChoice) {
			writeGrantNote(w, id, "Nothing was changed: choose until when the grant lasts.", false)
			return
		}
		var note *string
		if f.Get("note_offered") == "1" {
			n := strings.TrimSpace(f.Get("note"))
			if !utf8.ValidString(n) || utf8.RuneCountInString(n) > ops.MaxGrantNote {
				writeGrantNote(w, id, "Nothing was changed: the note is longer than "+strconv.Itoa(ops.MaxGrantNote)+" characters.", false)
				return
			}
			note = &n
		}
		rows, err := grantRows(r, c, u, "")
		if err != nil {
			writeGrantNote(w, id, "Nothing was changed: "+failureText(err), false)
			return
		}
		cur, ok := findGrantRow(rows, id)
		switch {
		case !ok:
			writeGrantRow(w, GrantRow{Grant: ops.Grant{ID: id}, Gone: true, Error: "Nothing was changed."})
			return
		case cur.Masked():
			cur.Error = "This grant names a session you may not see: it can only be revoked."
		case !cur.CanEdit():
			cur.Error = "Nothing was changed: only an administrator, or the owner of both Workers of a grant an owner decided, can change it."
		case cur.Revision != rev:
			cur.Error = grantConflictText
		case flagsSent && flags.refusal(level) != "":
			cur.Error = "Nothing was changed: " + flags.refusal(level)
		}
		expires, until := grantEditUntil(cur, untilChoice)
		if cur.Error == "" && f.Get("confirm") != "1" && grantRank(level) > grantRank(cur.Level) && grantWidens(level, cur.TargetSession, cur.SourceOwner, cur.TargetOwner) {
			src := cur.SourceSession
			if cur.SourceScopeKey() != ops.GrantSourceSession {
				src = ""
			}
			cur.Confirm = grantSentence(src, cur.SourceWorker(), cur.SourceOwner, cur.TargetSession, cur.TargetWorker(), cur.TargetOwner, level, until)
			cur.ConfirmLevel = level
			if flagsSent {
				cur.ConfirmFlags = &flags
			}
			if untilChoice != "keep" {
				cur.ConfirmUntil = untilChoice
			}
			cur.ConfirmNote = note
		}
		if cur.Error != "" || cur.Confirm != "" {
			writeGrantRow(w, cur)
			return
		}
		a := ops.GrantSetArgs{
			WriteArgs: newWriteArgs(), ID: id, IfRevision: rev, Level: level, SourceScope: cur.SourceScope,
			SourceWorkerID: cur.SourceWorkerID, SourceSession: cur.SourceSession,
			TargetWorkerID: cur.TargetWorkerID, TargetSession: cur.TargetSession,
			ExpiresAt: expires, Note: cur.Note,
		}
		if note != nil {
			a.Note = *note
		}
		// Edit sends the boxes it shows: a cleared box is an explicit false.
		// Install apps counts only where Edit offered it.
		if flagsSent {
			a.FilesPull, a.FilesPush = &flags.Pull, &flags.Push
			if f.Get("apps_offered") == "1" {
				a.AppsInstall = &flags.Apps
			}
			// The pipe box only where Edit offered it (an administrator): a
			// form without it keeps the stored box.
			if f.Get("pipe_offered") == "1" {
				a.Pipe = &flags.Pipe
			}
		}
		var res ops.GrantSetResult
		callErr = c.CallOp(r, ops.OpGrantSet, a, &res)
	case "set-shell":
		// A116: mark or unmark the target session as a command shell of the
		// source session. Built from the grant as the Hub lists it.
		on := f.Get("command_shell") == "1"
		rows, err := grantRows(r, c, u, "")
		if err != nil {
			writeGrantNote(w, id, "Nothing was changed: "+failureText(err), false)
			return
		}
		cur, ok := findGrantRow(rows, id)
		switch {
		case !ok:
			writeGrantRow(w, GrantRow{Grant: ops.Grant{ID: id}, Gone: true, Error: "Nothing was changed."})
			return
		case cur.Masked():
			cur.Error = "This grant names a session you may not see: it can only be revoked."
		case !cur.CanEdit():
			cur.Error = "Nothing was changed: only an administrator, or the owner of both Workers of a grant an owner decided, can change it."
		case cur.Revision != rev:
			cur.Error = grantConflictText
		case on && !cur.CanBeShell():
			cur.Error = "Nothing was changed: only a Control grant on one named session can mark a command shell."
		}
		if cur.Error != "" {
			writeGrantRow(w, cur)
			return
		}
		a := ops.GrantSetArgs{
			WriteArgs: newWriteArgs(), ID: id, IfRevision: rev, Level: cur.Level, SourceScope: cur.SourceScope,
			SourceWorkerID: cur.SourceWorkerID, SourceSession: cur.SourceSession,
			TargetWorkerID: cur.TargetWorkerID, TargetSession: cur.TargetSession,
			ExpiresAt: cur.ExpiresAtValue(), Note: cur.Note, CommandShell: &on,
		}
		var res ops.GrantSetResult
		callErr = c.CallOp(r, ops.OpGrantSet, a, &res)
	case "revoke":
		// The same rule as the row: the grant as the Hub lists it says who
		// may revoke it.
		rows, err := grantRows(r, c, u, "")
		if err != nil {
			writeGrantNote(w, id, "Nothing was changed: "+failureText(err), false)
			return
		}
		cur, ok := findGrantRow(rows, id)
		switch {
		case !ok:
			writeGrantRow(w, GrantRow{Grant: ops.Grant{ID: id}, Gone: true, Error: "Nothing was changed."})
			return
		case !cur.CanRevoke():
			cur.Error = "Nothing was changed: only an administrator or the owner of one of its Workers can revoke this grant."
			writeGrantRow(w, cur)
			return
		}
		var res ops.WriteResult
		callErr = c.CallOp(r, ops.OpGrantRevoke, ops.GrantRevokeArgs{WriteArgs: newWriteArgs(), ID: id, IfRevision: rev}, &res)
		saved = "Revoked"
	case "approve":
		var res ops.GrantSetResult
		callErr = c.CallOp(r, ops.OpGrantApprove, ops.GrantApproveArgs{WriteArgs: newWriteArgs(), ID: id, IfRevision: rev}, &res)
		saved = "Approved"
	case "tie":
		// Tie the grant to the prepared terminal its source session runs now.
		on := true
		var res ops.GrantSetResult
		callErr = c.CallOp(r, ops.OpGrantBind, ops.GrantBindArgs{WriteArgs: newWriteArgs(), ID: id, IfRevision: rev, Bind: &on}, &res)
		saved = "Tied to the terminal running now"
	}
	// Answer with the row as the Hub has it now, whatever happened. When the
	// list cannot be read the row stays on the page, marked as unconfirmed.
	rows, err := grantRows(r, c, u, "")
	if err != nil {
		switch {
		case action == "show":
			writeGrantNote(w, id, "The list could not be read: "+failureText(err), false)
		case callErr != nil:
			writeGrantNote(w, id, "The change was refused ("+grantFailure(callErr, true)+") and the list could not be read after it. Reload the list before you change this grant again.", true)
		default:
			writeGrantNote(w, id, "The change was sent, but the list could not be read after it: the row may show the old state. Reload the list before you change this grant again.", true)
		}
		return
	}
	row, ok := findGrantRow(rows, id)
	if !ok {
		row = GrantRow{Grant: ops.Grant{ID: id}, Admin: u.Admin, Gone: true}
	}
	// A row answered alone offers no "Tie all": its batch would come from a
	// list the page does not show (another filter, newer revisions of rows
	// that stay as they were). The whole list offers it again when it is
	// read again.
	row.TieAll = nil
	if callErr != nil {
		row.Error = grantFailure(callErr, true)
	} else {
		row.Saved = saved
	}
	writeGrantRow(w, row)
}

// writeGrantRow answers with one grant row alone (after an action on it).
// Such a row offers no "Tie all": its batch would come from a list the page
// does not show (another filter, newer revisions of rows that stay as they
// were); the whole list offers it again when it is read again.
func writeGrantRow(w http.ResponseWriter, row GrantRow) {
	row.TieAll = nil
	writeFragmentTemplate(w, grantTemplates(), "grant_row", row)
}

// grantEditUntil is the end a change of Edit sends, and the words of it for
// the confirmation: "keep" (or nothing chosen) keeps the stored end, "none"
// removes it, "7" and "30" end the grant that many days from now.
func grantEditUntil(cur GrantRow, choice string) (expires, words string) {
	switch choice {
	case "none":
		return "", "with no end"
	case "7", "30":
		days, _ := strconv.Atoi(choice)
		return time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z"), "for " + choice + " days"
	}
	if cur.HasEnd() {
		return cur.ExpiresAtValue(), "until " + cur.UntilText()
	}
	return "", "with no end"
}

// handleGrantTieAll ties the grants of one source session that the row's
// "Tie all" button names, each at the revision the list showed, to the
// terminal that session runs now, in one step (grant_bind with grants: all
// or none). Nothing is read again: a grant that changed meanwhile makes the
// Hub refuse the whole batch, and the page asks to review the current
// grants. The answer goes to the status line of the page and the list
// reloads.
func handleGrantTieAll(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	f := r.PostForm
	id := strings.TrimSpace(f.Get("id"))
	session := strings.TrimSpace(f.Get("source_session"))
	var refs []ops.GrantRevisionRef
	for _, v := range f["grant"] {
		gid, revText, ok := strings.Cut(strings.TrimSpace(v), "@")
		rev, err := strconv.ParseUint(revText, 10, 64)
		if !ok || err != nil || rev == 0 || gid == "" {
			writeGrantNote(w, id, "Nothing was changed: the button did not say which version of each grant it shows. Reload the list.", false)
			return
		}
		refs = append(refs, ops.GrantRevisionRef{ID: gid, IfRevision: rev})
	}
	if len(refs) == 0 || len(refs) > ops.MaxGrantBindMany {
		writeGrantNote(w, id, "Nothing was changed: the button named no grant to tie. Reload the list.", false)
		return
	}
	on := true
	var res ops.GrantSetResult
	if err := c.CallOp(r, ops.OpGrantBind, ops.GrantBindArgs{WriteArgs: newWriteArgs(), Grants: refs, Bind: &on}, &res); err != nil {
		if grantStale(err) {
			// The list reloads with the grants as the Hub has them now.
			w.Header().Set("HX-Trigger", grantsChangedEvent)
			writeFragmentTemplate(w, grantTemplates(), "grant_tie_stale", "Nothing was changed: at least one of these grants changed after the list was shown. The list now shows the current grants: review them, then tie them again.")
			return
		}
		writeGrantNote(w, id, "Nothing was changed: "+grantFailure(err, false), false)
		return
	}
	text := "Tied " + strconv.Itoa(len(refs)) + " grants to the terminal running now."
	if session != "" {
		text = "Tied " + strconv.Itoa(len(refs)) + " grants of " + session + " to the terminal running now."
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	if b, err := json.Marshal(map[string]any{grantsChangedEvent: map[string]any{"ids": ids, "text": text}}); err == nil {
		w.Header().Set("HX-Trigger", string(b))
	}
	writeFragmentTemplate(w, grantTemplates(), "grant_saved", text)
}

// grantAdd is an Add form as it was read: the arguments of grant_set and
// the words of its summary. Missing is the first choice still to make (the
// form then sends nothing); Refusal a choice that cannot be saved.
type grantAdd struct {
	Args             ops.GrantSetArgs
	From             string
	To               []string
	Device           string
	Flags            grantFlags
	Until            string
	Missing, Refusal string
	// Warnings say why the grant may reach nothing once saved (a target
	// Worker that shares no session, or is offline); they refuse nothing.
	Warnings []string
}

// readGrantAdd reads the Add form: From (one session, every shared session
// on a Worker, or everyone), To (chosen sessions, or every shared session on
// one Worker), the level with its three boxes, Until and Note. Nothing is
// chosen for the user.
func readGrantAdd(f url.Values, u pageUser, sources, targets []GrantWorkerOption) grantAdd {
	g := grantAdd{Args: ops.GrantSetArgs{WriteArgs: newWriteArgs(), Level: f.Get("level"), Note: strings.TrimSpace(f.Get("note"))}}
	a := &g.Args
	switch f.Get("source_scope") {
	case ops.GrantSourceSession:
		sw, ss := splitSession(f.Get("source_session"))
		if sw == "" || ss == "" {
			g.Missing = "Choose the session the grant is from."
			return g
		}
		a.SourceScope, a.SourceWorkerID, a.SourceSession = ops.GrantSourceSession, sw, ss
		g.From = ss
		// Only from the prepared terminal running now (Verified).
		a.Verified = f.Get("verified") == "1"
		if a.Verified {
			g.From = ss + " (only from the prepared terminal running now)"
		}
	case ops.GrantSourceWorker:
		sw := f.Get("source_worker_id")
		if sw == "" {
			g.Missing = "Choose the Worker the grant is from."
			return g
		}
		a.SourceScope, a.SourceWorkerID = ops.GrantSourceWorker, sw
		g.From = "Every shared session on " + grantWorkerOption(sources, sw).Name
	case ops.GrantSourceEveryone:
		if !u.Admin {
			g.Refusal = "Only an administrator can grant from everyone."
			return g
		}
		a.SourceScope = ops.GrantSourceEveryone
		g.From = "Everyone"
	default:
		g.Missing = "Choose who the grant is from."
		return g
	}
	var devices []string
	android := true
	addTarget := func(t ops.GrantTarget) {
		o := grantWorkerOption(targets, t.WorkerID)
		a.Targets = append(a.Targets, t)
		if t.SessionName == "" {
			g.To = append(g.To, "every shared session on "+o.Name)
		} else {
			g.To = append(g.To, t.SessionName+" on "+o.Name)
		}
		android = android && o.Android
		if !slices.Contains(devices, o.Name) {
			devices = append(devices, o.Name)
		}
	}
	switch f.Get("target_scope") {
	case "sessions":
		for _, v := range f["target_sessions"] {
			if tw, ts := splitSession(v); tw != "" && ts != "" {
				addTarget(ops.GrantTarget{WorkerID: tw, SessionName: ts})
			}
		}
		if len(a.Targets) == 0 {
			g.Missing = "Choose at least one target session."
			return g
		}
	case "worker":
		// One grant per Worker, saved together (several Workers in one step).
		ws := f["target_workers"]
		if tw := f.Get("target_worker_id"); tw != "" {
			ws = append(ws, tw)
		}
		for _, tw := range ws {
			if tw != "" && !slices.ContainsFunc(a.Targets, func(t ops.GrantTarget) bool { return t.WorkerID == tw }) {
				addTarget(ops.GrantTarget{WorkerID: tw})
			}
		}
		if len(a.Targets) == 0 {
			g.Missing = "Choose at least one target Worker."
			return g
		}
		for _, t := range a.Targets {
			o := grantWorkerOption(targets, t.WorkerID)
			switch {
			case !o.Known && o.Name != o.ID:
				g.Warnings = append(g.Warnings, o.Name+" is offline: what it shares is not known.")
			case o.Known && len(o.Sessions) == 0 && o.Android:
				g.Warnings = append(g.Warnings, o.Name+" shares no terminal sessions now. The saved grant covers future shared terminals.")
			case o.Known && len(o.Sessions) == 0:
				g.Warnings = append(g.Warnings, o.Name+" shares no session now. The grant is saved and reaches nothing until "+o.Name+" shares a session.")
			}
		}
	default:
		g.Missing = "Choose the target: sessions, or every shared session on one Worker."
		return g
	}
	for _, t := range a.Targets {
		if a.SourceWorkerID != "" && t.WorkerID == a.SourceWorkerID {
			g.Refusal = "A grant reaches another Worker: choose targets that are not on the source Worker."
			return g
		}
	}
	if _, ok := ops.GrantLevelRank(a.Level); !ok {
		g.Missing = "Choose the access."
		return g
	}
	g.Flags = formGrantFlags(f)
	g.Device = joinWords(devices)
	if r := g.Flags.refusal(a.Level); r != "" {
		g.Refusal = r
		return g
	}
	if g.Flags.Apps && !android {
		g.Refusal = "Install apps is only for targets on an Android Worker."
		return g
	}
	if g.Flags.Pull {
		a.FilesPull = &g.Flags.Pull
	}
	if g.Flags.Push {
		a.FilesPush = &g.Flags.Push
	}
	if g.Flags.Apps {
		a.AppsInstall = &g.Flags.Apps
		// Verified device access without a shared target session needs a
		// wildcard grant. A grant by name already supports device access.
		wholeWorker := !slices.ContainsFunc(a.Targets, func(t ops.GrantTarget) bool { return t.SessionName != "" })
		if len(g.Warnings) > 0 && (!a.Verified || wholeWorker) {
			g.Warnings = append(g.Warnings, "Install apps works without a shared session.")
		}
	}
	if g.Flags.Pipe {
		switch {
		case !u.Admin:
			g.Refusal = "Only an administrator can give the pipe."
			return g
		case a.SourceScope != ops.GrantSourceSession:
			g.Refusal = "The pipe needs one source session."
			return g
		case a.Verified:
			g.Refusal = "The pipe is not for a grant tied to a terminal."
			return g
		}
		a.Pipe = &g.Flags.Pipe
	}
	switch until := f.Get("until"); until {
	case "7", "30":
		days, _ := strconv.Atoi(until)
		a.ExpiresAt = time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
		g.Until = "for " + until + " days"
	}
	return g
}

// Sentence is the live summary of the form.
func (g grantAdd) Sentence() string {
	return grantSummarySentence(g.From, g.To, g.Args.Level, g.Flags, g.Device, g.Until)
}

// handleGrantSummary answers the live one-sentence summary of the Add form.
// It writes nothing.
func handleGrantSummary(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	sources, targets := grantChoices(r, u, readAccessMatrix(r, c))
	g := readGrantAdd(r.PostForm, u, sources, targets)
	switch {
	case g.Refusal != "":
		writeFragmentTemplate(w, grantTemplates(), "grant_summary", grantSummaryView{Text: g.Refusal, Refused: true})
	case g.Missing != "":
		writeFragmentTemplate(w, grantTemplates(), "grant_summary", grantSummaryView{Text: g.Missing, Missing: true})
	default:
		writeFragmentTemplate(w, grantTemplates(), "grant_summary", grantSummaryView{Text: g.Sentence(), Warnings: g.Warnings})
	}
}

// grantSummaryView is the summary line of the Add form, with the warnings
// of what was chosen.
type grantSummaryView struct {
	Text             string
	Missing, Refused bool
	Warnings         []string
}

// handleGrantAdd saves the Add form in one step: one grant per target, all
// together or none, with the boxes that were ticked. A refusal stays in the
// form, which keeps every choice; a save closes it and reloads the list.
func handleGrantAdd(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	sources, targets := grantChoices(r, u, readAccessMatrix(r, c))
	g := readGrantAdd(r.PostForm, u, sources, targets)
	switch {
	case g.Missing != "":
		writeResultError(w, g.Missing)
		return
	case g.Refusal != "":
		writeResultError(w, g.Refusal)
		return
	}
	var res ops.GrantSetResult
	if err := c.CallOp(r, ops.OpGrantSet, g.Args, &res); err != nil {
		writeResultError(w, grantFailure(err, false))
		return
	}
	ids := res.CreatedIDs
	if len(ids) == 0 && res.Grant.ID != "" {
		ids = []string{res.Grant.ID}
	}
	text := "Saved: " + g.Sentence()
	if len(ids) > 1 {
		text = "Saved " + strconv.Itoa(len(ids)) + " grants: " + g.Sentence()
	}
	// The list reloads itself and marks the saved rows; the form closes.
	if b, err := json.Marshal(map[string]any{grantsChangedEvent: map[string]any{"ids": ids, "text": text}}); err == nil {
		w.Header().Set("HX-Trigger", string(b))
	} else {
		w.Header().Set("HX-Trigger", grantsChangedEvent)
	}
	writeFragmentTemplate(w, grantTemplates(), "grant_saved", text)
}

// grantWorkerOption finds a Worker of the dialog; an unknown one keeps its id
// as the name and has no owner (which asks for the confirmation).
func grantWorkerOption(list []GrantWorkerOption, id string) GrantWorkerOption {
	if o, ok := findGrantWorker(list, id); ok {
		return o
	}
	return GrantWorkerOption{ID: id, Name: id}
}

func init() {
	// One Access page (v0.34.0): the Grants page is its section; an old link
	// lands there with its filter, and ?source= preselects the Add form.
	RegisterRoute(Route{Pattern: "GET " + pathAccessGrants, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if src := q.Get("source"); src != "" {
			q.Del("source")
			q.Set("from", src)
		}
		redirectToAccess(w, r, q, "grants")
	})})
	RegisterRoute(Route{Pattern: "POST " + pathAccessGrants + "/{action}", Handler: userRoute(handleGrantChange)})
}
