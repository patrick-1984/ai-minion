package store

import (
	"context"
	"database/sql"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// UsageSharedMax bounds the shared buckets one read returns.
const UsageSharedMax = 200

// SharedSlot is one bucket its owner made visible to everyone on the Hub:
// its publishable sources and, when asked for, their raw data. The slot scope
// is "hub" and the publisher is the bucket owner.
type SharedSlot = ReadbackSlot

// UsageSharedSpecs lists the shared buckets the viewer may read: none unless
// the viewer is an active account holding a grant (the read-back recipient
// rule); only buckets of active owners who hold a grant. At most
// UsageSharedMax are returned; truncated says more exist.
func (s *Store) UsageSharedSpecs(ctx context.Context, viewer string) (specs []UsageSlotSpec, truncated bool, err error) {
	return usageSharedSpecs(ctx, s.db, viewer)
}

func usageSharedSpecs(ctx context.Context, q usageQuerier, viewer string) ([]UsageSlotSpec, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT b.kind,b.id,b.label,b.owner_id FROM usage_buckets b
	 JOIN users u ON u.id=b.owner_id AND u.active=1 AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id)
	 WHERE b.visibility='hub' AND `+usageRecipientOwner+`
	 ORDER BY b.owner_id,CASE b.kind WHEN 'session' THEN 0 ELSE 1 END,b.position,b.label,b.id LIMIT ?2`, viewer, UsageSharedMax+1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var specs []UsageSlotSpec
	for rows.Next() {
		sp := UsageSlotSpec{Scope: ops.UsageBucketHub}
		if err := rows.Scan(&sp.Kind, &sp.BucketID, &sp.Label, &sp.Publisher); err != nil {
			return nil, false, err
		}
		specs = append(specs, sp)
	}
	if len(specs) > UsageSharedMax {
		return specs[:UsageSharedMax], true, rows.Err()
	}
	return specs, false, rows.Err()
}

// UsageSharedSnapshot reads the shared buckets, their publishable sources and
// (withData) the raw observations in ONE read-only transaction, by the same
// rule as [Store.UsageReadbackSnapshot]: a source owned by somebody other than
// the bucket owner counts only when its owner allowed republishing AND the
// bucket owner may still view its Worker (visible, decided by the caller with
// the ordinary Usage rules).
func (s *Store) UsageSharedSnapshot(ctx context.Context, viewer string, visible map[string][]string, withData bool) (out []SharedSlot, truncated bool, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	specs, truncated, err := usageSharedSpecs(ctx, tx, viewer)
	if err != nil {
		return nil, false, err
	}
	for _, sp := range specs {
		src, err := usagePublishableSources(ctx, tx, sp.Publisher, sp.Kind, sp.BucketID, true, visible[sp.Publisher])
		if err != nil {
			return nil, false, err
		}
		slot := SharedSlot{UsageSlotSpec: sp, Sources: src}
		if withData {
			if slot.Data, err = readNominatedUsage(ctx, tx, sp.Kind, src); err != nil {
				return nil, false, err
			}
		}
		out = append(out, slot)
	}
	return out, truncated, tx.Commit()
}
