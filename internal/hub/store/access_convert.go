package store

// The conversion of the master sessions into session grants (v0.34.0, one
// access model, DESIGN section 3.1). It runs once, when the Hub of the new
// release starts, after migration 0053, in one write transaction, as
// computation on the rows read in that transaction:
//
//   - every nomination (a master session by name, or an active bound
//     nomination still valid for the owner and key of its Worker) and every
//     target that its acceptances reach today, exactly as controlTargetsFrom
//     computes them, becomes one grant: from that session (tied to its
//     terminal for a bound nomination), to that target, at Control;
//   - the file and app boxes are set where the old decision gives that master
//     the action on that target, the pipe box for a master by name;
//   - the authority is owner for two Workers of one owner and admin
//     otherwise, standing on the owner of the calling Worker; a pair that
//     gives nothing today because of the owner rule is written suspended;
//   - the id of a converted grant is computed from its pair alone, so that a
//     restored backup converts to the same ids and the withdrawal list
//     deletes again what was revoked;
//   - one audit row per grant, one per setting that is not carried over, and
//     a summary row; the policy revision is raised once;
//   - the check of the caller (the equivalence of the old and the new
//     decision, the size of every access map) runs before the commit; an
//     error rolls everything back and the database stays on the old rules.
//
// The old tables are not changed.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// SuspendCauseConvertedOwnerRule is the suspend cause of a converted grant
// whose pair gave nothing before the conversion: the owner of the calling
// Worker had no access, or was neither an administrator nor the owner of
// the target (owner decision D7). An administrator approves or revokes it.
const SuspendCauseConvertedOwnerRule = "converted_owner_rule"

// Audit of the conversion.
const (
	// AuditActionAccessConvert is the summary row of the conversion.
	AuditActionAccessConvert = "access.convert"
	// AuditActionAccessConvertDrop is a setting that was not carried over.
	AuditActionAccessConvertDrop = "access.convert_drop"
	// AuditActionGrantCreate is the action of the row of a created grant.
	AuditActionGrantCreate = "grant.create"
)

// Reasons of a [ConvertDropped] entry beside those of the planner
// (control_convert.go).
const (
	// ConvertDropWithdrawn: the converted grant of this pair is on the
	// withdrawal list (it was revoked after an earlier conversion).
	ConvertDropWithdrawn = "withdrawn"
	// ConvertDropSourceOwnerGone: the Worker of the master has no owner; the
	// master reaches nothing today and no grant can name its owner.
	ConvertDropSourceOwnerGone = "source_owner_gone"
)

// ErrAccessConverted reports a conversion of a database that is converted.
var ErrAccessConverted = errors.New("store: the database is converted already")

// ConvertWorker is one Worker as the conversion reads it.
type ConvertWorker struct {
	OwnerID  string
	Pub      []byte
	Approved bool
}

// ConvertUser is one account as the conversion reads it.
type ConvertUser struct {
	// Active is the account's active flag; AnyRole that it holds a role;
	// Admin that it holds the administrator role.
	Active, AnyRole, Admin bool
}

// HasAccess reports whether the account may act at all: active with a role.
func (u ConvertUser) HasAccess() bool { return u.Active && u.AnyRole }

// ConvertAccept is one acceptance row (control_accept).
type ConvertAccept struct {
	TargetWorkerID, SourceWorkerID string
	// Sessions limits the row (nil: every session); an unreadable or empty
	// list allows nothing.
	Sessions  []string
	CreatedBy string
	CreatedAt int64
	// The boxes, and whether a box from before v0.26.0 counts only for a
	// bound master.
	FilesPull, FilesPush, AppsInstall                bool
	FilesPullBound, FilesPushBound, AppsInstallBound bool
}

// boxes returns the boxes of the row that count for a master of the kind.
func (a ConvertAccept) boxes(bound bool) (pull, push, apps bool) {
	return a.FilesPull && (bound || !a.FilesPullBound), a.FilesPush && (bound || !a.FilesPushBound),
		a.AppsInstall && (bound || !a.AppsInstallBound)
}

// covers reports whether the row reaches the session name ("" is the whole
// Worker: only a row without a session list).
func (a ConvertAccept) covers(name string) bool {
	if a.Sessions == nil {
		return true
	}
	return name != "" && slices.Contains(a.Sessions, name)
}

