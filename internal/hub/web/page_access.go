package web

// Access: the one page of who may use the sessions of which Worker (v0.34.0,
// DESIGN section 4). Its sections are the Workers (what each shares, the
// people switch, the grants that touch it, and the warnings), the Grants
// (the list and Add access, page_access_grants.go), the read-only matrix
// "Who reaches what" and Why? (page_access_why.go). The old addresses
// /access/grants and /access/why lead to their sections; /access/control to
// the Workers on a Hub that runs on the one access model.
//
// The matrix: rows are the sessions that reach other Workers, columns the
// sessions they reach, grouped by Worker ("what <- who" swaps the axes).
// Every choice of its toolbar and the open or collapsed Worker groups live
// in the query string, so the page works without scripts and Refresh keeps
// them.

import (
	"encoding/csv"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	pathAccess    = "/access"
	pathAccessCSV = "/access.csv"
	// accessOpenColumns: with at most this many session columns every Worker
	// group starts open; a larger matrix starts with every group collapsed.
	accessOpenColumns = 40
	// accessDirWhat is the value of dir= for "what <- who" (targets in rows).
	accessDirWhat = "what"
)

// AccessPage is what access.html sees as .Data.
type AccessPage struct {
	AsOf    template.HTML
	Columns []AccessColumnGroup
	Groups  []AccessSourceGroup
	// List is the long form for a narrow container: every pair, by source.
	List []AccessListGroup
	// Empty: no session reaches (or is blocked from) another Worker.
	Empty bool
	// NoRows: the filters hide every row.
	NoRows bool
	// The toolbar state, as read from the query string.
	Q, Owner   string
	OnlyAccess bool
	Swap       bool
	Owners     []string
	// GroupState is the explicit open ("o:<id>") or collapsed ("c:<id>") state
	// of the column groups, carried by the form as hidden g fields.
	GroupState []string
	// Self is this view's address (Refresh), CSV the same view as a file.
	Self, CSV string
	// Admin: the viewer is an administrator, so Minion control (an
	// administrator page) is a link.
	Admin bool
	// Converted: the Hub runs on the one access model (no master reach).
	Converted bool
	// Error says that the matrix could not be read.
	Error string
}

// AccessHubPage is what access.html sees as .Data: the sections of the one
// Access page.
type AccessHubPage struct {
	Admin     bool
	Converted bool
	// OldRules is why a Hub that is not converted runs on the old rules.
	OldRules    string
	WorkersView AccessWorkersView
	Grants      GrantsPage
	Matrix      AccessPage
	Why         AccessWhyPage
	// OpenMatrix and OpenWhy open the folded sections a request asks for.
	OpenMatrix, OpenWhy bool
	// StateKnown is false when the matrix could not be read: the state of
	// the access model is then not known.
	StateKnown bool
}

// AccessWorkersView is the Workers section.
type AccessWorkersView struct {
	Admin bool
	Rows  []AccessWorkerRow
	// Status and Error answer a change of the people switch.
	Status, Error string
}

// AccessWorkerRow is one Worker of the Workers section.
type AccessWorkerRow struct {
	ops.AccessWorkerFacts
	// Admin is true for an administrator: the links keep the All users scope.
	Admin bool
}

// NoShares is true for an online Worker that shares no session.
func (w AccessWorkerRow) NoShares() bool { return w.SharesKnown && w.Shares == 0 && !w.Pending }

// NoGrants is true when no grant reaches a Worker that shares nothing: the
// case of a session refused as "not allowed" with both causes at once.
func (w AccessWorkerRow) NoGrants() bool { return w.GrantsIn == 0 && w.NoShares() }

// SharingHref is the page where the sharing of the Worker is set. For an
// administrator it keeps the All users scope of the Workers pages, where a
// Worker of another owner is found (in Mine it is not).
func (w AccessWorkerRow) SharingHref() string { return WorkerPath(w.WorkerID, w.Admin) }

// AddHref opens Add access with the Worker as the target.
func (w AccessWorkerRow) AddHref() string {
	return pathAccess + "?" + url.Values{"to": {w.WorkerID}}.Encode() + "#add-access"
}

