package store

// How the Hub updates a Worker (v0.24.0, AND-37/38), table worker_app_update.
// A row is an administrator's explicit choice (auto, manual or off, migration
// 0059); a Worker without a row is legacy Manual until an administrator
// assigns a policy or the Unattended preset. The effective policy follows the
// precedence of AND-37: explicit Off, then explicit Manual or the device's
// unmigrated legacy Ask, then Automatic (the Unattended preset or an explicit
// Automatic), then legacy Manual.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Stored policies of worker_app_update.
const (
	WorkerAppUpdateAuto   = "auto"
	WorkerAppUpdateManual = "manual"
	WorkerAppUpdateOff    = "off"
)

// Sources of an effective policy (WorkerAppUpdate.Source).
const (
	AppUpdateSourceHubOff       = "hub_off"
	AppUpdateSourceHubManual    = "hub_manual"
	AppUpdateSourceLegacyAsk    = "legacy_ask"
	AppUpdateSourceUnattended   = "unattended"
	AppUpdateSourceHubAuto      = "hub_auto"
	AppUpdateSourceLegacyManual = "legacy_manual"
)

// WorkerAppUpdate is the update policy of one Worker.
type WorkerAppUpdate struct {
	WorkerID string
	// Policy is auto, manual or off (the effective one from
	// EffectiveWorkerAppUpdates, the stored one from ListWorkerAppUpdates).
	Policy string
	// UpdatedBy is the user id of the administrator whose choice it is (the
	// one who assigned the Unattended preset for that source); "" for legacy
	// Manual and the device's own legacy Ask.
	UpdatedBy string
	UpdatedAt time.Time
	// Source is one of the AppUpdateSource* values (effective policies only).
	Source string
	// MigratedAsk: the Hub mapped the device's legacy Ask (AND-38); AskAcked:
	// the app reported it applied the migration.
	MigratedAsk, AskAcked bool
}

