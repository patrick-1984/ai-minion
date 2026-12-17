package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

type RDPPin struct {
	Address, Fingerprint, Security, Revision string
}

var (
	ErrRDPTrustChanged = errors.New("desktop certificate changed during review")
	ErrRDPAccess       = errors.New("desktop session access expired")
)

const rdpAllowed = `SELECT EXISTS(
 SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id
 WHERE s.id=? AND s.user_id=? AND u.active=1 AND u.must_change_password=0
 AND u.credential_version=s.credential_version AND s.expires_at>?
 AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id AND r.role='admin')
 AND NOT EXISTS(SELECT 1 FROM act_as_sessions a WHERE a.session_id=s.id AND a.expires_at>?))`

// RDPActive checks the *original* owner session on every content boundary,
// including calls made by an explicitly delegated Worker. It never renews it.
func (s *Store) RDPActive(ctx context.Context, user, session string, now time.Time) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, rdpAllowed, session, user, now.UnixMilli(), now.UnixMilli()).Scan(&ok)
	return ok, err
}

func (s *Store) RDPPins(ctx context.Context, user string) ([]RDPPin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT address,fingerprint,security,revision FROM rdp_server_pins WHERE user_id=? ORDER BY address`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var pins []RDPPin
	for rows.Next() {
		var p RDPPin
		if err := rows.Scan(&p.Address, &p.Fingerprint, &p.Security, &p.Revision); err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, rows.Err()
}

func (s *Store) RDPPin(ctx context.Context, user, address string) (RDPPin, error) {
	p := RDPPin{Address: address}
	err := s.db.QueryRowContext(ctx, `SELECT fingerprint,security,revision FROM rdp_server_pins WHERE user_id=? AND address=?`, user, address).Scan(&p.Fingerprint, &p.Security, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	return p, err
}

// ChangeRDPPin commits the exact reviewed leaf or removes one known leaf.
// A challenge based on obsolete trust cannot replace a concurrent decision.
func (s *Store) ChangeRDPPin(ctx context.Context, user, session string, before, after RDPPin, record func(Execer) error) (RDPPin, error) {
	if record == nil || user == "" || session == "" || before.Address == "" || len(before.Address) > 262 || after.Address != before.Address {
		return RDPPin{}, ErrRDPTrustChanged
	}
	if after.Fingerprint != "" {
		if fp, err := hex.DecodeString(after.Fingerprint); err != nil || len(fp) != 32 || after.Fingerprint != strings.ToLower(after.Fingerprint) ||
			(after.Security != "nla" && after.Security != "tls") {
			return RDPPin{}, ErrRDPTrustChanged
		}
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		var allowed bool
		if err := tx.QueryRowContext(ctx, rdpAllowed, session, user, now, now).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrRDPAccess
		}
		current := RDPPin{Address: before.Address}
		err := tx.QueryRowContext(ctx, `SELECT fingerprint,security,revision FROM rdp_server_pins WHERE user_id=? AND address=?`, user, before.Address).Scan(&current.Fingerprint, &current.Security, &current.Revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current != before {
			return ErrRDPTrustChanged
		}
		if after.Fingerprint == "" {
			if current.Fingerprint == "" {
				return ErrRDPTrustChanged
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM rdp_server_pins WHERE user_id=? AND address=?`, user, before.Address); err != nil {
				return err
			}
		} else {
			if current.Fingerprint == after.Fingerprint && current.Security == after.Security {
				after = current
				return nil
			}
			if current.Fingerprint == after.Fingerprint && current.Security == "nla" && after.Security != "nla" {
				return ErrRDPTrustChanged
			}
			after.Revision = NewID()
			if _, err := tx.ExecContext(ctx, `INSERT INTO rdp_server_pins(user_id,address,fingerprint,security,revision,updated_at)
				VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,address) DO UPDATE SET fingerprint=excluded.fingerprint,security=excluded.security,
				revision=excluded.revision,updated_at=excluded.updated_at`, user, after.Address, after.Fingerprint, after.Security, after.Revision, now); err != nil {
				return err
			}
		}
		return record(tx)
	})
	if err != nil {
		return RDPPin{}, err
	}
	return after, nil
}

// RDPWorker identifies one currently eligible enrollment, including the
// ownership generation. A fresh grant is required even if reassignment or
// deactivation is undone before the next observation completes.
type RDPWorker struct {
	Owner, Key string
	Epoch      int64
}

func (s *Store) RDPWorker(ctx context.Context, id string) (RDPWorker, error) {
	var w RDPWorker
	err := s.db.QueryRowContext(ctx, `SELECT w.owner_id,w.worker_pub,w.rdp_epoch
		FROM workers w JOIN users u ON u.id=w.owner_id
		WHERE w.id=? AND w.approval='approved' AND u.active=1 AND u.must_change_password=0
		AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id)`, id).Scan(&w.Owner, &w.Key, &w.Epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return RDPWorker{}, ErrRDPAccess
	}
	return w, err
}
