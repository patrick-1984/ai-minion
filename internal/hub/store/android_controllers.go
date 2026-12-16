package store

// The Android controller's enrollment (migration 0061): the single-use
// bindings of the dedicated-device provisioning QR codes and the controller
// key bound to a Worker.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ControllerBindingRow is one enrollment binding of a provisioning QR code.
type ControllerBindingRow struct {
	ID         string
	SecretHash string
	// OwnerID is the owner the enrolled Worker must belong to.
	OwnerID   string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time
	WorkerID  string
}

// AndroidControllerRow is the controller bound to a Worker.
type AndroidControllerRow struct {
	WorkerID    string
	BindingID   string
	KeySPKI     []byte
	KeyID       string
	VersionCode int64
	HubRoot     []byte
	EnrolledAt  time.Time
}

// Errors of [Store.ClaimControllerBinding].
var (
	// ErrControllerBindingInvalid: no unused, unexpired binding with that
	// secret for the Worker's owner.
	ErrControllerBindingInvalid = errors.New("store: the controller binding is unknown, used, expired or for another owner")
	// ErrControllerEnrolled: the Worker has a controller already.
	ErrControllerEnrolled = errors.New("store: the Worker has an enrolled controller already")
)

// ControllerBindingByWorker prefixes the created_by of a code a Worker asked
// for itself ("worker:<id>"): only that Worker can claim it.
const ControllerBindingByWorker = "worker:"

// controllerBindingsKeep is how long a used or expired binding is kept.
const controllerBindingsKeep = 30 * 24 * time.Hour

// CreateControllerBinding stores a new binding; bindings that expired more
// than 30 days ago are removed with it.
func (s *Store) CreateControllerBinding(ctx context.Context, r ControllerBindingRow) error {
	if r.ID == "" || r.SecretHash == "" || r.OwnerID == "" || r.CreatedBy == "" || r.ExpiresAt.IsZero() {
		return errors.New("store: a controller binding needs an id, a secret, an owner, a creator and an expiry")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO controller_bindings (id, secret_hash, owner_id, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`, r.ID, r.SecretHash, r.OwnerID, r.CreatedBy, r.CreatedAt.UnixMilli(), r.ExpiresAt.UnixMilli()); err != nil {
			return fmt.Errorf("store: create a controller binding: %w", err)
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM controller_bindings WHERE expires_at < ?`,
			r.CreatedAt.Add(-controllerBindingsKeep).UnixMilli())
		return err
	})
}

// ClaimControllerBinding binds controller c to its Worker with the binding
// whose secret hashes to secretHash: the binding must be unused, unexpired at
// now and made for ownerID (the Worker's owner now), and the Worker must have
// no controller. It marks the binding used and stores c in one transaction;
// c.BindingID is set from the binding.
//
// audit, when set, writes the audit row inside the same transaction: the
// binding is used and the key stored only together with it.
//
// With preset.Apply the Worker gets the Unattended preset in the same
// transaction, under the authority of the administrator who made the
// binding (its created_by), as worker_unattended_set would (gate B finding
// 2): explicit choices (a Hidden sessions row, a Manual update mode) are
// kept. presetChanged reports whether the preset was newly assigned, so
// the caller delivers it to the device.
func (s *Store) ClaimControllerBinding(ctx context.Context, secretHash, ownerID string, now time.Time, c AndroidControllerRow,
	preset ControllerPreset, audit func(Execer) error) (_ AndroidControllerRow, presetChanged bool, _ error) {
	if c.WorkerID == "" || len(c.KeySPKI) == 0 || c.KeyID == "" || len(c.HubRoot) == 0 {
		return c, false, errors.New("store: a controller needs a Worker, a key and a Hub root")
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var id, owner, createdBy string
		var expires int64
		var used sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT id, owner_id, created_by, expires_at, used_at FROM controller_bindings WHERE secret_hash = ?`,
			secretHash).Scan(&id, &owner, &createdBy, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrControllerBindingInvalid
		}
		if err != nil {
			return fmt.Errorf("store: read a controller binding: %w", err)
		}
		if used.Valid || now.UnixMilli() > expires || owner != ownerID {
			return ErrControllerBindingInvalid
		}
		// A code the Worker asked for itself (Make this device hands-off) is
		// bound to that Worker (DESIGN-15 revision 7).
		if strings.HasPrefix(createdBy, ControllerBindingByWorker) && createdBy != ControllerBindingByWorker+c.WorkerID {
			return ErrControllerBindingInvalid
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM android_controllers WHERE worker_id = ?`, c.WorkerID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrControllerEnrolled
		}
		if _, err := tx.ExecContext(ctx, `UPDATE controller_bindings SET used_at = ?, worker_id = ? WHERE id = ?`,
			now.UnixMilli(), c.WorkerID, id); err != nil {
			return err
		}
		c.BindingID = id
		if c.EnrolledAt.IsZero() {
			c.EnrolledAt = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO android_controllers (worker_id, binding_id, key_spki, key_id, version_code, hub_root, enrolled_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, c.WorkerID, c.BindingID, c.KeySPKI, c.KeyID, c.VersionCode, c.HubRoot, c.EnrolledAt.UnixMilli()); err != nil {
			return err
		}
		// The Unattended preset comes with a code an administrator made (the
		// QR code), never with one the Worker asked for itself.
		if preset.Apply && !strings.HasPrefix(createdBy, ControllerBindingByWorker) {
			if presetChanged, _, err = s.setWorkerUnattendedTx(ctx, tx, c.WorkerID, true, preset.HiddenUserControlled, createdBy); err != nil {
				return err
			}
		}
		if audit != nil {
			return audit(tx)
		}
		return nil
	})
	return c, presetChanged, err
}

// ControllerPreset says whether ClaimControllerBinding assigns the
// Unattended preset, and whether the Hub's hidden_sessions setting is
// user_controlled (as worker_unattended_set passes it).
type ControllerPreset struct {
	Apply                bool
	HiddenUserControlled bool
}

// AndroidController returns the controller of workerID; ok is false without
// one.
func (s *Store) AndroidController(ctx context.Context, workerID string) (AndroidControllerRow, bool, error) {
	var c AndroidControllerRow
	var enrolled int64
	err := s.db.QueryRowContext(ctx, `SELECT worker_id, binding_id, key_spki, key_id, version_code, hub_root, enrolled_at
		FROM android_controllers WHERE worker_id = ?`, workerID).Scan(&c.WorkerID, &c.BindingID, &c.KeySPKI, &c.KeyID,
		&c.VersionCode, &c.HubRoot, &enrolled)
	if errors.Is(err, sql.ErrNoRows) {
		return AndroidControllerRow{}, false, nil
	}
	if err != nil {
		return AndroidControllerRow{}, false, fmt.Errorf("store: read an Android controller: %w", err)
	}
	c.EnrolledAt = time.UnixMilli(enrolled)
	return c, true, nil
}

// DeleteAndroidController removes the controller of workerID (its
// authorizations end with it); it reports whether there was one.
func (s *Store) DeleteAndroidController(ctx context.Context, workerID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM android_controllers WHERE worker_id = ?`, workerID)
	if err != nil {
		return false, fmt.Errorf("store: remove an Android controller: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
