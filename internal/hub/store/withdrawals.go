package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The withdrawal list (epic E7): the file withdrawals.log in the data
// directory, beside the database. Every final withdrawal adds one line to it,
// and syncs the file, before its database transaction commits; a line that
// cannot be written fails the withdrawal. A line holds no secret, only the
// kind, the id of the object, the Worker key of a removal, the count of uses
// of a used code or one-time key, and the time. The file is private to the
// user that runs the Hub, like the database.
//
// The backup archive does not contain the file and a restore never replaces
// it, so a database restored from an older copy meets the present list.
// [Store.ApplyWithdrawals] applies the list to the database at every Hub start
// and at the end of "minion hub restore".

// WithdrawalsFile is the withdrawal list in the data directory.
const WithdrawalsFile = "withdrawals.log"

// Kinds of a line of the withdrawal list.
const (
	// WithdrawalWorkerRemoved is a removed Worker: its id and its key
	// (WorkerPub). Every tombstone writes one.
	WithdrawalWorkerRemoved = "worker_removed"
	// WithdrawalAPIKeyRevoked is a revoked API key.
	WithdrawalAPIKeyRevoked = "api_key_revoked"
	// WithdrawalGrantRevoked is a revoked session grant.
	WithdrawalGrantRevoked = "grant_revoked"
	// WithdrawalInvitationKeyRevoked is a revoked invitation key (also by a
	// rotation of the Hub root).
	WithdrawalInvitationKeyRevoked = "invitation_key_revoked"
	// WithdrawalInvitationCodeRevoked is a revoked invitation code, or one
	// that a rotation of the Hub root retired.
	WithdrawalInvitationCodeRevoked = "invitation_code_revoked"
	// WithdrawalInvitationKeyUsed is a use of a one-time invitation key, with
	// the count of its uses after it (Uses).
	WithdrawalInvitationKeyUsed = "invitation_key_used"
	// WithdrawalInvitationCodeUsed is a use of an invitation code, with the
	// count of its uses after it (Uses).
	WithdrawalInvitationCodeUsed = "invitation_code_used"
	// WithdrawalRDPDesktopRemoved is a deleted saved RDP desktop (a
	// Hub-hosted desktop Worker): a restored older copy never lists it
	// again, and its desktop grants go with it.
	WithdrawalRDPDesktopRemoved = "rdp_desktop_removed"
	// WithdrawalRDPDesktopGrantRevoked is a revoked desktop grant.
	WithdrawalRDPDesktopGrantRevoked = "rdp_desktop_grant_revoked"
)

// Withdrawal is one line of the withdrawal list.
type Withdrawal struct {
	Kind string `json:"kind"`
	// ID is the id of the Worker, API key, grant, invitation key or code.
	ID string `json:"id"`
	// WorkerPub is the public key of a removed Worker.
	WorkerPub []byte `json:"worker_pub,omitempty"`
	// Uses is the count of uses of a used code or one-time key.
	Uses int `json:"uses,omitempty"`
	// InfraKey names the secret of a revoked infrastructure key file row
	// ([InfraKeyRef]): its id is new each time the file is first loaded into
	// a database, so a restored copy from before that load knows the key
	// under another id.
	InfraKey string `json:"infra_key,omitempty"`
	// Removal is who removed a removed Worker and the success audit record of
	// that removal: a replay of a removal whose transaction did not commit
	// restores both. Absent in a line of an earlier release.
	Removal *WorkerRemoval `json:"removal,omitempty"`
	// Pair is the pair of a revoked grant that the conversion of a master
	// session wrote (v0.34.0): a backup from before the conversion may hold
	// settings that convert the same reach under another pair (an
	// acceptance narrowed or broadened since), so the conversion and the old
	// rules skip every pair that overlaps it, not only its id.
	Pair *GrantPair `json:"pair,omitempty"`
	// At is the time of the withdrawal.
	At ops.Timestamp `json:"at"`
}

// GrantPair is the source and the target of a grant: the source Worker,
// session and terminal (incarnation, "" for none) and the target Worker and
// session ("" for every shared session of the Worker).
type GrantPair struct {
	SourceWorkerID    string `json:"source_worker_id"`
	SourceSession     string `json:"source_session"`
	SourceIncarnation string `json:"source_incarnation,omitempty"`
	TargetWorkerID    string `json:"target_worker_id"`
	TargetSession     string `json:"target_session,omitempty"`
}

