package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func TestUsageEnrollmentReportsAllSessionsAfterApprovalWithoutRecordingAcceptance(t *testing.T) {
	f := newConnFixture(t)
	notices := &logBuf{}
	e := newEnv(t)
	e.ex.registerUsage(f.st)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = f.st.UsageEnabled
		c.UsageRestrict = e.ex.SetUsageRestricted
		c.Out = notices
	})
	links := make(chan *Link, 2)
	f.conn.OnLink("events", func(l *Link) { links <- l })
	pending, approved := newFakeSession(), newFakeSession()
	w := okWelcome()
	e.policy.SetWorkerID(w.WorkerID)
	e.host.addSession("shared", "shell")
	e.host.addSession("unshared", "shell")
	if err := e.st.SaveShare(store.ShareSelection{Mode: store.ShareSelect, Sessions: []string{"shared"}}); err != nil {
		t.Fatal(err)
	}
	w.UsagePolicy = ops.UsageVersion
	// v0.34.1 requests usage policy v1 without negotiation of AND-29.
	wPending := w
	wPending.Pending = true
	f.dial.script(f.welcomeStep(pending, wPending), f.welcomeStep(approved, w))
	f.run()
	f.waitState(ConnConnected)
	if f.conn.HubLink() != HubLinkRegistrationPending || len(links) != 0 {
		t.Fatal("an unapproved Worker can serve sessions")
	}
	ctx := context.Background()
	if enabled, err := f.st.UsageEnabled(ctx, w.WorkerID); err != nil || enabled {
		t.Fatalf("usage before approval = %t, %v", enabled, err)
	}
	pending.drop(nil) // Hub approval ends the pending link.
	f.waitState(ConnBackoff)
	f.step(time.Minute)
	f.waitState(ConnConnected)
	eventually(t, func() bool { return len(links) == 1 })
	l := <-links
	if approved.closed.Load() || l.usageUnavailable || l.Restricted != "" || f.conn.HubLink() != HubLinkConnected || f.conn.Status().LastError != "" {
		t.Fatalf("approved link is not usable: %+v", f.conn.Status())
	}
	origin := &proto.Origin{Kind: proto.OriginUser, UserID: "owner"}
	res, err := e.ex.Execute(ctx, Request{Op: ops.OpSessionsList, Actions: allActions, Origin: origin})
	if err != nil || !strings.Contains(string(res), `"name":"shared"`) || strings.Contains(string(res), `"name":"unshared"`) {
		t.Fatalf("the approved remote session list = %s, %v", res, err)
	}
	args, err := json.Marshal(ops.WorkerUsageArgs{WorkerID: w.WorkerID})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := e.ex.Execute(ctx, Request{Op: ops.OpWorkerUsage, Actions: allActions, Args: args, Origin: origin}); err != nil ||
		!strings.Contains(string(res), `"name":"shared"`) || !strings.Contains(string(res), `"name":"unshared"`) {
		t.Fatalf("baseline usage omitted metadata: %s, %v", res, err)
	}
	if consent, err := f.st.UsageRegistration(ctx, w.WorkerID); err != nil || consent {
		t.Fatalf("approval silently enabled usage: %v, %v", consent, err)
	}
	if notice := strings.Join(strings.Fields(notices.String()), " "); strings.Count(notice, ops.UsageDisclosure) != 1 ||
		!strings.Contains(notice, "including unshared sessions") || !strings.Contains(notice, "minion worker config usage") {
		t.Fatalf("the disclosure is missing, misleading or repeated: %q", notice)
	}
}

func TestUsageEnrollmentKeepsLegacyHubLinkWithoutOptIn(t *testing.T) {
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = f.st.UsageEnabled
	})
	var links atomic.Int32
	f.conn.OnLink("legacy-verification", func(*Link) { links.Add(1) })
	f.dial.script(f.welcomeStep(newFakeSession(), okWelcome()))
	f.run()
	f.waitState(ConnConnected)
	eventually(t, func() bool { return links.Load() == 1 })
	consented, err := f.st.UsageRegistration(context.Background(), okWelcome().WorkerID)
	if err != nil || consented {
		t.Fatalf("legacy connection changed telemetry consent: %t, %v", consented, err)
	}
	if enabled, err := f.st.UsageEnabled(context.Background(), okWelcome().WorkerID); err != nil || enabled {
		t.Fatalf("a Hub without usage policy enabled usage: %t, %v", enabled, err)
	}
}

func TestUsageEnrollmentRejectsUnknownNewerPolicy(t *testing.T) {
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = func(context.Context, string) (bool, error) { return true, nil }
	})
	w := okWelcome()
	w.UsagePolicy = ops.UsageVersion + 1
	sess := newFakeSession()
	f.dial.script(f.welcomeStep(sess, w))
	f.run()
	f.waitState(ConnBackoff)
	if !sess.closed.Load() || !strings.Contains(f.conn.Status().LastError, "newer usage registration policy") {
		t.Fatalf("unknown monitoring policy was not refused: %+v", f.conn.Status())
	}
}