// ConvertNomination is one nomination as the old rules read it: its computed
// targets (the master's own Worker included where the old reader adds it).
type ConvertNomination struct {
	WorkerID, Session string
	// Incarnation is the terminal of a bound nomination ("" for one by name).
	Incarnation string
	Bound       bool
	Legacy      string
	CreatedBy   string
	CreatedAt   int64
	Targets     []ops.KeyResource
}

// AccessConversion is what the conversion read and wrote, for the check of
// the caller before the commit.
type AccessConversion struct {
	// Now is the time of the conversion (unix milliseconds).
	Now         int64
	Workers     map[string]ConvertWorker
	Users       map[string]ConvertUser
	Nominations []ConvertNomination
	// Accepts are the acceptance rows by target and source Worker.
	Accepts map[[2]string]ConvertAccept
	// Grants are the converted grants as written.
	Grants  []SessionGrantRow
	Dropped []ConvertDropped
	// AcceptAll are the Workers that accepted the masters of every Worker.
	AcceptAll map[string]bool
	// Facts are the facts of the access maps after the conversion, read in
	// its transaction.
	Facts AccessMapFacts
}

// GrantsOf returns the converted grants of the nomination n.
func (c AccessConversion) GrantsOf(n ConvertNomination) []SessionGrantRow {
	var out []SessionGrantRow
	for _, g := range c.Grants {
		if g.SourceWorkerID == n.WorkerID && g.SourceSession == n.Session && g.SourceIncarnation == n.Incarnation {
			out = append(out, g)
		}
	}
	return out
}

// ConvertSummary counts what the conversion did; it is the summary of the
// marker and of the audit row.
type ConvertSummary struct {
	Nominations      int            `json:"nominations"`
	BoundNominations int            `json:"bound_nominations"`
	LegacyLimits     int            `json:"legacy_limits"`
	AcceptAll        int            `json:"accept_all_workers"`
	Grants           int            `json:"grants"`
	Suspended        int            `json:"suspended"`
	Tied             int            `json:"tied"`
	Pipe             int            `json:"pipe"`
	WithBoxes        int            `json:"with_boxes"`
	PendingEndpoints int            `json:"pending_endpoints"`
	CrossOwner       int            `json:"cross_owner"`
	Dropped          map[string]int `json:"dropped"`
}

// ConvertOptions configure [Store.ConvertAccess].
type ConvertOptions struct {
	// Now is the time of the conversion (unix milliseconds); 0 is now.
	Now int64
	// Withdrawn are the grants on the withdrawal list: a converted grant with
	// one of their ids, or whose pair overlaps a withdrawn converted pair, is
	// not written again.
	Withdrawn ConvertWithdrawn
	// Check runs before the commit on what was read and written; an error
	// rolls the conversion back. Nil checks nothing.
	Check func(AccessConversion) error
}

// ConvertAccess converts the stored master sessions, acceptances and bound
// nominations into session grants in one transaction (see the file comment)
// and marks the database converted. A database that is converted already
// answers [ErrAccessConverted] and is left as it is. An error of the check
// rolls the transaction back; the database then stays on the old rules.
func (s *Store) ConvertAccess(ctx context.Context, o ConvertOptions) (ConvertSummary, error) {
	now := o.Now
	if now == 0 {
		now = NowMS()
	}
	var sum ConvertSummary
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, done, err := readAccessConversion(ctx, tx); err != nil {
			return err
		} else if done {
			return ErrAccessConverted
		}
		conv, err := planAccessConversion(ctx, tx, now, o.Withdrawn)
		if err != nil {
			return err
		}
		sum = summarize(conv)
		if err := s.writeConversion(ctx, tx, conv, sum); err != nil {
			return err
		}
		// The check compares what was stored: the converted grants are read
		// back in the transaction, and the maps are read as a converted
		// database reads them.
		if conv.Grants, err = convertedGrantsTx(ctx, tx); err != nil {
			return err
		}
		if conv.Facts, err = s.readAccessMapFactsAs(ctx, tx, true); err != nil {
			return err
		}
		if o.Check != nil {
			if err := o.Check(conv); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ConvertSummary{}, err
	}
	s.access.converted.Store(true)
	return sum, nil
}