// GrantsHref shows the grants that touch the Worker.
func (w AccessWorkerRow) GrantsHref() string {
	return pathAccess + "?" + url.Values{"worker": {w.WorkerID}}.Encode() + "#grants"
}

func accessWorkersView(m ops.AccessMatrixResult, admin bool) AccessWorkersView {
	v := AccessWorkersView{Admin: admin}
	for _, w := range m.Workers {
		v.Rows = append(v.Rows, AccessWorkerRow{AccessWorkerFacts: w, Admin: admin})
	}
	return v
}

// redirectToAccess answers an old address of a section of the Access page
// with 303 to /access with the query q and the section as fragment.
func redirectToAccess(w http.ResponseWriter, r *http.Request, q url.Values, section string) {
	dest := pathAccess
	if enc := q.Encode(); enc != "" {
		dest += "?" + enc
	}
	http.Redirect(w, r, dest+"#"+section, http.StatusSeeOther)
}

// AccessColumnGroup is one Worker on the column axis and its sessions. A
// collapsed group (Open false) is one column with an aggregate per row.
type AccessColumnGroup struct {
	ID, Worker, Owner string
	Online, Open      bool
	Sessions          []AccessColumn
	// Span is the number of table columns the group takes now.
	Span int
	// Toggle is the g value that flips the group.
	Toggle string
}

// AccessColumn is one session on the column axis.
type AccessColumn struct {
	Session, Proof string
	Source         bool
}

// AccessSourceGroup is one Worker on the row axis and its rows.
type AccessSourceGroup struct {
	Worker, Owner string
	Rows          []AccessRow
	Span          int
}

// AccessRow is one session on the row axis: a source, or a target when the
// axes are swapped (Source false: no proof chip).
type AccessRow struct {
	Session, Proof string
	Master, Source bool
	Filter         string
	Cells          []AccessCellView
}

// AccessCellView is one cell: Kind is "ok", "blocked", "none", "same" or
// "agg" (the aggregate of a collapsed group, Glyph "3/6"). Glyph is "C★" for
// master reach and "V", "M" or "C" for a grant; Href leads to the explanation
// of the pair (empty when a session name is hidden). Key and State are what
// access.js compares after a Refresh.
type AccessCellView struct {
	Kind, Target, Reason string
	Glyph, Title, Spoken string
	Href                 string
	Key, State           string
}

// AccessListGroup is one source session in the long form.
type AccessListGroup struct {
	Session, Worker, Owner, Proof string
	Master                        bool
	Filter                        string
	Pairs                         []AccessListPair
}

// AccessListPair is one line "boss on boss-box -> b1 on ci: Control".
type AccessListPair struct {
	Source, Target string
	// Level is what is in effect; Reason is set instead when a layer blocks
	// the pair, and Granted then names the level that was granted.
	Level, Reason, Granted string
	Via                    string
	Href, Key, State       string
}

// whyViewer is who follows a Why? link: an administrator sees every Worker,
// anyone else the Workers they own. User is the user name, as the
// operations name owners (the user acted as, for an administrator acting as
// a user).
type whyViewer struct {
	Admin bool
	User  string
}

// whyEnd is one end of a Why? pair: a session on a Worker, or for a target
// the whole Worker (an empty Session). Masked is the Hub's mark of an end the
// viewer may not see by name.
type whyEnd struct {
	WorkerID, Session, Owner string
	Masked                   bool
}

// sees tells whether the viewer sees the end: not masked, and on a Worker
// of their own unless they are an administrator (access_explain answers
// anything else only neutrally).
func (v whyViewer) sees(e whyEnd) bool {
	return !e.Masked && e.WorkerID != "" && !strings.Contains(e.WorkerID, "|") && (v.Admin || v.User != "" && e.Owner == v.User)
}

