package web

import (
	"net/url"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageSharedBucketsSwitchAndView(t *testing.T) {
	f := readbackFixtures([]ops.UsageBucket{
		{ID: "a", Kind: "provider", Label: "Mine shared", Visibility: ops.UsageBucketHub},
		{ID: "b", Kind: "session", Label: "Mine private", Visibility: ops.UsageBucketPrivate},
	}, false, &ops.UsageMeters{}, nil).
		reply(ops.OpUsageBucketSet, ops.UsageBucketSetResult{Updated: 1}).
		reply(ops.OpUsageSharedList, ops.UsageSharedListResult{GeneratedAt: 1700000000000, Truncated: true, Buckets: []ops.UsageSharedBucket{
			{Yours: true, Slot: ops.UsageSlotDoc{Slot: ops.UsageSlotID{Scope: "hub", Kind: "provider", Label: "Mine shared"}, Meters: []ops.UsageMeter{{ID: "m", Label: "Weekly", Unit: "percent", UsedPercent: fp(25), RemainingPercent: fp(75)}}}},
			{Slot: ops.UsageSlotDoc{Slot: ops.UsageSlotID{Scope: "hub", Kind: "session", Label: "<b>Team</b>"}}},
		}})
	connect(t, f)
	body := mainOf(t, onbGet(t, onbUser(t), "/usage?view=buckets").Body.String())
	mustHave(t, body, "Shared buckets", "Shown to everyone", "Stop showing to everyone", "Show to everyone on this Hub",
		`name="visibility" value="private"`, `name="visibility" value="hub"`, "Shared by you", "75.0%", "&lt;b&gt;Team&lt;/b&gt;",
		"More buckets are shared than this page shows.", "Third, shared buckets", "separate from showing the bucket on Workers")
	mustNotHave(t, body, "<b>Team</b>", `name="label" value="Mine shared"><input type="hidden" name="position"`)

	// The switch submits visibility; the rename form does not, so a stale tab
	// cannot change it.
	onbPost(t, onbUser(t), "/usage/bucket", url.Values{"for_user": {onbUserID}, "view": {"buckets"}, "action": {"save"}, "kind": {"provider"}, "bucket": {"b"}, "visibility": {"hub"}})
	onbPost(t, onbUser(t), "/usage/bucket", url.Values{"for_user": {onbUserID}, "view": {"buckets"}, "action": {"save"}, "kind": {"provider"}, "bucket": {"b"}, "label": {"Renamed"}, "position": {"0"}})
	c := f.called(ops.OpUsageBucketSet)
	if len(c) != 2 || c[0].Args["visibility"] != "hub" || c[0].Args["label"] != nil || c[1].Args["visibility"] != nil {
		t.Fatalf("calls %+v", c)
	}

	// A move menu marks a destination that is shown to everyone.
	connect(t, usagePageFixtures().reply(ops.OpUsageBucketList, ops.UsageBucketListResult{Buckets: []ops.UsageBucket{{ID: "a", Kind: "session", Label: "Release validation", Visibility: ops.UsageBucketHub}}}))
	mustHave(t, mainOf(t, onbGet(t, onbUser(t), "/usage?view=sessions").Body.String()), "Release validation (shown to everyone)")

	// Unavailable and empty.
	connect(t, readbackFixtures(nil, false, &ops.UsageMeters{}, nil))
	mustHave(t, mainOf(t, onbGet(t, onbUser(t), "/usage?view=buckets").Body.String()), "Shared buckets could not be read right now.")
	connect(t, readbackFixtures(nil, false, &ops.UsageMeters{}, nil).reply(ops.OpUsageSharedList, ops.UsageSharedListResult{}))
	mustHave(t, mainOf(t, onbGet(t, onbUser(t), "/usage?view=buckets").Body.String()), "No bucket is shared on this Hub yet.")

	// Act-as reads no shared list.
	g := readbackFixtures(nil, false, &ops.UsageMeters{}, nil).reply(ops.OpUsageSharedList, ops.UsageSharedListResult{})
	connect(t, g)
	onbGet(t, onbServer(t, onbSessions{role: authz.RoleAdmin, target: "alice"}), "/usage?view=buckets")
	if len(g.called(ops.OpUsageSharedList)) != 0 {
		t.Fatal("act-as read the shared list")
	}
}
