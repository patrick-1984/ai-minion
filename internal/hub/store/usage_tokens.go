package store

import (
	"context"
	"database/sql"
	"math"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// usageTokenSummary reads one row per session from the live session table.
// Each counter is cumulative, so events and hourly samples cannot be added.
func usageTokenSummary(ctx context.Context, q usageQuerier, visible, owner string, args ops.UsageListArgs) (*ops.UsageTokenSummary, error) {
	rows, err := q.QueryContext(ctx, usageVisible+`SELECT s.observed_at,json_extract(s.body,'$.input_tokens'),json_extract(s.body,'$.output_tokens')
	 FROM visible v JOIN usage_sessions s ON s.worker_id=v.id
	 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='session' AND m.member_id=s.id
	 WHERE s.ended_at IS NULL AND (?='' OR json_extract(s.body,'$.name')=?) AND `+usageSessionBucketFilter(`json_extract(s.body,'$.account_id')`),
		visible, args.WorkerID, args.WorkerID, owner, args.LiveSession, args.LiveSession, args.BucketID, args.BucketID, owner, args.BucketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result ops.UsageTokenSummary
	var input, output usageTokenCount
	for rows.Next() {
		var at int64
		var in, out sql.NullInt64
		if err := rows.Scan(&at, &in, &out); err != nil {
			return nil, err
		}
		result.Sessions++
		input.add(in)
		output.add(out)
		if in.Valid || out.Valid {
			result.ObservedAt = max(result.ObservedAt, at)
			if result.OldestObservedAt == 0 || at < result.OldestObservedAt {
				result.OldestObservedAt = at
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.InputSessions, result.OutputSessions = input.sessions, output.sessions
	result.InputTokens, result.OutputTokens = input.tokens(), output.tokens()
	result.InputOverflow, result.OutputOverflow = input.overflow, output.overflow
	return &result, nil
}

type usageTokenCount struct {
	sessions int
	total    int64
	overflow bool
}

func (c *usageTokenCount) add(n sql.NullInt64) {
	if !n.Valid {
		return
	}
	c.sessions++
	// The report accepts only nonnegative counters. Keep reporting coverage
	// even when their sum cannot be represented as an int64.
	if n.Int64 > math.MaxInt64-c.total {
		c.overflow = true
		return
	}
	c.total += n.Int64
}

func (c *usageTokenCount) tokens() *int64 {
	if c.sessions == 0 || c.overflow {
		return nil
	}
	return &c.total
}