// whyLink is the one builder of Why? links: the matrix, the grant rows and
// the session panel all ask it. It links a named source session with a
// target session or a whole target Worker (also one that shares nothing),
// and returns "" when the viewer may not see both ends.
func (v whyViewer) whyLink(src, tg whyEnd) string {
	if src.Session == "" || !v.sees(src) || !v.sees(tg) {
		return ""
	}
	return pathAccess + "?" + url.Values{"source": {src.WorkerID + "|" + src.Session}, "target": {tg.WorkerID + "|" + tg.Session}}.Encode() + "#why"
}

// matrixWhy is the link from a pair of the matrix to its explanation.
func (v whyViewer) matrixWhy(src ops.AccessSource, tg ops.AccessTarget) string {
	return v.whyLink(whyEnd{WorkerID: src.WorkerID, Session: src.Session, Owner: src.Owner, Masked: src.Masked},
		whyEnd{WorkerID: tg.WorkerID, Session: tg.Session, Owner: tg.Owner, Masked: tg.Masked})
}

func accessLevelLabel(level string) string {
	switch level {
	case ops.AccessLevelView:
		return "View"
	case ops.AccessLevelMessage:
		return "Message"
	}
	return "Control"
}

// accessBlockText names the blocking layer for people.
func accessBlockText(code string) string {
	switch code {
	case ops.AccessBlockedSuspended:
		return "the grant is suspended"
	case ops.AccessBlockedExpired:
		return "the grant has expired"
	case ops.AccessBlockedAuthority:
		return "the grant lost its authority"
	case ops.AccessBlockedOwnerRule:
		return "the owner of the source Worker may not reach this Worker"
	case ops.AccessBlockedWorkerPending:
		return "a Worker is waiting for approval"
	case ops.AccessBlockedNotShared:
		return "the session is not shared"
	case ops.AccessBlockedWorkerOffline:
		return "a Worker is offline"
	case ops.AccessBlockedPreviewOnlyUnknown:
		return "the target may be preview-only"
	case ops.AccessBlockedSourceIncarnation:
		return "its terminal is not running"
	case ops.AccessBlockedOwnerInactive:
		return "the owner of the source Worker is not active"
	case ops.AccessBlockedMasterNotAttached:
		return "the terminal of the master session is not attached"
	}
	return "a layer blocks it"
}

// accessQuery is the state of the page that lives in the query string:
// q (row filter), owner, access=1 (only rows with access), dir=what (targets
// in rows) and g, repeated: "o:<worker id>" opens a column group,
// "c:<worker id>" collapses it, the last one for a Worker wins.
type accessQuery struct {
	Q, Owner   string
	OnlyAccess bool
	Swap       bool
	groups     map[string]bool
}

func parseAccessQuery(v url.Values) accessQuery {
	q := accessQuery{Q: strings.TrimSpace(v.Get("q")), Owner: v.Get("owner"), OnlyAccess: v.Get("access") == "1",
		Swap: v.Get("dir") == accessDirWhat, groups: map[string]bool{}}
	for _, g := range v["g"] {
		if id, ok := strings.CutPrefix(g, "o:"); ok && id != "" {
			q.groups[id] = true
		} else if id, ok := strings.CutPrefix(g, "c:"); ok && id != "" {
			q.groups[id] = false
		}
	}
	return q
}

// accessEnd is one session on an axis: a source or a target.
type accessEnd struct {
	WorkerID, Worker, Owner, Session, Proof string
	Online, Master, Source                  bool
}

func (e accessEnd) name() string { return e.Session + " on " + e.Worker }
func (e accessEnd) key() string  { return e.WorkerID + "|" + e.Session }

// group identifies the Worker of an end on its axis.
func (e accessEnd) group() string {
	if e.WorkerID != "" {
		return e.WorkerID
	}
	return e.Worker + "|" + e.Owner
}

// accessGrid is the matrix with the filters applied: rows and cols are the
// two axes in the chosen direction, show says which rows the filters keep.
type accessGrid struct {
	res        ops.AccessMatrixResult
	viewer     whyViewer
	src, tg    []accessEnd
	rows, cols []accessEnd
	swap       bool
	cells      map[[2]int]ops.AccessCell // [source, target]
	show       []bool
}

