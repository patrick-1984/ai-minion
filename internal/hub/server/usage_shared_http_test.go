package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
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