// planAccessConversion reads the old tables in tx and computes the grants.
func planAccessConversion(ctx context.Context, tx *sql.Tx, now int64, withdrawn ConvertWithdrawn) (AccessConversion, error) {
	c := AccessConversion{Now: now, Workers: map[string]ConvertWorker{}, Users: map[string]ConvertUser{}, Accepts: map[[2]string]ConvertAccept{},
		AcceptAll: map[string]bool{}}
	if err := convertReadState(ctx, tx, &c); err != nil {
		return c, err
	}
	if err := convertReadNominations(ctx, tx, &c); err != nil {
		return c, err
	}
	// An acceptance that allows no session keeps its source out of "All
	// Workers" and gives no grant: it is reported, as every setting that is
	// not carried over.
	for _, a := range c.Accepts {
		if a.Sessions != nil && len(a.Sessions) == 0 {
			c.Dropped = append(c.Dropped, ConvertDropped{Reason: ConvertDropAcceptEmpty, SourceWorkerID: a.SourceWorkerID,
				TargetWorkerID: a.TargetWorkerID, Detail: "accepted for no session: no grant"})
		}
	}
	seen := map[string]bool{}
	for _, n := range c.Nominations {
		src := ConvertDropped{SourceWorkerID: n.WorkerID, SourceSession: n.Session, SourceIncarnation: n.Incarnation}
		drop := func(reason, targetWorker, targetSession, detail string) {
			d := src
			d.Reason, d.TargetWorkerID, d.TargetSession, d.Detail = reason, targetWorker, targetSession, detail
			c.Dropped = append(c.Dropped, d)
		}
		if n.Legacy != "" {
			if _, readable := parseConvertLimit(n.Legacy); !readable {
				drop(ConvertDropLimitUnreadable, "", "", "an unreadable v0.8 limit allows nothing")
			}
		}
		srcW := c.Workers[n.WorkerID]
		owner := c.Users[srcW.OwnerID]
		if srcW.OwnerID == "" {
			drop(ConvertDropSourceOwnerGone, "", "", "the Worker of this master session has no owner")
			continue
		}
		for _, t := range n.Targets {
			name := ""
			if t.Kind == ops.KeyResourceSession {
				if name = t.SessionName; name == "" {
					drop(ConvertDropEmptySessionName, t.WorkerID, "", "a session without a name is never reached")
					continue
				}
			}
			if t.WorkerID == n.WorkerID {
				drop(ConvertDropOwnWorker, t.WorkerID, name, "a grant inside one Worker is refused; its sessions share the local socket")
				continue
			}
			tgtW, ok := c.Workers[t.WorkerID]
			if !ok {
				drop(ConvertDropTargetWorkerGone, t.WorkerID, name, "the accepting Worker no longer exists")
				continue
			}
			id := ConvertedGrantID(n.WorkerID, n.Session, n.Incarnation, t.WorkerID, name)
			if seen[id] {
				continue
			}
			seen[id] = true
			if withdrawn.Covers(n.WorkerID, n.Session, n.Incarnation, t.WorkerID, name) {
				drop(ConvertDropWithdrawn, t.WorkerID, name, "this converted grant, or one that reaches the same sessions, was revoked before")
				continue
			}
			g := SessionGrantRow{ID: id, SourceScope: GrantSourceSession, SourceWorkerID: n.WorkerID, SourceSession: n.Session,
				SourceIncarnation: n.Incarnation, TargetWorkerID: t.WorkerID, TargetSession: name, Level: 3,
				Authority: GrantAuthorityAdmin, GrantedBy: srcW.OwnerID, SourceOwnerID: srcW.OwnerID, TargetOwnerID: tgtW.OwnerID,
				CreatedAt: n.CreatedAt, UpdatedAt: now, ConvertedFrom: GrantConvertedFromMaster, Pipe: !n.Bound}
			if srcW.OwnerID == tgtW.OwnerID {
				g.Authority = GrantAuthorityOwner
			}
			// The owner rule of master reach: the owner of the calling Worker
			// has access and is an administrator or owns the target.
			if !owner.HasAccess() || !owner.Admin && srcW.OwnerID != tgtW.OwnerID {
				at := now
				g.SuspendedAt, g.SuspendCause = &at, SuspendCauseConvertedOwnerRule
			}
			acc, explicit := c.Accepts[[2]string{t.WorkerID, n.WorkerID}]
			if explicit && acc.covers(name) {
				pull, push, apps := acc.boxes(n.Bound)
				g.FilesPull, g.FilesPush = pull, push
				// App install needs the Worker itself in today's reach: a
				// whole-Worker target for a master by name, every target for a
				// bound one.
				g.AppsInstall = apps && (n.Bound || name == "")
			}
			switch {
			case n.Bound:
				// The bound path has no first-seen fence on its targets.
				g.CreatedAt = now
			case name != "":
				// Both terminal fences use one time: the earlier of the
				// nomination and the acceptance that named the session.
				if explicit && acc.Sessions != nil && slices.Contains(acc.Sessions, name) && acc.CreatedAt < g.CreatedAt {
					g.CreatedAt = acc.CreatedAt
				}
			}
			c.Grants = append(c.Grants, g)
		}
	}
	sort.Slice(c.Grants, func(i, j int) bool { return c.Grants[i].ID < c.Grants[j].ID })
	return c, nil
}