func newAccessGrid(res ops.AccessMatrixResult, q accessQuery) *accessGrid {
	g := &accessGrid{res: res, swap: q.Swap, cells: map[[2]int]ops.AccessCell{}}
	for _, s := range res.Sources {
		g.src = append(g.src, accessEnd{WorkerID: s.WorkerID, Worker: s.WorkerName, Owner: s.Owner, Session: s.Session, Proof: s.Proof, Online: true, Master: s.Master, Source: true})
	}
	for _, t := range res.Targets {
		g.tg = append(g.tg, accessEnd{WorkerID: t.WorkerID, Worker: t.WorkerName, Owner: t.Owner, Session: t.Session, Online: t.Online})
	}
	for _, c := range res.Cells {
		if c.Source < 0 || c.Source >= len(g.src) || c.Target < 0 || c.Target >= len(g.tg) || g.src[c.Source].WorkerID == g.tg[c.Target].WorkerID {
			continue
		}
		g.cells[[2]int{c.Source, c.Target}] = c
	}
	g.rows, g.cols = g.src, g.tg
	if q.Swap {
		g.rows, g.cols = g.tg, g.src
	}
	needle := strings.ToLower(q.Q)
	g.show = make([]bool, len(g.rows))
	for i, r := range g.rows {
		ok := q.Owner == "" || r.Owner == q.Owner
		if ok && needle != "" {
			ok = strings.Contains(strings.ToLower(r.Session+" "+r.Worker+" "+r.Owner), needle)
		}
		if ok && q.OnlyAccess {
			ok = false
			for j := range g.cols {
				if c, has := g.cell(i, j); has && c.InEffect != "" {
					ok = true
					break
				}
			}
		}
		g.show[i] = ok
	}
	return g
}

// at maps a row and a column to the source and target index.
func (g *accessGrid) at(row, col int) (si, ti int) {
	if g.swap {
		return col, row
	}
	return row, col
}

func (g *accessGrid) cell(row, col int) (ops.AccessCell, bool) {
	si, ti := g.at(row, col)
	c, ok := g.cells[[2]int{si, ti}]
	return c, ok
}

// accessPair is one source-target pair that has a cell.
type accessPair struct {
	si, ti int
	cell   ops.AccessCell
}

// pairs is the long form of the rows the filters keep: by source, then target.
func (g *accessGrid) pairs() []accessPair {
	var out []accessPair
	for si := range g.src {
		for ti := range g.tg {
			c, ok := g.cells[[2]int{si, ti}]
			row := si
			if g.swap {
				row = ti
			}
			if ok && g.show[row] {
				out = append(out, accessPair{si, ti, c})
			}
		}
	}
	return out
}

func accessPairKey(src, tg accessEnd) string { return src.key() + ">" + tg.key() }

// accessCellState is what a Refresh compares: the level and how it is held,
// or the blocking layer.
func accessCellState(c ops.AccessCell) string {
	if c.InEffect == "" {
		return "blocked:" + c.BlockedBy
	}
	if c.Via == ops.AccessViaMaster {
		return c.InEffect + "/master"
	}
	return c.InEffect + "/grant"
}

// view is the cell of one row and one column.
func (g *accessGrid) view(row, col int) AccessCellView {
	si, ti := g.at(row, col)
	src, tg := g.src[si], g.tg[ti]
	v := AccessCellView{Kind: "none", Target: tg.name(), Key: accessPairKey(src, tg), State: "none"}
	c, ok := g.cells[[2]int{si, ti}]
	switch {
	case src.WorkerID == tg.WorkerID:
		v.Kind, v.Key, v.State = "same", "", ""
	case ok && c.InEffect != "":
		v.Kind, v.State, v.Href = "ok", accessCellState(c), g.viewer.matrixWhy(g.res.Sources[si], g.res.Targets[ti])
		label, what := accessLevelLabel(c.InEffect), " of "+tg.name()
		if g.swap {
			what = " for " + src.name()
		}
		// The glyph and the words follow the level in effect: a master can
		// hold Message or View, not only Control.
		if c.Via == ops.AccessViaMaster {
			v.Glyph, v.Title, v.Spoken = label[:1]+"★", label+what+", via master", strings.ToLower(label)+" via master"
		} else {
			v.Glyph, v.Title, v.Spoken = label[:1], label+what+", by a grant", strings.ToLower(label)+" by a grant"
		}
	case ok:
		v.Kind, v.State, v.Reason, v.Href = "blocked", accessCellState(c), accessBlockText(c.BlockedBy), g.viewer.matrixWhy(g.res.Sources[si], g.res.Targets[ti])
	}
	return v
}

