package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// A saved RDP desktop is a Hub-hosted desktop Worker (migration 0072). It is
// a definition only: address, login name, domain and size, never a password.
// The rows live in their own table, so no reader of the workers table (the
// handshake, policy maps, API-key bindings, session grants, usage, retention,
// updates) can ever see one.

// RDPDesktop is one saved desktop definition.
type RDPDesktop struct {
	ID, OwnerID, Name         string
	Address, Username, Domain string
	Width, Height             int
	Revision                  string
	Authority                 int64
	CreatedAt                 int64
	saveKey                   string
}

// RDPDesktopGrant is the durable access of one approved source Worker to one
// saved desktop. Every change gets a new ID and revision.
type RDPDesktopGrant struct {
	ID, DesktopID, SourceWorkerID string
	SourceEpoch                   int64
	Access                        string // view or control
	ClipboardRead, ClipboardWrite bool
	Revision                      string
}

// ErrRDPDesktopSaveConflict is a repeated save key that names another
// definition.
var ErrRDPDesktopSaveConflict = errors.New("store: the save key names another desktop definition")

// ErrRDPDesktopSource is a grant source that is not an approved, eligible
// enrolled Worker.
var ErrRDPDesktopSource = errors.New("store: the grant source is not an approved Worker")

const rdpDesktopColumns = `id,owner_id,name,address,username,domain,width,height,revision,authority,created_at,save_key`

func scanRDPDesktop(scan func(...any) error) (RDPDesktop, error) {
	var d RDPDesktop
	err := scan(&d.ID, &d.OwnerID, &d.Name, &d.Address, &d.Username, &d.Domain, &d.Width, &d.Height, &d.Revision, &d.Authority, &d.CreatedAt, &d.saveKey)
	return d, err
}

// rdpOwnerSession checks, in tx, that session is a current direct browser
// session of the administrator user (no act-as, no forced password change).
func rdpOwnerSession(ctx context.Context, tx *sql.Tx, user, session string) error {
	if user == "" || session == "" {
		return ErrRDPAccess
	}
	now := time.Now().UnixMilli()
	var allowed bool
	if err := tx.QueryRowContext(ctx, rdpAllowed, session, user, now, now).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrRDPAccess
	}
	return nil
}

// rdpDesktopHost turns a canonical host:port into the host part of a Worker
// name: lower-case letters, digits and single dashes (an IPv6 address or a
// dotted name becomes dashed), with a non-default port appended.
func rdpDesktopHost(address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host, port = address, ""
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(host) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "desktop"
	}
	if port != "" && port != "3389" {
		out += "-" + port
	}
	return out
}

// rdpDesktopName returns a valid Worker name for a new desktop of owner that
// no saved desktop and no enrolled Worker of the owner uses.
func rdpDesktopName(ctx context.Context, tx *sql.Tx, owner, address string) (string, error) {
	slug, err := ownerSlugOf(ctx, tx, owner)
	if err != nil {
		return "", err
	}
	base := StandardWorkerName(slug, "rdp-"+rdpDesktopHost(address))
	for n := 1; n <= 999; n++ {
		name := base
		if n > 1 {
			suffix := "-" + strconv.Itoa(n)
			name = strings.Trim(cutBytes(base, maxWorkerNameLen-len(suffix)), "-") + suffix
		}
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rdp_desktops WHERE owner_id=?1 AND name=?2)
			OR EXISTS(SELECT 1 FROM workers WHERE owner_id=?1 AND name=?2)`, owner, name).Scan(&used); err != nil {
			return "", err
		}
		if !used {
			return name, nil
		}
	}
	return "", fmt.Errorf("store: no free desktop name for %s", address)
}

// SaveRDPDesktop stores the definition d for the administrator user, whose
// direct browser session is checked in the same transaction. The save is
// idempotent under key: a repeated save of the same definition returns the
// first desktop (created false); a different definition under the same key
// is ErrRDPDesktopSaveConflict. record writes the audit row of a new desktop
// in the same transaction.
func (s *Store) SaveRDPDesktop(ctx context.Context, user, session, key string, d RDPDesktop, record func(Execer, RDPDesktop) error) (RDPDesktop, bool, error) {
	if record == nil || key == "" || d.Address == "" || d.Username == "" {
		return RDPDesktop{}, false, ErrRDPAccess
	}
	created := false
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := rdpOwnerSession(ctx, tx, user, session); err != nil {
			return err
		}
		prior, err := scanRDPDesktop(tx.QueryRowContext(ctx, `SELECT `+rdpDesktopColumns+` FROM rdp_desktops WHERE owner_id=? AND save_key=?`, user, key).Scan)
		switch {
		case err == nil:
			if prior.Address != d.Address || prior.Username != d.Username || prior.Domain != d.Domain || prior.Width != d.Width || prior.Height != d.Height {
				return ErrRDPDesktopSaveConflict
			}
			d = prior
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		name, err := rdpDesktopName(ctx, tx, user, d.Address)
		if err != nil {
			return err
		}
		d.ID, d.OwnerID, d.Name, d.Revision, d.Authority, d.CreatedAt, d.saveKey = NewID(), user, name, NewID(), 0, time.Now().UnixMilli(), key
		if _, err := tx.ExecContext(ctx, `INSERT INTO rdp_desktops(`+rdpDesktopColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			d.ID, d.OwnerID, d.Name, d.Address, d.Username, d.Domain, d.Width, d.Height, d.Revision, d.Authority, d.CreatedAt, d.saveKey); err != nil {
			return err
		}
		created = true
		return record(tx, d)
	})
	if err != nil {
		return RDPDesktop{}, false, err
	}
	return d, created, nil
}

// RDPDesktops lists the saved desktops of owner by name.
func (s *Store) RDPDesktops(ctx context.Context, owner string) ([]RDPDesktop, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+rdpDesktopColumns+` FROM rdp_desktops WHERE owner_id=? ORDER BY name, id`, owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RDPDesktop
	for rows.Next() {
		d, err := scanRDPDesktop(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RDPDesktopByID returns one saved desktop; ErrRDPAccess when there is none.
func (s *Store) RDPDesktopByID(ctx context.Context, id string) (RDPDesktop, error) {
	d, err := scanRDPDesktop(s.db.QueryRowContext(ctx, `SELECT `+rdpDesktopColumns+` FROM rdp_desktops WHERE id=?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return RDPDesktop{}, ErrRDPAccess
	}
	return d, err
}