// convertReadState reads the Workers, the users and the acceptances.
func convertReadState(ctx context.Context, tx *sql.Tx, c *AccessConversion) error {
	err := accessRows(ctx, tx, `SELECT id, owner_id, worker_pub, approval = 'approved' FROM workers`, func(r *sql.Rows) error {
		var id string
		var w ConvertWorker
		if err := r.Scan(&id, &w.OwnerID, &w.Pub, &w.Approved); err != nil {
			return err
		}
		c.Workers[id] = w
		return nil
	})
	if err != nil {
		return err
	}
	err = accessRows(ctx, tx, `SELECT u.id, u.active = 1,
		EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id),
		EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = 'admin') FROM users u`, func(r *sql.Rows) error {
		var id string
		var u ConvertUser
		if err := r.Scan(&id, &u.Active, &u.AnyRole, &u.Admin); err != nil {
			return err
		}
		c.Users[id] = u
		return nil
	})
	if err != nil {
		return err
	}
	err = accessRows(ctx, tx, `SELECT worker_id FROM worker_control WHERE accept_all = 1`, func(r *sql.Rows) error {
		var id string
		err := r.Scan(&id)
		c.AcceptAll[id] = true
		return err
	})
	if err != nil {
		return err
	}
	return accessRows(ctx, tx, `SELECT target_worker_id, source_worker_id, sessions_json, created_by, created_at,
		files_pull, files_push, apps_install, files_pull_bound, files_push_bound, apps_install_bound FROM control_accept`, func(r *sql.Rows) error {
		var a ConvertAccept
		var sess sql.NullString
		if err := r.Scan(&a.TargetWorkerID, &a.SourceWorkerID, &sess, &a.CreatedBy, &a.CreatedAt, &a.FilesPull, &a.FilesPush,
			&a.AppsInstall, &a.FilesPullBound, &a.FilesPushBound, &a.AppsInstallBound); err != nil {
			return err
		}
		if sess.Valid {
			// As today's readers: what does not parse allows nothing.
			_ = json.Unmarshal([]byte(sess.String), &a.Sessions)
			if a.Sessions == nil {
				a.Sessions = []string{}
			}
		}
		c.Accepts[[2]string{a.TargetWorkerID, a.SourceWorkerID}] = a
		return nil
	})
}