// aggregate is the one cell of a row under a collapsed column group: how
// many of the group's sessions the pair is in effect for ("3/6").
func (g *accessGrid) aggregate(row int, grp AccessColumnGroup, first int) AccessCellView {
	r := g.rows[row]
	if r.WorkerID == g.cols[first].WorkerID {
		return AccessCellView{Kind: "same"}
	}
	var ok, blocked int
	for j := first; j < first+len(grp.Sessions); j++ {
		if c, has := g.cell(row, j); has && c.InEffect != "" {
			ok++
		} else if has {
			blocked++
		}
	}
	v := AccessCellView{Kind: "agg", Glyph: fmt.Sprintf("%d/%d", ok, len(grp.Sessions)), Key: r.key() + ">" + grp.ID + "|*"}
	v.Title = fmt.Sprintf("%d of %d sessions on %s in effect", ok, len(grp.Sessions), grp.Worker)
	if blocked > 0 {
		v.Title += fmt.Sprintf(", %d blocked", blocked)
	}
	v.Spoken, v.State = v.Title, fmt.Sprintf("%d/%d/%d", ok, blocked, len(grp.Sessions))
	if ok > 0 {
		v.Reason = "some"
	}
	return v
}

func accessPage(res ops.AccessMatrixResult, q accessQuery, v whyViewer) AccessPage {
	p := AccessPage{Empty: len(res.Cells) == 0, Q: q.Q, Owner: q.Owner, OnlyAccess: q.OnlyAccess, Swap: q.Swap}
	t := time.Time(res.AsOf)
	if !t.IsZero() {
		ms := t.UnixMilli()
		p.AsOf = checkedTime(&ms, "")
	}
	g := newAccessGrid(res, q)
	g.viewer = v

	// Columns: one group per Worker, open or collapsed.
	defaultOpen := len(g.cols) <= accessOpenColumns
	var firsts []int
	for j, c := range g.cols {
		if n := len(p.Columns); n == 0 || p.Columns[n-1].ID != c.group() {
			p.Columns = append(p.Columns, AccessColumnGroup{ID: c.group(), Worker: c.Worker, Owner: c.Owner, Online: c.Online})
			firsts = append(firsts, j)
		}
		grp := &p.Columns[len(p.Columns)-1]
		grp.Sessions = append(grp.Sessions, AccessColumn{Session: c.Session, Proof: c.Proof, Source: c.Source})
	}
	state := url.Values{}
	for i := range p.Columns {
		grp := &p.Columns[i]
		grp.Open = defaultOpen
		if open, set := q.groups[grp.ID]; set {
			grp.Open = open
			p.GroupState = append(p.GroupState, map[bool]string{true: "o:", false: "c:"}[open]+grp.ID)
		}
		grp.Span, grp.Toggle = 1, "o:"+grp.ID
		if grp.Open {
			grp.Span, grp.Toggle = len(grp.Sessions), "c:"+grp.ID
		}
	}

	// Rows the filters keep, grouped by Worker.
	owners := map[string]bool{}
	last := ""
	for i, r := range g.rows {
		owners[r.Owner] = true
		if !g.show[i] {
			continue
		}
		row := AccessRow{Session: r.Session, Proof: r.Proof, Master: r.Master, Source: r.Source, Filter: r.Session + " " + r.Worker + " " + r.Owner}
		for k, grp := range p.Columns {
			if !grp.Open {
				row.Cells = append(row.Cells, g.aggregate(i, grp, firsts[k]))
				continue
			}
			for j := firsts[k]; j < firsts[k]+len(grp.Sessions); j++ {
				row.Cells = append(row.Cells, g.view(i, j))
			}
		}
		if len(p.Groups) == 0 || last != r.group() {
			p.Groups = append(p.Groups, AccessSourceGroup{Worker: r.Worker, Owner: r.Owner, Span: len(row.Cells)})
			last = r.group()
		}
		grp := &p.Groups[len(p.Groups)-1]
		grp.Rows = append(grp.Rows, row)
	}
	p.NoRows = len(p.Groups) == 0
	if q.Owner != "" {
		owners[q.Owner] = true
	}
	for o := range owners {
		p.Owners = append(p.Owners, o)
	}
	sort.Strings(p.Owners)

	// The long form: every pair of the kept rows, by source.
	pairs := g.pairs()
	for si, src := range g.src {
		lg := AccessListGroup{Session: src.Session, Worker: src.Worker, Owner: src.Owner, Proof: src.Proof, Master: src.Master, Filter: src.Session + " " + src.Worker + " " + src.Owner}
		for _, pr := range pairs {
			if pr.si != si {
				continue
			}
			tg := g.tg[pr.ti]
			lp := AccessListPair{Source: src.name(), Target: tg.name(), Via: "by a grant", Granted: accessLevelLabel(pr.cell.Granted),
				Href: g.viewer.matrixWhy(res.Sources[si], res.Targets[pr.ti]), Key: accessPairKey(src, tg), State: accessCellState(pr.cell)}
			if pr.cell.Via == ops.AccessViaMaster {
				lp.Via = "via master"
			}
			if pr.cell.InEffect != "" {
				lp.Level = accessLevelLabel(pr.cell.InEffect)
			} else {
				lp.Reason = accessBlockText(pr.cell.BlockedBy)
			}
			lg.Pairs = append(lg.Pairs, lp)
		}
		if len(lg.Pairs) > 0 || (!g.swap && g.show[si]) {
			p.List = append(p.List, lg)
		}
	}

	if q.Q != "" {
		state.Set("q", q.Q)
	}
	if q.Owner != "" {
		state.Set("owner", q.Owner)
	}
	if q.OnlyAccess {
		state.Set("access", "1")
	}
	if q.Swap {
		state.Set("dir", accessDirWhat)
	}
	for _, s := range p.GroupState {
		state.Add("g", s)
	}
	p.Self, p.CSV = pathAccess, pathAccessCSV
	if enc := state.Encode(); enc != "" {
		p.Self, p.CSV = pathAccess+"?"+enc, pathAccessCSV+"?"+enc
	}
	return p
}