// RDPDesktopOwner returns the owner of the saved desktop id, and whether id
// names one. It is the check of the generic routing boundary.
func (s *Store) RDPDesktopOwner(ctx context.Context, id string) (string, bool, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM rdp_desktops WHERE id=?`, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return owner, true, nil
}

// RDPDesktopCurrent reports whether a lease captured under revision and
// authority may still run: the definition is unchanged and its owner is
// still an active administrator. It is independent of any browser session.
func (s *Store) RDPDesktopCurrent(ctx context.Context, id, revision string, authority int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rdp_desktops d JOIN users u ON u.id=d.owner_id
		WHERE d.id=? AND d.revision=? AND d.authority=? AND u.active=1 AND u.must_change_password=0
		AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id AND r.role='admin'))`, id, revision, authority).Scan(&ok)
	return ok, err
}

// ChangeRDPDesktop pauses (a new revision) or deletes the saved desktop id of
// the administrator user. A deletion writes its line to the withdrawal list
// before the transaction commits and takes its desktop grants with it.
func (s *Store) ChangeRDPDesktop(ctx context.Context, user, session, id string, remove bool, record func(Execer, RDPDesktop) error) (RDPDesktop, error) {
	var d RDPDesktop
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := rdpOwnerSession(ctx, tx, user, session); err != nil {
			return err
		}
		var err error
		d, err = scanRDPDesktop(tx.QueryRowContext(ctx, `SELECT `+rdpDesktopColumns+` FROM rdp_desktops WHERE id=? AND owner_id=?`, id, user).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRDPAccess
		}
		if err != nil {
			return err
		}
		if remove {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rdp_desktops WHERE id=?`, id); err != nil {
				return err
			}
			if err := record(tx, d); err != nil {
				return err
			}
			return s.appendWithdrawals(Withdrawal{Kind: WithdrawalRDPDesktopRemoved, ID: id, At: withdrawalAt(time.Now().UnixMilli())})
		}
		d.Revision = NewID()
		if _, err := tx.ExecContext(ctx, `UPDATE rdp_desktops SET revision=? WHERE id=?`, d.Revision, id); err != nil {
			return err
		}
		return record(tx, d)
	})
	if err != nil {
		return RDPDesktop{}, err
	}
	return d, nil
}

const rdpGrantColumns = `g.id,g.desktop_id,g.source_worker_id,g.source_epoch,g.access,g.clipboard_read,g.clipboard_write,g.revision`

func scanRDPGrant(scan func(...any) error) (RDPDesktopGrant, error) {
	var g RDPDesktopGrant
	err := scan(&g.ID, &g.DesktopID, &g.SourceWorkerID, &g.SourceEpoch, &g.Access, &g.ClipboardRead, &g.ClipboardWrite, &g.Revision)
	return g, err
}

// SetRDPDesktopGrant gives the approved Worker source access to the saved
// desktop of the administrator user, or removes it (access "remove"). The
// owner's direct browser session, the desktop's owner and the source's
// eligibility are checked in the write transaction. Every change ends the
// previous grant of the pair (its ID goes to the withdrawal list) and, unless
// it removes access, creates a new grant with a new ID and revision bound to
// the source's current enrollment generation.
func (s *Store) SetRDPDesktopGrant(ctx context.Context, user, session, desktopID, source, access string, read, write bool, record func(Execer, RDPDesktopGrant) error) (RDPDesktopGrant, error) {
	if record == nil || (access != "view" && access != "control" && access != "remove") || write && access != "control" {
		return RDPDesktopGrant{}, ErrRDPAccess
	}
	var g RDPDesktopGrant
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := rdpOwnerSession(ctx, tx, user, session); err != nil {
			return err
		}
		var owned bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rdp_desktops WHERE id=? AND owner_id=?)`, desktopID, user).Scan(&owned); err != nil {
			return err
		}
		if !owned {
			return ErrRDPAccess
		}
		prior, err := scanRDPGrant(tx.QueryRowContext(ctx, `SELECT `+rdpGrantColumns+` FROM rdp_desktop_grants g WHERE g.desktop_id=? AND g.source_worker_id=?`, desktopID, source).Scan)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var ended []Withdrawal
		if err == nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rdp_desktop_grants WHERE id=?`, prior.ID); err != nil {
				return err
			}
			ended = append(ended, Withdrawal{Kind: WithdrawalRDPDesktopGrantRevoked, ID: prior.ID, At: withdrawalAt(time.Now().UnixMilli())})
		}
		if access == "remove" {
			if len(ended) == 0 {
				return ErrRDPAccess
			}
			g = prior
			g.Access = "remove"
		} else {
			var epoch int64
			err := tx.QueryRowContext(ctx, `SELECT w.rdp_epoch FROM workers w JOIN users u ON u.id=w.owner_id
				WHERE w.id=? AND w.approval='approved' AND u.active=1 AND u.must_change_password=0
				AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id)`, source).Scan(&epoch)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrRDPDesktopSource
			}
			if err != nil {
				return err
			}
			g = RDPDesktopGrant{ID: NewID(), DesktopID: desktopID, SourceWorkerID: source, SourceEpoch: epoch, Access: access,
				ClipboardRead: read, ClipboardWrite: write, Revision: NewID()}
			if _, err := tx.ExecContext(ctx, `INSERT INTO rdp_desktop_grants(id,desktop_id,source_worker_id,source_epoch,access,clipboard_read,clipboard_write,revision,created_by,created_at)
				VALUES (?,?,?,?,?,?,?,?,?,?)`, g.ID, g.DesktopID, g.SourceWorkerID, g.SourceEpoch, g.Access, g.ClipboardRead, g.ClipboardWrite, g.Revision, user, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		if err := record(tx, g); err != nil {
			return err
		}
		return s.appendWithdrawals(ended...)
	})
	if err != nil {
		return RDPDesktopGrant{}, err
	}
	return g, nil
}

// CurrentRDPDesktopGrant returns the current grant of source on the saved desktop:
// only while the source's enrollment generation still equals the one the
// grant was made under. ErrRDPAccess otherwise.
func (s *Store) CurrentRDPDesktopGrant(ctx context.Context, desktopID, source string) (RDPDesktopGrant, error) {
	g, err := scanRDPGrant(s.db.QueryRowContext(ctx, `SELECT `+rdpGrantColumns+` FROM rdp_desktop_grants g JOIN workers w ON w.id=g.source_worker_id
		WHERE g.desktop_id=? AND g.source_worker_id=? AND g.source_epoch=w.rdp_epoch`, desktopID, source).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return RDPDesktopGrant{}, ErrRDPAccess
	}
	return g, err
}

// RDPDesktopGrants lists the grants of a saved desktop by source Worker,
// including grants whose source generation has ended (shown as such).
func (s *Store) RDPDesktopGrants(ctx context.Context, desktopID string) ([]RDPDesktopGrant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+rdpGrantColumns+` FROM rdp_desktop_grants g WHERE g.desktop_id=? ORDER BY g.source_worker_id`, desktopID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RDPDesktopGrant
	for rows.Next() {
		g, err := scanRDPGrant(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RDPDesktopBySaveKey returns the desktop that owner saved under key;
// ErrRDPAccess when there is none.
func (s *Store) RDPDesktopBySaveKey(ctx context.Context, owner, key string) (RDPDesktop, error) {
	d, err := scanRDPDesktop(s.db.QueryRowContext(ctx, `SELECT `+rdpDesktopColumns+` FROM rdp_desktops WHERE owner_id=? AND save_key=?`, owner, key).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return RDPDesktop{}, ErrRDPAccess
	}
	return d, err
}