// convertReadNominations reads the nominations by name and the bound
// nominations, with their targets as the old readers compute them. A bound
// nomination that is not active, or that was made for another owner or key
// of its Worker, reaches nothing and is reported as dropped.
func convertReadNominations(ctx context.Context, tx *sql.Tx, c *AccessConversion) error {
	var named []ConvertNomination
	err := accessRows(ctx, tx, `SELECT worker_id, session_name, COALESCE(legacy_targets_json, ''), created_by, created_at
		FROM master_session ORDER BY worker_id, session_name`, func(r *sql.Rows) error {
		var n ConvertNomination
		if err := r.Scan(&n.WorkerID, &n.Session, &n.Legacy, &n.CreatedBy, &n.CreatedAt); err != nil {
			return err
		}
		named = append(named, n)
		return nil
	})
	if err != nil {
		return err
	}
	var bound []BoundMasterRow
	err = accessRows(ctx, tx, `SELECT `+boundMasterColumns+` FROM bound_master_session ORDER BY worker_id, session_name`, func(r *sql.Rows) error {
		b, err := scanBoundMaster(r)
		bound = append(bound, b)
		return err
	})
	if err != nil {
		return err
	}
	for _, b := range bound {
		d := ConvertDropped{SourceWorkerID: b.WorkerID, SourceSession: b.SessionName, SourceIncarnation: b.IncarnationID}
		w, ok := c.Workers[b.WorkerID]
		switch {
		case !b.Active:
			d.Reason, d.Detail = ConvertDropBoundInactive, "the bound nomination is not active"
		case !ok || w.OwnerID != b.OwnerID || string(w.Pub) != string(b.WorkerPub):
			d.Reason, d.Detail = ConvertDropBoundStale, "the bound nomination was made for another owner or key of the Worker"
		case b.IncarnationID == "":
			d.Reason, d.Detail = ConvertDropBoundStale, "a bound nomination without an incarnation cannot stay verified"
		default:
			var created int64
			// The time of the decision: changed_at of the slot; who decided it:
			// the actor of the last request that nominated this terminal.
			if err := tx.QueryRowContext(ctx, `SELECT changed_at FROM bound_master_session WHERE worker_id = ? AND session_name = ?`,
				b.WorkerID, b.SessionName).Scan(&created); err != nil {
				return err
			}
			// The request that moved the slot to its current generation (a
			// later request that changed nothing does not count).
			var by sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT actor FROM bound_master_request WHERE worker_id = ?
				AND json_extract(decision, '$.session_name') = ? AND json_extract(decision, '$.incarnation_id') = ?
				AND json_extract(decision, '$.master') = 1 AND json_extract(decision, '$.if_generation') = ?
				ORDER BY rowid LIMIT 1`, b.WorkerID, b.SessionName, b.IncarnationID, int64(b.Generation)-1).Scan(&by); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			named = append(named, ConvertNomination{WorkerID: b.WorkerID, Session: b.SessionName, Incarnation: b.IncarnationID,
				Bound: true, Legacy: b.LegacyTargetsJSON, CreatedAt: created, CreatedBy: by.String})
			continue
		}
		c.Dropped = append(c.Dropped, d)
	}
	for _, n := range named {
		if _, ok := c.Workers[n.WorkerID]; !ok {
			c.Dropped = append(c.Dropped, ConvertDropped{Reason: ConvertDropSourceWorkerGone, SourceWorkerID: n.WorkerID,
				SourceSession: n.Session, SourceIncarnation: n.Incarnation, Detail: "the Worker of this master session no longer exists"})
			continue
		}
		targets, err := controlTargetsFrom(ctx, tx, n.WorkerID, n.Legacy)
		if err != nil {
			return err
		}
		for _, t := range targets {
			n.Targets = append(n.Targets, ops.KeyResource{Kind: t.Kind, WorkerID: t.WorkerID, SessionName: t.SessionName})
		}
		if len(n.Targets) == 0 {
			c.Dropped = append(c.Dropped, ConvertDropped{Reason: ConvertDropAcceptEmpty, SourceWorkerID: n.WorkerID,
				SourceSession: n.Session, SourceIncarnation: n.Incarnation, Detail: "no Worker accepts this master session: no grant"})
		}
		c.Nominations = append(c.Nominations, n)
	}
	return nil
}

// summarize counts what the conversion does.
func summarize(c AccessConversion) ConvertSummary {
	s := ConvertSummary{Dropped: map[string]int{}, AcceptAll: len(c.AcceptAll)}
	for _, n := range c.Nominations {
		s.Nominations++
		if n.Bound {
			s.BoundNominations++
		}
		if n.Legacy != "" {
			s.LegacyLimits++
		}
	}
	pending := map[string]bool{}
	for _, g := range c.Grants {
		s.Grants++
		if g.SuspendedAt != nil {
			s.Suspended++
		}
		if g.Tied() {
			s.Tied++
		}
		if g.Pipe {
			s.Pipe++
		}
		if g.FilesPull || g.FilesPush || g.AppsInstall {
			s.WithBoxes++
		}
		if g.SourceOwnerID != g.TargetOwnerID {
			s.CrossOwner++
		}
		for _, id := range []string{g.SourceWorkerID, g.TargetWorkerID} {
			if !c.Workers[id].Approved {
				pending[id] = true
			}
		}
	}
	s.PendingEndpoints = len(pending)
	for _, d := range c.Dropped {
		s.Dropped[d.Reason]++
	}
	return s
}

// writeConversion writes the grants, the audit rows, the marker and the
// policy mark of the conversion in tx.
func (s *Store) writeConversion(ctx context.Context, tx *sql.Tx, c AccessConversion, sum ConvertSummary) error {
	accept := func(g SessionGrantRow) (by string, at int64, all bool) {
		if a, ok := c.Accepts[[2]string{g.TargetWorkerID, g.SourceWorkerID}]; ok {
			return a.CreatedBy, a.CreatedAt, false
		}
		return "", 0, true
	}
	nominated := map[[3]string]ConvertNomination{}
	for _, n := range c.Nominations {
		nominated[[3]string{n.WorkerID, n.Session, n.Incarnation}] = n
	}
	for _, g := range c.Grants {
		if err := insertSessionGrant(ctx, tx, g, g.CreatedAt, g.UpdatedAt); err != nil {
			return fmt.Errorf("store: write a converted grant: %w", err)
		}
		n := nominated[[3]string{g.SourceWorkerID, g.SourceSession, g.SourceIncarnation}]
		detail := "converted_from=master level=control authority=" + g.Authority + " stands_on=" + auditValue(g.GrantedBy) +
			" pipe=" + strconv.FormatBool(g.Pipe) + " tied=" + strconv.FormatBool(g.Tied()) +
			" files_pull=" + strconv.FormatBool(g.FilesPull) + " files_push=" + strconv.FormatBool(g.FilesPush) +
			" apps_install=" + strconv.FormatBool(g.AppsInstall) +
			" nominated_by=" + auditValue(n.CreatedBy) + " nominated_at=" + strconv.FormatInt(n.CreatedAt, 10)
		if by, at, all := accept(g); all {
			detail += " accepted=all_workers"
		} else {
			detail += " accepted_by=" + auditValue(by) + " accepted_at=" + strconv.FormatInt(at, 10)
		}
		if g.SuspendedAt != nil {
			detail += " suspended=" + g.SuspendCause
		}
		target := g.TargetWorkerID + ":*"
		if g.TargetSession != "" {
			target = g.TargetWorkerID + ":" + g.TargetSession
		}
		if err := s.insertReplayedAudit(ctx, tx, AuditRow{ID: NewID(), TS: c.Now, Actor: "system", Action: AuditActionGrantCreate,
			Target: target, Outcome: "success", Source: GrantSourceAudit(g), GrantID: g.ID, Detail: detail}); err != nil {
			return err
		}
	}
	for _, d := range c.Dropped {
		target := d.TargetWorkerID
		if d.TargetWorkerID != "" {
			target += ":" + auditValue(d.TargetSession)
		}
		source := ""
		if d.SourceWorkerID != "" {
			source = d.SourceWorkerID + ":" + d.SourceSession
		}
		if err := s.insertReplayedAudit(ctx, tx, AuditRow{ID: NewID(), TS: c.Now, Actor: "system", Action: AuditActionAccessConvertDrop,
			Target: target, Outcome: "success", Source: source, Detail: "reason=" + d.Reason}); err != nil {
			return err
		}
	}
	b, err := json.Marshal(sum)
	if err != nil {
		return err
	}
	detail := "grants=" + strconv.Itoa(sum.Grants) + " suspended=" + strconv.Itoa(sum.Suspended) + " tied=" + strconv.Itoa(sum.Tied) +
		" pipe=" + strconv.Itoa(sum.Pipe) + " nominations=" + strconv.Itoa(sum.Nominations) +
		" bound_nominations=" + strconv.Itoa(sum.BoundNominations) + " legacy_limits=" + strconv.Itoa(sum.LegacyLimits) +
		" accept_all_workers=" + strconv.Itoa(sum.AcceptAll) + " pending_endpoints=" + strconv.Itoa(sum.PendingEndpoints) +
		" cross_owner=" + strconv.Itoa(sum.CrossOwner) + " dropped=" + strconv.Itoa(len(c.Dropped))
	if err := s.insertReplayedAudit(ctx, tx, AuditRow{ID: NewID(), TS: c.Now, Actor: "system", Action: AuditActionAccessConvert,
		Target: "access", Outcome: "success", Detail: detail}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO access_conversion (id, converted_at, summary) VALUES (1, ?, ?)`, c.Now, string(b)); err != nil {
		return fmt.Errorf("store: write the conversion marker: %w", err)
	}
	// Every connected Worker receives one new map.
	return s.MarkPolicyTx(ctx, tx, true)
}

// convertedGrantsTx reads back the grants that the conversion wrote.
func convertedGrantsTx(ctx context.Context, tx *sql.Tx) ([]SessionGrantRow, error) {
	var out []SessionGrantRow
	err := accessRows(ctx, tx, `SELECT `+sessionGrantCols+` FROM session_grant WHERE converted_from = 'master' ORDER BY id`, func(r *sql.Rows) error {
		g, err := scanSessionGrant(r)
		out = append(out, g)
		return err
	})
	return out, err
}

// auditValue is v as an audit detail value: "none" for empty.
func auditValue(v string) string {
	if v == "" {
		return "none"
	}
	return v
}