// Overlaps reports whether p and the pair of one source and target reach the
// same target sessions in part: the same source Worker and session (tied to
// any terminal or none: a grant can be tied and untied after the
// conversion), the same target Worker, and a target session that is the
// same, or the whole Worker on either side.
func (p GrantPair) Overlaps(sourceWorker, session, _, targetWorker, targetSession string) bool {
	return p.SourceWorkerID == sourceWorker && p.SourceSession == session &&
		p.TargetWorkerID == targetWorker && (p.TargetSession == "" || targetSession == "" || p.TargetSession == targetSession)
}

// AuditActionWorkerRemove is the audit action of a Worker removal.
const AuditActionWorkerRemove = "worker.remove"

// WorkerRemoval is who removed a Worker (the tombstone's removed_by), and the
// id and detail of the success audit record of the removal, with the action
// [AuditActionWorkerRemove] and the outcome "ok". None of it is a secret.
type WorkerRemoval struct {
	By       string `json:"by"`
	ActingAs string `json:"acting_as,omitempty"`
	AuditID  string `json:"audit_id,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// InfraKeyRef is the name of the infrastructure key with the secret hash
// hash in the withdrawal list: a hash of the secret hash, which is no secret.
func InfraKeyRef(hash []byte) string {
	sum := sha256.Sum256(append([]byte("minion withdrawal infra key\x00"), hash...))
	return hex.EncodeToString(sum[:])
}

// infraKeyRevoked reports whether the list in dir holds a revocation of the
// infrastructure key with the secret hash hash.
func infraKeyRevoked(dir string, hash []byte) (bool, error) {
	list, err := ReadWithdrawals(dir)
	if err != nil {
		return false, err
	}
	ref := InfraKeyRef(hash)
	for _, w := range list {
		if w.Kind == WithdrawalInvitationKeyRevoked && w.InfraKey == ref {
			return true, nil
		}
	}
	return false, nil
}

// invitationKeyRevoked returns the line of the revocation of the invitation
// key id, read in tx: the line of the infrastructure key file row also names
// its secret.
func invitationKeyRevoked(ctx context.Context, tx *sql.Tx, id string, atMS int64) (Withdrawal, error) {
	w := Withdrawal{Kind: WithdrawalInvitationKeyRevoked, ID: id, At: withdrawalAt(atMS)}
	var source string
	var hash []byte
	if err := tx.QueryRowContext(ctx, `SELECT source, secret_hash FROM invitation_keys WHERE id = ?`, id).Scan(&source, &hash); err != nil {
		return Withdrawal{}, fmt.Errorf("store: read invitation key: %w", err)
	}
	if source == InvitationSourceInfraFile {
		w.InfraKey = InfraKeyRef(hash)
	}
	return w, nil
}

// withdrawalAt converts unix milliseconds to the time of a line.
func withdrawalAt(ms int64) ops.Timestamp { return ops.Timestamp(FromUnixMS(ms)) }

// appendWithdrawals appends one line per withdrawal to the list and syncs
// the file. The caller runs it inside the transaction of the withdrawals,
// after their database change, so that an error rolls the change back.
func (s *Store) appendWithdrawals(ws ...Withdrawal) error {
	if len(ws) == 0 {
		return nil
	}
	var buf []byte
	for _, w := range ws {
		line, err := json.Marshal(w)
		if err != nil {
			return withdrawalListError{fmt.Errorf("store: write the withdrawal list: %w", err)}
		}
		buf = append(append(buf, line...), '\n')
	}
	s.withdrawMu.Lock()
	defer s.withdrawMu.Unlock()
	if err := appendWithdrawalLines(filepath.Join(s.dir, WithdrawalsFile), buf); err != nil {
		return withdrawalListError{fmt.Errorf("store: write the withdrawal list: %w", err)}
	}
	return nil
}

// withdrawalListError is an error of the withdrawal list itself (reading or
// writing the file), as distinct from an error of the database.
type withdrawalListError struct{ error }

func (e withdrawalListError) Unwrap() error { return e.error }

// ensureWithdrawalList creates the list, empty and private, when it does not
// exist yet, so that a Hub with no withdrawal has its list as well: a restore
// over a database that cannot be read then finds it.
func (s *Store) ensureWithdrawalList() error {
	s.withdrawMu.Lock()
	defer s.withdrawMu.Unlock()
	p := filepath.Join(s.dir, WithdrawalsFile)
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return withdrawalListError{fmt.Errorf("store: write the withdrawal list: %w", err)}
		}
		return nil
	}
	f, err := createPrivate(p)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	}
	if err != nil {
		return withdrawalListError{fmt.Errorf("store: write the withdrawal list: %w", err)}
	}
	syncWithdrawalsDir(s.dir)
	return nil
}

// appendWithdrawalLines appends buf to the list at p. A list that does not
// exist yet is written whole, private and synced, under a temporary name and
// only then given its name, so that a list that exists is never one whose
// first lines were cut short. A last line without its line end (a write that
// failed half way, whose withdrawal did not commit) is ended first, so that
// it never swallows the next line.
func appendWithdrawalLines(p string, buf []byte) (err error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_APPEND, 0)
	if errors.Is(err, os.ErrNotExist) {
		switch nerr := newWithdrawalList(p, buf); {
		case nerr == nil:
			return nil
		case !errors.Is(nerr, os.ErrExist):
			return nerr
		}
		f, err = os.OpenFile(p, os.O_RDWR|os.O_APPEND, 0)
	}
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if n := st.Size(); n > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], n-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			buf = append([]byte{'\n'}, buf...)
		}
	}
	if _, err := f.Write(buf); err != nil {
		return err
	}
	return f.Sync()
}

// linkWithdrawals is os.Link; tests replace it to play a file system without
// hard links.
var linkWithdrawals = os.Link

// newWithdrawalList writes a new list at p with buf: into a private temporary
// file beside it, synced, then linked to p (renamed on a file system without
// hard links), which must not exist (an error that matches os.ErrExist
// otherwise).
func newWithdrawalList(p string, buf []byte) error {
	tmp, err := createPrivateTemp(filepath.Dir(p), "."+WithdrawalsFile+".new-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	_, err = tmp.Write(buf)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	switch err := linkWithdrawals(name, p); {
	case errors.Is(err, os.ErrExist):
		return err
	case err != nil:
		// No hard links here: a rename, after the check that the list
		// still does not exist (its writers hold withdrawMu).
		if _, serr := os.Lstat(p); serr == nil {
			return &os.LinkError{Op: "link", Old: name, New: p, Err: os.ErrExist}
		}
		if err := os.Rename(name, p); err != nil {
			return err
		}
	}
	syncWithdrawalsDir(filepath.Dir(p))
	return nil
}

// syncWithdrawalsDir makes the entry of a new list durable. Best effort: a
// file system that cannot sync a directory still keeps the file.
func syncWithdrawalsDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// ReadWithdrawals reads the withdrawal list of the data directory dir, in
// the order it was written. A missing list has no lines. A line that cannot
// be read (a write that failed half way, whose withdrawal did not commit) is
// skipped.
func ReadWithdrawals(dir string) ([]Withdrawal, error) {
	b, err := os.ReadFile(filepath.Join(dir, WithdrawalsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, withdrawalListError{fmt.Errorf("store: read the withdrawal list: %w", err)}
	}
	var out []Withdrawal
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var w Withdrawal
		if err := json.Unmarshal(line, &w); err != nil || w.Kind == "" || w.ID == "" {
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

// AuditActionGrantRevoke is the audit action of a grant that a person revoked
// (operation grant_revoke). Its row, with the outcome "success", commits with
// the delete of the grant, so the audit log is where the database holds the
// grants that were revoked.
const AuditActionGrantRevoke = "grant.revoke"

// WithdrawalsApplied is what [Store.ApplyWithdrawals] did.
type WithdrawalsApplied struct {
	// Applied counts, per kind, the lines of the list that changed the
	// database: withdrawals that it did not hold (a restored older copy, or a
	// transaction that did not commit after its line was written) and holds
	// again.
	Applied map[string]int
	// Added is the number of withdrawals that the database held and the list
	// lacked, now appended to the list. A list that was missing is built
	// this way.
	Added int
}

// Total is the number of lines that changed the database.
func (a WithdrawalsApplied) Total() int {
	n := 0
	for _, c := range a.Applied {
		n += c
	}
	return n
}

// withdrawalTables names the table that each kind of line changes. A line of
// a kind whose table the schema of the database does not have is skipped, as
// is a line of an unknown kind.
var withdrawalTables = map[string]string{
	WithdrawalWorkerRemoved:          "worker_tombstones",
	WithdrawalAPIKeyRevoked:          "api_keys",
	WithdrawalGrantRevoked:           "session_grant",
	WithdrawalInvitationKeyRevoked:   "invitation_keys",
	WithdrawalInvitationKeyUsed:      "invitation_keys",
	WithdrawalInvitationCodeRevoked:  "invitation_codes",
	WithdrawalInvitationCodeUsed:     "invitation_codes",
	WithdrawalRDPDesktopRemoved:      "rdp_desktops",
	WithdrawalRDPDesktopGrantRevoked: "rdp_desktop_grants",
}

// ApplyWithdrawals applies the withdrawal list of the data directory to the
// database, in one transaction, on the schema the database has:
//
//   - a removed Worker key gets its tombstone, also when the database has no
//     Worker row for it; a Worker row with that key is removed as the
//     removal removes it (its bound API keys revoked, its trust and session
//     control rows deleted, the row replaced by the tombstone);
//   - an API key, an invitation key or an invitation code that the database
//     holds as live is revoked again, and a revoked grant that it holds is
//     deleted again;
//   - a one-time key or a code gets back at least the count of uses that the
//     list knows; a code that is used up loses its sealed value;
//   - an object that the database does not know is skipped, and so is a line
//     of a kind whose table the schema does not have.
//
// In the same transaction every final withdrawal that the database holds and
// the list lacks is appended to the list: its tombstones, its revoked API
// keys, invitation keys and codes (retired codes among them), the uses of its one-time keys and codes,
// and the grants its audit log records as revoked. A list that does not exist
// yet is created, empty when there is nothing to add. It can be repeated: a
// second run changes nothing. The Hub runs it at every start, after the
// migrations and before any endpoint opens, and "minion hub restore" at its
// end; there is no way to skip it.
func (s *Store) ApplyWithdrawals(ctx context.Context) (WithdrawalsApplied, error) {
	out := WithdrawalsApplied{Applied: map[string]int{}}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		list, err := ReadWithdrawals(s.dir)
		if err != nil {
			return err
		}
		tables, err := schemaTables(ctx, tx)
		if err != nil {
			return err
		}
		last := lastRemovalLines(list)
		for i, w := range list {
			if !tables[withdrawalTables[w.Kind]] {
				continue
			}
			if w.Kind == WithdrawalWorkerRemoved && last[string(w.WorkerPub)] != i {
				continue
			}
			changed, err := s.applyWithdrawal(ctx, tx, w)
			if err != nil {
				return fmt.Errorf("store: apply the withdrawal list (%s %s): %w", w.Kind, w.ID, err)
			}
			if changed {
				out.Applied[w.Kind]++
			}
		}
		held, err := heldWithdrawals(ctx, tx, tables)
		if err != nil {
			return fmt.Errorf("store: read the withdrawals of the database: %w", err)
		}
		missing := withdrawalsNotIn(list, held)
		out.Added = len(missing)
		if len(missing) == 0 {
			// A Hub with nothing to add has its list all the same.
			return s.ensureWithdrawalList()
		}
		return s.appendWithdrawals(missing...)
	})
	if err != nil {
		return WithdrawalsApplied{}, err
	}
	return out, nil
}

// lastRemovalLines maps the key of every removed Worker of list to the index
// of its last removal line. Each attempt to remove a Worker writes its line
// before its transaction commits, and a committed removal ends the attempts,
// so the last line is the one that committed: the replay applies only it,
// with its actor and audit record, not those of an attempt that failed.
func lastRemovalLines(list []Withdrawal) map[string]int {
	last := map[string]int{}
	for i, w := range list {
		if w.Kind == WithdrawalWorkerRemoved {
			last[string(w.WorkerPub)] = i
		}
	}
	return last
}

// KeepWithdrawals adds to the withdrawal list of the data directory dir the
// final withdrawals that its database holds and the list lacks, and returns
// how many it added. It neither migrates nor changes the database. [Restore]
// runs it once the archive passed and before it replaces the database, and
// replaces nothing when it fails, so that a withdrawal
// that only this database holds (a removal made by a Hub older than
// v0.27.0, which kept no list) is applied to the restored database too. A
// directory without a database has nothing to keep.
func KeepWithdrawals(ctx context.Context, dir string) (int, error) {
	dbPath := filepath.Join(dir, DBFile)
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	db, err := sql.Open("sqlite", dsn(dbPath))
	if err != nil {
		return 0, fmt.Errorf("store: open database: %w", err)
	}
	defer func() { _ = db.Close() }()
	s := &Store{db: db, dir: dir}
	n := 0
	err = Tx(ctx, db, func(tx *sql.Tx) error {
		list, err := ReadWithdrawals(dir)
		if err != nil {
			return err
		}
		tables, err := schemaTables(ctx, tx)
		if err != nil {
			return err
		}
		held, err := heldWithdrawals(ctx, tx, tables)
		if err != nil {
			return fmt.Errorf("store: read the withdrawals of the database: %w", err)
		}
		missing := withdrawalsNotIn(list, held)
		n = len(missing)
		return s.appendWithdrawals(missing...)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// schemaTables returns the names of the tables of the database.
func schemaTables(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, fmt.Errorf("store: read the schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("store: read the schema: %w", err)
		}
		out[name] = true
	}
	return out, rows.Err()
}

// msOr returns the time of a line in unix milliseconds, or now for a line
// without one.
func (w Withdrawal) msOr(now int64) int64 {
	if w.At.IsZero() {
		return now
	}
	return UnixMS(w.At.Time())
}

// applyWithdrawal applies one line in tx and reports whether it changed the
// database.
func (s *Store) applyWithdrawal(ctx context.Context, tx *sql.Tx, w Withdrawal) (bool, error) {
	at := w.msOr(NowMS())
	switch w.Kind {
	case WithdrawalWorkerRemoved:
		return s.applyWorkerRemoved(ctx, tx, w, at)
	case WithdrawalAPIKeyRevoked:
		return rowsChanged(tx.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, at, w.ID))
	case WithdrawalGrantRevoked:
		changed, err := rowsChanged(tx.ExecContext(ctx, `DELETE FROM session_grant WHERE id = ?`, w.ID))
		if err != nil || w.Pair == nil {
			return changed, err
		}
		// A revoked converted grant also ends every converted grant that
		// reaches the same sessions under another pair (a database converted
		// from other settings of the same masters). An ordinary grant stays.
		p := *w.Pair
		more, err := rowsChanged(tx.ExecContext(ctx, `DELETE FROM session_grant WHERE converted_from = 'master'
			AND source_scope = 'session' AND source_worker_id = ? AND source_session = ? AND target_worker_id = ?
			AND (? = '' OR target_session = '' OR target_session = ?)`,
			p.SourceWorkerID, p.SourceSession, p.TargetWorkerID, p.TargetSession, p.TargetSession))
		return changed || more, err
	case WithdrawalInvitationKeyRevoked:
		changed, err := rowsChanged(tx.ExecContext(ctx,
			`UPDATE invitation_keys SET revoked = 1, revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND revoked = 0`, at, w.ID))
		if err != nil || changed || w.InfraKey == "" {
			return changed, err
		}
		return revokeInfraKeyByRef(ctx, tx, w.InfraKey, at)
	case WithdrawalInvitationKeyUsed:
		return rowsChanged(tx.ExecContext(ctx, `UPDATE invitation_keys SET uses = ?1 WHERE id = ?2 AND uses < ?1`, w.Uses, w.ID))
	case WithdrawalInvitationCodeRevoked:
		// A retired code is not live: a rotation retires the codes it ends.
		return rowsChanged(tx.ExecContext(ctx,
			`UPDATE invitation_codes SET revoked_at = ?, code_sealed = NULL WHERE id = ? AND revoked_at IS NULL AND retired_at IS NULL`, at, w.ID))
	case WithdrawalInvitationCodeUsed:
		return rowsChanged(tx.ExecContext(ctx,
			`UPDATE invitation_codes SET uses = ?1, code_sealed = CASE WHEN ?1 >= max_uses THEN NULL ELSE code_sealed END
			  WHERE id = ?2 AND uses < ?1`, w.Uses, w.ID))
	case WithdrawalRDPDesktopRemoved:
		// Its desktop grants cascade with it.
		return rowsChanged(tx.ExecContext(ctx, `DELETE FROM rdp_desktops WHERE id = ?`, w.ID))
	case WithdrawalRDPDesktopGrantRevoked:
		return rowsChanged(tx.ExecContext(ctx, `DELETE FROM rdp_desktop_grants WHERE id = ?`, w.ID))
	}
	return false, nil
}

// revokeInfraKeyByRef revokes the live infrastructure key file row whose
// secret the list names by ref (a row that a later first load of the file
// created under a new id).
func revokeInfraKeyByRef(ctx context.Context, tx *sql.Tx, ref string, at int64) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, secret_hash FROM invitation_keys WHERE source = ? AND revoked = 0`, InvitationSourceInfraFile)
	if err != nil {
		return false, err
	}
	var ids []string
	for rows.Next() {
		var id string
		var hash []byte
		if err := rows.Scan(&id, &hash); err != nil {
			_ = rows.Close()
			return false, err
		}
		if InfraKeyRef(hash) == ref {
			ids = append(ids, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, err
	}
	changed := false
	for _, id := range ids {
		c, err := rowsChanged(tx.ExecContext(ctx,
			`UPDATE invitation_keys SET revoked = 1, revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND revoked = 0`, at, id))
		if err != nil {
			return false, err
		}
		changed = changed || c
	}
	return changed, nil
}

func rowsChanged(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// applyWorkerRemoved gives the removed key of w its tombstone. A Worker row
// with that key goes the way of a removal (internal/hub/server,
// mod_workers_remove.go): its bound API keys are revoked, its trust and
// session control rows deleted and the row replaced by the tombstone. With no
// such row the tombstone keeps the Worker id of the line and the time of the
// removal.
func (s *Store) applyWorkerRemoved(ctx context.Context, tx *sql.Tx, w Withdrawal, at int64) (bool, error) {
	if len(w.WorkerPub) != 32 {
		return false, nil
	}
	t := TombstoneRow{WorkerID: w.ID, Pub: w.WorkerPub, Kind: WorkerKindPrivate, CreatedAt: at, RemovedAt: at}
	err := tx.QueryRowContext(ctx, `SELECT id, name, owner_id, kind, created_at FROM workers WHERE worker_pub = ?`, w.WorkerPub).
		Scan(&t.WorkerID, &t.Name, &t.OwnerID, &t.Kind, &t.CreatedAt)
	found := err == nil
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return false, fmt.Errorf("read worker: %w", err)
	default:
		if _, err := tx.ExecContext(ctx,
			`UPDATE api_keys SET revoked_at = ? WHERE revoked_at IS NULL AND bound_worker_id = ?`, at, t.WorkerID); err != nil {
			return false, fmt.Errorf("revoke the API keys of the worker: %w", err)
		}
		if _, err := s.DeleteTrustOfWorker(ctx, tx, t.WorkerID); err != nil {
			return false, err
		}
		if _, err := s.DeleteSessionControlOfWorker(ctx, tx, t.WorkerID); err != nil {
			return false, err
		}
		if err := deleteWorkerRow(ctx, tx, t.WorkerID); err != nil {
			return false, err
		}
	}
	var rm WorkerRemoval
	if w.Removal != nil {
		rm = *w.Removal
	}
	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO worker_tombstones (worker_pub, worker_id, name, owner_id, kind, created_at, removed_at, removed_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Pub, t.WorkerID, t.Name, t.OwnerID, t.Kind, t.CreatedAt, t.RemovedAt, rm.By)
	if err != nil {
		return false, fmt.Errorf("insert tombstone: %w", err)
	}
	inserted, err := rowsChanged(res, nil)
	if err != nil {
		return false, err
	}
	// The success audit record commits with the tombstone: a tombstone that
	// was missing means a record that is missing too, unless it is there
	// under its id already.
	if inserted && rm.AuditID != "" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE id = ?`, rm.AuditID).Scan(&n); err != nil {
			return false, fmt.Errorf("read the audit record of the removal: %w", err)
		}
		if n == 0 {
			row := AuditRow{
				ID: rm.AuditID, TS: t.RemovedAt, Actor: rm.By, ActingAs: rm.ActingAs, Action: AuditActionWorkerRemove,
				Target: t.WorkerID, Outcome: "ok", Detail: rm.Detail,
			}
			if err := s.insertReplayedAudit(ctx, tx, row); err != nil {
				return false, err
			}
		}
	}
	return found || inserted, nil
}

// heldWithdrawals returns the final withdrawals that the database holds, as
// lines of the list, for the tables the schema has.
func heldWithdrawals(ctx context.Context, tx *sql.Tx, tables map[string]bool) ([]Withdrawal, error) {
	now := NowMS()
	line := func(kind, id string, pub []byte, uses int, atMS int64) Withdrawal {
		if atMS <= 0 {
			atMS = now
		}
		return Withdrawal{Kind: kind, ID: id, WorkerPub: pub, Uses: uses, At: withdrawalAt(atMS)}
	}
	var out []Withdrawal
	query := func(table, q string, scan func(*sql.Rows) (Withdrawal, error)) error {
		if !tables[table] {
			return nil
		}
		rows, err := tx.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			w, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, w)
		}
		return rows.Err()
	}
	revoked := func(kind string) func(*sql.Rows) (Withdrawal, error) {
		return func(r *sql.Rows) (Withdrawal, error) {
			var id string
			var at int64
			err := r.Scan(&id, &at)
			return line(kind, id, nil, 0, at), err
		}
	}
	used := func(kind string) func(*sql.Rows) (Withdrawal, error) {
		return func(r *sql.Rows) (Withdrawal, error) {
			var id string
			var uses int
			var at int64
			err := r.Scan(&id, &uses, &at)
			return line(kind, id, nil, uses, at), err
		}
	}
	grantIDs := tables["session_grant"]
	if grantIDs {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('audit_events') WHERE name = 'grant_id'`).Scan(&n); err != nil {
			return nil, err
		}
		grantIDs = n == 1
	}
	// The secret hash of an infrastructure key file row (schema 0020 and
	// later) names its secret in the line.
	infraHash := "NULL"
	if tables["invitation_keys"] {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('invitation_keys') WHERE name = 'source'`).Scan(&n); err != nil {
			return nil, err
		}
		if n == 1 {
			infraHash = `CASE WHEN source = '` + InvitationSourceInfraFile + `' THEN secret_hash END`
		}
	}
	type heldQuery struct {
		table, q string
		scan     func(*sql.Rows) (Withdrawal, error)
	}
	queries := []heldQuery{
		{"worker_tombstones", `SELECT worker_id, worker_pub, removed_at FROM worker_tombstones ORDER BY removed_at, worker_pub`,
			func(r *sql.Rows) (Withdrawal, error) {
				var id string
				var pub []byte
				var at int64
				err := r.Scan(&id, &pub, &at)
				return line(WithdrawalWorkerRemoved, id, pub, 0, at), err
			}},
		{"api_keys", `SELECT id, revoked_at FROM api_keys WHERE revoked_at IS NOT NULL ORDER BY revoked_at, id`,
			revoked(WithdrawalAPIKeyRevoked)},
		{"invitation_keys", `SELECT id, COALESCE(revoked_at, 0), ` + infraHash + ` FROM invitation_keys WHERE revoked = 1 ORDER BY 2, id`,
			func(r *sql.Rows) (Withdrawal, error) {
				var id string
				var at int64
				var hash []byte
				err := r.Scan(&id, &at, &hash)
				w := line(WithdrawalInvitationKeyRevoked, id, nil, 0, at)
				if len(hash) > 0 {
					w.InfraKey = InfraKeyRef(hash)
				}
				return w, err
			}},
		{"invitation_keys", `SELECT id, uses, 0 FROM invitation_keys WHERE mode = 'one_time' AND uses > 0 ORDER BY id`,
			used(WithdrawalInvitationKeyUsed)},
		// A code that a rotation (or a wrong guess) retired is withdrawn as a
		// revoked one is.
		{"invitation_codes", `SELECT id, COALESCE(revoked_at, retired_at) FROM invitation_codes
			 WHERE revoked_at IS NOT NULL OR retired_at IS NOT NULL ORDER BY 2, id`,
			revoked(WithdrawalInvitationCodeRevoked)},
		{"invitation_codes", `SELECT id, uses, COALESCE(used_at, 0) FROM invitation_codes WHERE uses > 0 ORDER BY 3, id`,
			used(WithdrawalInvitationCodeUsed)},
	}
	if grantIDs {
		// A revoked converted grant (v0.34.0) keeps its pair, read from the
		// source and the target of its audit row.
		queries = append(queries, heldQuery{"audit_events", `SELECT grant_id, MIN(ts), MAX(source), MAX(target),
			 MAX(CASE WHEN detail LIKE '%converted_from=master%' THEN detail ELSE '' END) FROM audit_events
			 WHERE action = '` + AuditActionGrantRevoke + `' AND outcome = 'success' AND grant_id <> ''
			 GROUP BY grant_id ORDER BY 2, 1`, func(r *sql.Rows) (Withdrawal, error) {
			var id, source, target, detail string
			var at int64
			if err := r.Scan(&id, &at, &source, &target, &detail); err != nil {
				return Withdrawal{}, err
			}
			w := line(WithdrawalGrantRevoked, id, nil, 0, at)
			if detail != "" {
				w.Pair = auditGrantPair(source, target, detail)
			}
			return w, nil
		}})
	}
	if tables["rdp_desktop_grants"] && grantIDs {
		// Desktop access that a person revoked or that ended with a change
		// of its source Worker's enrollment, and deleted desktop Workers,
		// read from their audit rows.
		queries = append(queries,
			heldQuery{"audit_events", `SELECT grant_id, MIN(ts) FROM audit_events
			 WHERE action IN ('` + AuditActionRDPRevoke + `', '` + AuditActionRDPGrantEnd + `') AND outcome = 'success' AND grant_id <> ''
			 GROUP BY grant_id ORDER BY 2, 1`, revoked(WithdrawalRDPDesktopGrantRevoked)},
			heldQuery{"audit_events", `SELECT target, MIN(ts) FROM audit_events
			 WHERE action = '` + AuditActionRDPDelete + `' AND outcome = 'success' AND target <> ''
			 GROUP BY target ORDER BY 2, 1`, revoked(WithdrawalRDPDesktopRemoved)})
	}
	for _, q := range queries {
		if err := query(q.table, q.q, q.scan); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Audit actions of desktop withdrawals: a revoked desktop grant (its grant
// ID), a desktop grant ended by its source's enrollment change (written by a
// trigger) and a deleted desktop Worker (its ID as the target).
const (
	AuditActionRDPRevoke   = "rdp.revoke"
	AuditActionRDPGrantEnd = "rdp.grant.end"
	AuditActionRDPDelete   = "rdp.delete"
)

// rdpDesktopGrantsEnded returns the withdrawal lines of the desktop grants
// whose source is the Worker id, read in tx before a change that ends them.
func rdpDesktopGrantsEnded(ctx context.Context, tx *sql.Tx, id string, atMS int64) ([]Withdrawal, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'rdp_desktop_grants'`).Scan(&n); err != nil || n == 0 {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM rdp_desktop_grants WHERE source_worker_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Withdrawal
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, Withdrawal{Kind: WithdrawalRDPDesktopGrantRevoked, ID: g, At: withdrawalAt(atMS)})
	}
	return out, rows.Err()
}