func accessData(r *http.Request, c OpCaller, u pageUser) (any, error) {
	// The matrix is read once for every section; a Hub that cannot answer it
	// still shows the grants, and says nothing about the state of its model.
	var res ops.AccessMatrixResult
	matrixErr := c.CallOp(r, ops.OpAccessMatrix, ops.AccessMatrixArgs{}, &res)
	q := r.URL.Query()
	p := AccessHubPage{Admin: u.Admin, Converted: res.Converted, OldRules: res.OldRules,
		WorkersView: accessWorkersView(res, u.Admin), StateKnown: matrixErr == nil}
	p.Matrix = accessPage(res, parseAccessQuery(q), whyViewer{Admin: u.Admin, User: u.Username})
	p.Matrix.Admin, p.Matrix.Converted = u.Admin, res.Converted
	if matrixErr != nil {
		p.Matrix.Error = "The matrix could not be read: " + failureText(matrixErr)
		p.WorkersView.Error = "The Workers could not be read: " + failureText(matrixErr)
	}
	// A section that cannot be read says so; the others stay.
	var err error
	m := &res
	if matrixErr != nil {
		m = nil
	}
	if p.Grants, err = grantsPage(r, c, u, m); err != nil {
		p.Grants = GrantsPage{Admin: u.Admin, Converted: res.Converted, Error: "The grants could not be read: " + failureText(err)}
	}
	if p.Why, err = accessWhyPage(r, c, u, res); err != nil {
		p.Why = AccessWhyPage{Error: "The explanation could not be read: " + failureText(err)}
	}
	for _, k := range []string{"q", "owner", "access", "dir", "g"} {
		if q.Has(k) {
			p.OpenMatrix = true
		}
	}
	p.OpenWhy = q.Get("source") != "" || q.Get("target") != ""
	return p, nil
}