// ListWorkerAppUpdates returns the stored policy of every Worker that has
// one, by Worker id.
func (s *Store) ListWorkerAppUpdates(ctx context.Context) (map[string]WorkerAppUpdate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, policy, updated_by, updated_at, migrated_ask FROM worker_app_update`)
	if missingSchema(err) {
		// Migrations from 0054 on wait for the access model's conversion:
		// the table of 0042 without migrated_ask.
		rows, err = s.db.QueryContext(ctx, `SELECT worker_id, policy, updated_by, updated_at, 0 FROM worker_app_update`)
	}
	if err != nil {
		return nil, fmt.Errorf("store: list worker app updates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]WorkerAppUpdate{}
	for rows.Next() {
		var p WorkerAppUpdate
		var at int64
		var migrated int
		if err := rows.Scan(&p.WorkerID, &p.Policy, &p.UpdatedBy, &at, &migrated); err != nil {
			return nil, fmt.Errorf("store: list worker app updates: %w", err)
		}
		p.UpdatedAt, p.MigratedAsk = time.UnixMilli(at), migrated == 1
		out[p.WorkerID] = p
	}
	return out, rows.Err()
}

// appDeviceUpdate is what the device status (contract C2) says about the
// app's own update setting.
type appDeviceUpdate struct {
	legacyAsk, acked bool
}

func parseAppDeviceUpdate(doc string) appDeviceUpdate {
	var d struct {
		Install struct {
			UpdatePolicy string `json:"update_policy"`
			AskMigrated  bool   `json:"ask_migrated"`
		} `json:"install"`
	}
	if doc == "" || json.Unmarshal([]byte(doc), &d) != nil {
		return appDeviceUpdate{}
	}
	return appDeviceUpdate{legacyAsk: d.Install.UpdatePolicy == "ask" && !d.Install.AskMigrated, acked: d.Install.AskMigrated}
}

// deviceUpdates reads the app's own setting from the last device status of
// every Worker (of its current owner), by Worker id.
func (s *Store) deviceUpdates(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, workerID string) (map[string]appDeviceUpdate, error) {
	query := `SELECT d.worker_id, COALESCE(d.device_status, '') FROM worker_diag d JOIN workers w ON w.id = d.worker_id AND w.owner_id = d.owner_id`
	args := []any{}
	if workerID != "" {
		query += ` WHERE d.worker_id = ?`
		args = append(args, workerID)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if missingSchema(err) {
		return map[string]appDeviceUpdate{}, nil // held migrations: no device status yet
	}
	if err != nil {
		return nil, fmt.Errorf("store: read device update settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]appDeviceUpdate{}
	for rows.Next() {
		var id, doc string
		if err := rows.Scan(&id, &doc); err != nil {
			return nil, fmt.Errorf("store: read device update settings: %w", err)
		}
		out[id] = parseAppDeviceUpdate(doc)
	}
	return out, rows.Err()
}

// EffectiveAppUpdate applies the precedence of AND-37 to one Worker's stored
// row (ok false: none), its Unattended preset and its device's setting.
func EffectiveAppUpdate(workerID string, row WorkerAppUpdate, ok bool, unattended *WorkerUnattended, dev appDeviceUpdate) WorkerAppUpdate {
	e := WorkerAppUpdate{WorkerID: workerID, MigratedAsk: ok && row.MigratedAsk, AskAcked: dev.acked}
	switch {
	case ok && row.Policy == WorkerAppUpdateOff:
		e.Policy, e.Source, e.UpdatedBy, e.UpdatedAt = WorkerAppUpdateOff, AppUpdateSourceHubOff, row.UpdatedBy, row.UpdatedAt
	case ok && row.Policy == WorkerAppUpdateManual:
		e.Policy, e.Source, e.UpdatedBy, e.UpdatedAt = WorkerAppUpdateManual, AppUpdateSourceHubManual, row.UpdatedBy, row.UpdatedAt
	case dev.legacyAsk && (!ok || !row.MigratedAsk):
		e.Policy, e.Source = WorkerAppUpdateManual, AppUpdateSourceLegacyAsk
	case unattended != nil:
		e.Policy, e.Source, e.UpdatedBy, e.UpdatedAt = WorkerAppUpdateAuto, AppUpdateSourceUnattended, unattended.By, time.UnixMilli(unattended.At)
	case ok && row.Policy == WorkerAppUpdateAuto:
		e.Policy, e.Source, e.UpdatedBy, e.UpdatedAt = WorkerAppUpdateAuto, AppUpdateSourceHubAuto, row.UpdatedBy, row.UpdatedAt
	default:
		e.Policy, e.Source = WorkerAppUpdateManual, AppUpdateSourceLegacyManual
	}
	return e
}

// EffectiveWorkerAppUpdates returns the effective policy of every Worker that
// has a stored row, the Unattended preset or a device status, by Worker id. A
// Worker missing from it is legacy Manual.
func (s *Store) EffectiveWorkerAppUpdates(ctx context.Context) (map[string]WorkerAppUpdate, error) {
	rows, err := s.ListWorkerAppUpdates(ctx)
	if err != nil {
		return nil, err
	}
	unatt, err := s.ListWorkerUnattended(ctx)
	if missingSchema(err) {
		unatt, err = map[string]WorkerUnattended{}, nil
	}
	if err != nil {
		return nil, err
	}
	devs, err := s.deviceUpdates(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	out := map[string]WorkerAppUpdate{}
	add := func(id string) {
		if _, done := out[id]; done {
			return
		}
		row, ok := rows[id]
		var u *WorkerUnattended
		if v, has := unatt[id]; has {
			u = &v
		}
		out[id] = EffectiveAppUpdate(id, row, ok, u, devs[id])
	}
	for id := range rows {
		add(id)
	}
	for id := range unatt {
		add(id)
	}
	for id := range devs {
		add(id)
	}
	return out, nil
}

// EffectiveWorkerAppUpdate returns the effective policy of one Worker (legacy
// Manual when nothing applies). It does not check that the Worker exists.
func (s *Store) EffectiveWorkerAppUpdate(ctx context.Context, workerID string) (WorkerAppUpdate, error) {
	all, err := s.EffectiveWorkerAppUpdates(ctx)
	if err != nil {
		return WorkerAppUpdate{}, err
	}
	if e, ok := all[workerID]; ok {
		return e, nil
	}
	return WorkerAppUpdate{WorkerID: workerID, Policy: WorkerAppUpdateManual, Source: AppUpdateSourceLegacyManual}, nil
}

// WorkerAppUpdatePolicy returns the effective policy of one Worker: auto,
// manual or off.
func (s *Store) WorkerAppUpdatePolicy(ctx context.Context, workerID string) (string, error) {
	e, err := s.EffectiveWorkerAppUpdate(ctx, workerID)
	return e.Policy, err
}

// WorkerAppUpdatePolicies returns the effective policy of every Worker that
// has one other than legacy Manual, by Worker id.
func (s *Store) WorkerAppUpdatePolicies(ctx context.Context) (map[string]string, error) {
	all, err := s.EffectiveWorkerAppUpdates(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for id, p := range all {
		out[id] = p.Policy
	}
	return out, nil
}

// WorkerAskMigrated reports whether the Hub mapped the device's legacy Ask
// (the Hub policy delivery and the welcome tell the app).
func (s *Store) WorkerAskMigrated(ctx context.Context, workerID string) (bool, error) {
	var m int
	err := s.db.QueryRowContext(ctx, `SELECT migrated_ask FROM worker_app_update WHERE worker_id = ?`, workerID).Scan(&m)
	switch {
	case errors.Is(err, sql.ErrNoRows), missingSchema(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: read worker app update: %w", err)
	}
	return m == 1, nil
}

// migrateAskTx maps the device's unmigrated legacy Ask once, during an
// administrator's assignment (AND-38). preset is the assignment of the
// Unattended preset: Ask becomes an explicit Hub Manual by that
// administrator (an earlier Automatic row too; an explicit Off or Manual is
// kept). An explicit policy choice (preset false) is the administrator's
// deliberate choice and is kept as it was stored. Both record migrated_ask,
// and the Hub policy delivery tells the app. It reports whether it migrated
// now.
func (s *Store) migrateAskTx(ctx context.Context, tx *sql.Tx, workerID, by string, now int64, preset bool) (bool, error) {
	devs, err := s.deviceUpdates(ctx, tx, workerID)
	if err != nil {
		return false, err
	}
	if !devs[workerID].legacyAsk {
		return false, nil
	}
	update := `migrated_ask = 1`
	if preset {
		update = `migrated_ask = 1,
		     policy = CASE WHEN policy = 'auto' THEN 'manual' ELSE policy END,
		     updated_by = CASE WHEN policy = 'auto' THEN ?2 ELSE updated_by END,
		     updated_at = CASE WHEN policy = 'auto' THEN ?3 ELSE updated_at END`
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO worker_app_update (worker_id, policy, updated_by, updated_at, migrated_ask) VALUES (?1, 'manual', ?2, ?3, 1)
		 ON CONFLICT (worker_id) DO UPDATE SET `+update+` WHERE migrated_ask = 0`, workerID, by, now)
	if err != nil {
		return false, fmt.Errorf("store: migrate the legacy Ask: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	return true, bumpPolicyRevision(ctx, tx, workerID, now)
}

// SetWorkerAppUpdate stores an administrator's explicit policy of a Worker
// (auto, manual or off), or removes it for "" (back to legacy Manual). by is
// the user id of the administrator. The device's legacy Ask is migrated in
// the same assignment. It returns [ErrWorkerNotFound] for an unknown or
// removed Worker.
func (s *Store) SetWorkerAppUpdate(ctx context.Context, workerID, policy, by string) error {
	_, err := s.SetWorkerAppUpdateMigrating(ctx, workerID, policy, by)
	return err
}

// SetWorkerAppUpdateMigrating is SetWorkerAppUpdate; migrated reports that
// the device's legacy Ask was migrated now (the app must be told).
func (s *Store) SetWorkerAppUpdateMigrating(ctx context.Context, workerID, policy, by string) (migrated bool, err error) {
	switch policy {
	case "", WorkerAppUpdateManual, WorkerAppUpdateAuto, WorkerAppUpdateOff:
	default:
		return false, fmt.Errorf("store: unknown worker app update policy %q", policy)
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		migrated = false
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM workers WHERE id = ?`, workerID).Scan(&one)
		if err := rowErr("read worker", err); err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		if policy == "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM worker_app_update WHERE worker_id = ?`, workerID); err != nil {
				return fmt.Errorf("store: clear worker app update: %w", err)
			}
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO worker_app_update (worker_id, policy, updated_by, updated_at) VALUES (?1, ?2, ?3, ?4)
			 ON CONFLICT (worker_id) DO UPDATE SET policy = ?2, updated_by = ?3, updated_at = ?4`,
			workerID, policy, by, now); err != nil {
			return fmt.Errorf("store: set worker app update: %w", err)
		}
		migrated, err = s.migrateAskTx(ctx, tx, workerID, by, now, false)
		return err
	})
	return migrated, err
}

// missingSchema reports an error of a table or column that a held migration
// (from 0054 on, until the access model's conversion) has not created yet.
func missingSchema(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "no such column") || strings.Contains(msg, "no such table")
}
