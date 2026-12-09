package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageSharedBuckets(t *testing.T) {
	d, keys := startUsageHTTPHub(t)
	bobID := d.user("bob")
	rootID := d.userID("root")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	call := func(h map[string]string, op string, args any, want int) string {
		t.Helper()
		code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+op, args, h)
		if code != want {
			t.Fatalf("%s returned %d, want %d: %s", op, code, want, body)
		}
		return body
	}
	save := func(h map[string]string, args ops.UsageBucketSetArgs) string {
		t.Helper()
		var res ops.UsageBucketSetResult
		if err := json.Unmarshal([]byte(call(h, ops.OpUsageBucketSet, args, http.StatusOK)), &res); err != nil {
			t.Fatal(err)
		}
		return res.ID
	}
	list := func(h map[string]string) ops.UsageSharedListResult {
		t.Helper()
		var res ops.UsageSharedListResult
		if err := json.Unmarshal([]byte(call(h, ops.OpUsageSharedList, ops.UsageSharedListArgs{}, http.StatusOK)), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	rb := save(root, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", Label: "Team quota"})
	save(bob, ops.UsageBucketSetArgs{Action: "save", Kind: "session", Label: "Bob private"})
	if got := list(bob); len(got.Buckets) != 0 {
		t.Fatalf("private buckets listed: %+v", got)
	}
	// The administrator shows a bucket to everyone; bob reads its slot only.
	save(root, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", BucketID: rb, Label: "Team quota", Visibility: ops.UsageBucketHub})
	body := call(bob, ops.OpUsageSharedList, ops.UsageSharedListArgs{}, http.StatusOK)
	for _, leak := range []string{"root", rootID, rb, "Bob private"} {
		if strings.Contains(body, leak) {
			t.Fatalf("shared list leaks %q: %s", leak, body)
		}
	}
	got := list(bob)
	if len(got.Buckets) != 1 || got.Buckets[0].Yours || got.Buckets[0].Slot.Slot.Label != "Team quota" || got.Buckets[0].Slot.Slot.Scope != ops.UsageBucketHub {
		t.Fatalf("bob: %+v", got)
	}
	if got := list(root); len(got.Buckets) != 1 || !got.Buckets[0].Yours {
		t.Fatalf("root: %+v", got)
	}
	if b := call(root, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, http.StatusOK); !strings.Contains(b, `"visibility":"hub"`) {
		t.Fatalf("own visibility: %s", b)
	}
	// The administrator still cannot list bob's private buckets.
	if b := call(root, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, http.StatusOK); strings.Contains(b, "Bob private") {
		t.Fatalf("admin sees a private bucket: %s", b)
	}
	// A restricted key and act-as read nothing.
	keys.mu.Lock()
	keys.known["mn_shared_restricted"] = api.KeyIdentity{KeyID: "mn_shared_restricted", Principal: authz.NewAPIKeyPrincipal(rootID, nominationScope{actions: []ops.Action{ops.ActionRead}}, "")}
	keys.mu.Unlock()
	call(asKey("mn_shared_restricted"), ops.OpUsageSharedList, ops.UsageSharedListArgs{}, http.StatusForbidden)
	call(root, ops.OpActAsStart, map[string]any{"request_id": ops.NewUUIDv7(), "user_id": bobID, "duration_minutes": 5}, http.StatusOK)
	call(root, ops.OpUsageSharedList, ops.UsageSharedListArgs{}, http.StatusForbidden)
	// bob shows his own bucket too; an unknown visibility value is refused.
	save(bob, ops.UsageBucketSetArgs{Action: "save", Kind: "session", Label: "Bob shared", Visibility: ops.UsageBucketHub})
	if got := list(bob); len(got.Buckets) != 2 {
		t.Fatalf("two shared: %+v", got)
	}
	call(bob, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "save", Kind: "session", BucketID: "nope", Label: "x", Visibility: "everyone"}, http.StatusBadRequest)
}

// The aggregate follows the publisher's Worker access and the source owners'
// consent, not the viewer's access.
func TestUsageSharedBucketAggregateFollowsPublisherAndConsent(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	ctx := context.Background()
	bobID := d.user("bob")
	rootID := d.userID("root")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	rootWorker := d.enrol("secret-root-host", rootID, store.WorkerKindPrivate)
	bobWorker := d.enrol("secret-bob-host", bobID, store.WorkerKindPrivate)
	now := time.Now()
	sample := now.UnixMilli()
	reset := now.Add(time.Hour).UnixMilli()
	five := int64(5 * time.Hour / time.Millisecond)
	acct := func(name string, used float64) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("account", name), Provider: "Anthropic", Label: "PRIVATE-LABEL-" + name, AuthMode: "subscription", ObservedAt: sample, Source: "claude-statusline",
			Windows: []ops.UsageWindow{{Scope: "general", Period: "rolling", DurationMS: &five, ResetsAt: &reset, UsedPercent: rp(used)}}}
	}
	ra, ba := acct("root-plan", 40), acct("bob-plan", 30)
	for w, o := range map[string]struct {
		owner string
		a     ops.UsageAccount
	}{rootWorker: {rootID, ra}, bobWorker: {bobID, ba}} {
		if err := d.st.SaveUsage(ctx, w, o.owner, ops.UsageReport{Version: ops.UsageVersion, ObservedAt: sample, Complete: true, Accounts: []ops.UsageAccount{o.a}}, now); err != nil {
			t.Fatal(err)
		}
	}
	call := func(h map[string]string, op string, args any, want int) string {
		t.Helper()
		code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+op, args, h)
		if code != want {
			t.Fatalf("%s returned %d, want %d: %s", op, code, want, body)
		}
		return body
	}
	var res ops.UsageBucketSetResult
	if err := json.Unmarshal([]byte(call(root, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", Label: "Team plans"}, http.StatusOK)), &res); err != nil {
		t.Fatal(err)
	}
	call(root, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "assign", Kind: "provider", BucketID: res.ID, Members: []string{ra.ID, ba.ID}}, http.StatusOK)
	share := ops.UsageBucketSetArgs{Action: "save", Kind: "provider", BucketID: res.ID, Visibility: ops.UsageBucketHub}
	// Bob has not allowed republishing: refused.
	call(root, ops.OpUsageBucketSet, share, http.StatusConflict)
	call(bob, ops.OpUsagePublicationSet, ops.UsagePublicationSetArgs{AllowRepublish: true}, http.StatusOK)
	call(root, ops.OpUsageBucketSet, share, http.StatusOK)
	known := func() (int, string) {
		t.Helper()
		body := call(bob, ops.OpUsageSharedList, ops.UsageSharedListArgs{}, http.StatusOK)
		var got ops.UsageSharedListResult
		if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Buckets) != 1 {
			t.Fatalf("%s %v", body, err)
		}
		n := 0
		for _, m := range got.Buckets[0].Slot.Meters {
			n = max(n, m.Coverage.Known)
		}
		return n, body
	}
	// Bob cannot view root's Worker, yet the aggregate holds both accounts:
	// the publisher's access decides.
	n, body := known()
	if n != 2 {
		t.Fatalf("both sources expected: %s", body)
	}
	for _, leak := range []string{"PRIVATE-LABEL", "secret-", ra.ID, ba.ID} {
		if strings.Contains(body, leak) {
			t.Fatalf("shared list leaks %q: %s", leak, body)
		}
	}
	// Consent withdrawn: bob's account drops out at the next read.
	call(bob, ops.OpUsagePublicationSet, ops.UsagePublicationSetArgs{AllowRepublish: false}, http.StatusOK)
	if n, body := known(); n != 1 {
		t.Fatalf("withdrawn consent still counted: %s", body)
	}
}