// handleAccessPeople switches the people switch of one Worker (the
// user-managed switch, control_set_worker; administrators only, the
// operation decides) and answers the Workers section as the Hub has it now.
func handleAccessPeople(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	f := r.PostForm
	on := f.Get("value") == "on"
	a := ops.ControlSetWorkerArgs{WriteArgs: newWriteArgs(), WorkerID: f.Get("worker_id"), UserManaged: &on,
		IfUserManaged: seenSwitch(f.Get("if_value"))}
	var res ops.WriteResult
	callErr := c.CallOp(r, ops.OpControlSetWorker, a, &res)
	var m ops.AccessMatrixResult
	if err := c.CallOp(r, ops.OpAccessMatrix, ops.AccessMatrixArgs{}, &m); err != nil {
		writeResultError(w, "The Workers could not be read: "+failureText(err))
		return
	}
	v := accessWorkersView(m, u.Admin)
	name := a.WorkerID
	for _, row := range v.Rows {
		if row.WorkerID == a.WorkerID {
			name = row.WorkerName
		}
	}
	switch {
	case callErr != nil:
		v.Error = "Nothing was changed: " + failureText(callErr)
	case on:
		v.Status = "Persons and API keys may use the sessions of " + name + " again. Sessions of other Workers still need a grant."
	default:
		v.Status = "Persons and API keys may no longer use the sessions of " + name + ". Sessions of other Workers are not affected: they need a grant either way."
	}
	writeFragmentTemplate(w, accessWorkersTemplates(), "access_workers_section", v)
}

var accessWorkersTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/_access_workers.html"))
})

// accessCSVHeader names the columns of the export, one line per pair.
var accessCSVHeader = []string{"source worker", "source session", "proof", "target worker", "target session", "granted", "in effect", "via", "blocked by"}

// accessCSVField keeps a spreadsheet from reading a name as a formula.
func accessCSVField(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// handleAccessCSV is GET /access.csv: the pairs of the rows the page shows
// with the same filters, in the long form.
func handleAccessCSV(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	var res ops.AccessMatrixResult
	if err := c.CallOp(r, ops.OpAccessMatrix, ops.AccessMatrixArgs{}, &res); err != nil {
		http.Error(w, "The access matrix could not be read.", http.StatusBadGateway)
		return
	}
	g := newAccessGrid(res, parseAccessQuery(r.URL.Query()))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="access.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write(accessCSVHeader)
	for _, p := range g.pairs() {
		src, tg := g.src[p.si], g.tg[p.ti]
		rec := []string{src.Worker, src.Session, src.Proof, tg.Worker, tg.Session, p.cell.Granted, p.cell.InEffect, p.cell.Via, p.cell.BlockedBy}
		for i := range rec {
			rec[i] = accessCSVField(rec[i])
		}
		_ = cw.Write(rec)
	}
	cw.Flush()
}

func init() {
	RegisterRoute(Route{Pattern: pathAccessCSV, Handler: userRoute(handleAccessCSV)})
}

func init() {
	RegisterPage(Page{Pattern: pathAccess, Title: "Access", Template: "access.html", Data: userPageData(accessData)})
	RegisterRoute(Route{Pattern: "POST " + pathAccess + "/workers/people", Handler: userRoute(handleAccessPeople)})
	RegisterNav(NavItem{Label: "Access", Path: pathAccess, Order: onboardingNavOrder + 15, Group: NavGroupAccess, Icon: "i-sessions"})
}