// auditGrantPair is the pair of a converted grant from the source
// ("<worker>:<session>") and the target ("<worker>:<session>", or
// "<worker>:*" for the whole Worker) of its revoke audit row, read with the
// scopes its detail names (source_scope, target_scope): a session may be
// named "*". Nil when the row does not name one source session (a row
// without the scopes, or another scope).
func auditGrantPair(source, target, detail string) *GrantPair {
	scope := map[string]string{}
	for _, kv := range strings.Fields(detail) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			scope[k] = v
		}
	}
	if scope["source_scope"] != GrantSourceSession {
		return nil
	}
	sw, ss, ok1 := strings.Cut(source, ":")
	tw, ts, ok2 := strings.Cut(target, ":")
	if !ok1 || !ok2 || sw == "" || ss == "" || tw == "" {
		return nil
	}
	switch scope["target_scope"] {
	case "worker":
		ts = ""
	case "session":
		if ts == "" {
			return nil
		}
	default:
		return nil
	}
	return &GrantPair{SourceWorkerID: sw, SourceSession: ss, TargetWorkerID: tw, TargetSession: ts}
}

// withdrawalsNotIn returns the lines of held that list lacks: a removal whose
// key the list does not name, a revocation whose object it does not name, and
// a count of uses higher than the highest it knows for that object.
func withdrawalsNotIn(list, held []Withdrawal) []Withdrawal {
	known := map[string]bool{}
	uses := map[string]int{}
	// paired are the revoked grants whose pair a line of list names: a held
	// line with a pair is added for a grant the list names without one.
	paired := map[string]bool{}
	for _, w := range list {
		if w.Kind == WithdrawalGrantRevoked && w.Pair != nil {
			paired[w.ID] = true
		}
		switch w.Kind {
		case WithdrawalWorkerRemoved:
			known[w.Kind+" "+hex.EncodeToString(w.WorkerPub)] = true
		case WithdrawalInvitationKeyUsed, WithdrawalInvitationCodeUsed:
			uses[w.Kind+" "+w.ID] = max(uses[w.Kind+" "+w.ID], w.Uses)
		default:
			known[w.Kind+" "+w.ID] = true
		}
	}
	var out []Withdrawal
	for _, w := range held {
		switch w.Kind {
		case WithdrawalWorkerRemoved:
			if known[w.Kind+" "+hex.EncodeToString(w.WorkerPub)] {
				continue
			}
		case WithdrawalInvitationKeyUsed, WithdrawalInvitationCodeUsed:
			if w.Uses <= uses[w.Kind+" "+w.ID] {
				continue
			}
		default:
			if known[w.Kind+" "+w.ID] && (w.Pair == nil || paired[w.ID]) {
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

// insertReplayedAudit writes the audit record of a replayed removal. With the
// exported column (0036) it is written unexported and has one way to the
// audit observer: the forwarding after the commit or, when no observer is set
// yet (a "minion hub restore" or the start-up replay), once one is set, also
// in a later process. [Store.InsertAudit] would mark it exported and hand it
// on only from memory, which a restore loses when it closes its store.
func (s *Store) insertReplayedAudit(ctx context.Context, tx *sql.Tx, row AuditRow) error {
	if !s.auditExport {
		return s.InsertAudit(ctx, tx, row)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO audit_events (id, ts, actor, acting_as, action, target, outcome, source, grant_id, detail, exported) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		row.ID, row.TS, row.Actor, row.ActingAs, row.Action, row.Target, row.Outcome, row.Source, row.GrantID, row.Detail); err != nil {
		return fmt.Errorf("store: insert audit event: %w", err)
	}
	return nil
}
