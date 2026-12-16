package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// accessViewReply is the answer of a running Worker in map enforcement with
// a map that lists one person.
func accessViewReply(stateDir string) agent.AccessReply {
	return agent.AccessReply{StateDir: stateDir, Enforcement: agent.AccessMapEnforced, Map: &ops.WorkerAccessMap{
		Serial: 42, WorkerID: "w1", IssuedAt: ops.Timestamp(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)),
		Self:  ops.WorkerAccessSelf{WorkerActions: []ops.Action{ops.ActionMessage, ops.ActionRead}},
		Peers: []ops.WorkerAccessPeer{},
		Users: []ops.WorkerAccessUser{{UserID: "u1", Name: "alice", Actions: []ops.Action{ops.ActionRead}, Keys: []ops.WorkerAccessKey{}}},
	}, Log: []agent.AccessLogEntry{}}
}

// TestAccessViewStatus: `minion worker status` asks the running Worker of its
// state directory who can access it and shows the section; a Worker that does
// not run, runs on another state directory or does not report it leaves the
// section unknown; without a source of the access map the section is absent,
// and the default status has one.
func TestAccessViewStatus(t *testing.T) {
	dir := t.TempDir()
	enrollWorker(t, dir)
	live := func(string) agent.LiveSource {
		return fakeLive{ls: agent.LiveStatus{Connector: agent.Status{State: agent.ConnConnected}, ApprovalKnown: true}}
	}
	run := func(sd workerStatusDeps, args ...string) string {
		t.Helper()
		out, _, err := runWorkerCmds(t, sd, workerConfigDeps{}, append([]string{"worker", "status", "--state-dir", dir}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	sd := testStatusDeps(nil)
	sd.live = live
	asked := 0
	sd.access = func(context.Context, string) (agent.AccessReply, error) { asked++; return accessViewReply(dir), nil }
	out := run(sd)
	for _, want := range []string{
		"Who can access this Worker: access map serial 42 of 2026-12-06T10:00:00Z\n",
		"  This Worker itself: message, read\n",
		"  Person alice (u1): read\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	var report struct {
		Access *agent.StatusAccess `json:"access"`
	}
	if err := json.Unmarshal([]byte(run(sd, "--json")), &report); err != nil || report.Access == nil ||
		report.Access.Enforcement != agent.AccessMapEnforced || report.Access.Map == nil || report.Access.Map.Serial != 42 {
		t.Fatalf("json access = %+v (%v)", report.Access, err)
	}

	// No running Worker: unknown, and the Worker is not asked.
	asked = 0
	sd.live = func(string) agent.LiveSource { return fakeLive{err: agent.ErrNoLiveWorker} }
	if out := run(sd); !strings.Contains(out, "Who can access this Worker: unknown (only a running Worker knows it)") || asked != 0 {
		t.Fatalf("asked %d times:\n%s", asked, out)
	}

	// The running Worker uses another state directory.
	sd.live = live
	sd.access = func(context.Context, string) (agent.AccessReply, error) { return accessViewReply(t.TempDir()), nil }
	if out := run(sd); !strings.Contains(out, "Who can access this Worker: unknown (the running Worker does not report it)") {
		t.Fatalf("another state directory:\n%s", out)
	}

	// An older Worker, and a Worker that stopped since the status.
	for _, err := range []error{proto.NewError(proto.CodeUnsupportedOp, "unknown op"), client.ErrWorkerNotRunning} {
		sd.access = func(context.Context, string) (agent.AccessReply, error) { return agent.AccessReply{}, err }
		if out := run(sd); !strings.Contains(out, "unknown (the running Worker does not report it)") || strings.Contains(out, "Problem:") {
			t.Fatalf("%v:\n%s", err, out)
		}
	}
	// Any other failure is a problem of the report.
	sd.access = func(context.Context, string) (agent.AccessReply, error) {
		return agent.AccessReply{}, errors.New("broken pipe")
	}
	if out := run(sd); !strings.Contains(out, "Problem:") || !strings.Contains(out, "cannot ask the running Worker who can access it: broken pipe") {
		t.Fatalf("failure:\n%s", out)
	}

	// Without a source of the access map.
	sd.access = nil
	if out := run(sd); strings.Contains(out, "Who can access") {
		t.Fatalf("the section without a source:\n%s", out)
	}
	if out := run(sd, "--json"); strings.Contains(out, `"access"`) {
		t.Fatalf("json without a source:\n%s", out)
	}
	if def := defaultWorkerStatusDeps(); def.access == nil {
		t.Fatal("the default status does not ask for the access map")
	}
}

// runAccessCmd runs "minion worker access <args>" with call as the local
// socket, in an environment without MINION_STATE_DIR.
func runAccessCmd(t *testing.T, call func(ctx context.Context, op string, args any) (json.RawMessage, error), args ...string) (string, error) {
	t.Helper()
	return runAccessCmdAt(t, func(ctx context.Context, _ string, op string, a any) (json.RawMessage, error) {
		return call(ctx, op, a)
	}, args...)
}

// runAccessCmdAt is runAccessCmd with the state directory the command asks.
func runAccessCmdAt(t *testing.T, call func(ctx context.Context, stateDir, op string, args any) (json.RawMessage, error), args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	noEnv := func(string) (string, bool) { return "", false }
	workerCommand(root).AddCommand(newWorkerAccessCmd(noEnv, call))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"worker", "access"}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

// TestAccessViewLog: `minion worker access log` prints the rows of the policy
// log of the running Worker, newest first, with the hash, signature and
// certificate serial of each; it says so when there are none, when no Worker
// runs and when the Worker is older. The command is registered.
func TestAccessViewLog(t *testing.T) {
	at := ops.Timestamp(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC))
	reply := agent.AccessReply{Enforcement: agent.AccessMapEnforced, Log: []agent.AccessLogEntry{
		{At: at, Serial: 7, MapSHA256: strings.Repeat("ab", 32), Sig: bytes.Repeat([]byte{1}, 64), CertSerial: 3,
			Verdict: "applied", Summary: "user added: alice (u1): read"},
		{At: at, Verdict: "refused", Summary: "the policy.map frame cannot be\x1b]52;c;x\x07 read"},
	}}
	var gotOp string
	call := func(_ context.Context, op string, _ any) (json.RawMessage, error) {
		gotOp = op
		return json.Marshal(reply)
	}
	out, err := runAccessCmd(t, call, "log")
	if err != nil || gotOp != agent.OpLocalAccess {
		t.Fatalf("op %q, err %v", gotOp, err)
	}
	for _, want := range []string{
		"2026-12-06T10:00:00Z  applied  serial 7\n  user added: alice (u1): read\n  map sha256 " + strings.Repeat("ab", 32) +
			", Hub signature AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQ, certificate serial 3\n",
		"2026-12-06T10:00:00Z  refused\n  the policy.map frame cannot be]52;c;x read\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Showing the newest") {
		t.Fatalf("a short log says it is cut:\n%s", out)
	}

	reply.Log = make([]agent.AccessLogEntry, agent.AccessLogRows)
	for i := range reply.Log {
		reply.Log[i] = agent.AccessLogEntry{At: at, Serial: uint64(i + 1), Verdict: "applied", Summary: "change"}
	}
	if out, err := runAccessCmd(t, call, "log"); err != nil || !strings.Contains(out, "Showing the newest 100 rows; the Worker keeps the newest 1000.") {
		t.Fatalf("a full answer:\n%s (%v)", out, err)
	}
	reply.Log = []agent.AccessLogEntry{}
	if out, err := runAccessCmd(t, call, "log"); err != nil || out != "No access map has been logged on this Worker yet.\n" {
		t.Fatalf("empty log: %q (%v)", out, err)
	}

	for _, c := range []struct {
		err  error
		want string
	}{
		{client.ErrWorkerNotRunning, "no Worker is running for this user"},
		{proto.NewError(proto.CodeUnsupportedOp, "unknown op"), "keeps no log of access maps"},
		{errors.New("broken pipe"), "the Worker did not answer: broken pipe"},
	} {
		_, err := runAccessCmd(t, func(context.Context, string, any) (json.RawMessage, error) { return nil, c.err }, "log")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.err, err)
		}
	}

	found, _, err := NewRoot().Find([]string{"worker", "access", "log"})
	if err != nil || found.Name() != "log" {
		t.Fatalf("worker access log is not registered: %v", err)
	}
}

// TestAccessViewLogReadsEveryKeptRow: when the Worker's answer holds only its
// newest rows, the command reads every row the Worker keeps from its state,
// read only (e4 followups 11).
func TestAccessViewLogReadsEveryKeptRow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const kept = agent.AccessLogRows + 50
	for i := 1; i <= kept; i++ {
		if err := st.AppendPolicyLog(context.Background(), store.PolicyLogRow{Serial: uint64(i), Verdict: store.PolicyApplied,
			Summary: fmt.Sprintf("change %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := st.ListPolicyLog(context.Background(), agent.AccessLogRows)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	reply := agent.AccessReply{StateDir: dir, Enforcement: agent.AccessMapEnforced, Log: agent.AccessLogEntries(rows)}
	out, err := runAccessCmd(t, func(context.Context, string, any) (json.RawMessage, error) { return json.Marshal(reply) }, "log")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "  applied  serial "); n != kept {
		t.Fatalf("%d rows printed, want every kept row (%d):\n%s", n, kept, out)
	}
	if !strings.Contains(out, "  change 1\n") || strings.Contains(out, "Showing the newest") {
		t.Fatalf("the oldest row is missing or the log says it is cut:\n%s", out)
	}
}

// TestAccessViewLogOfASelectedWorker: --state-dir selects the Worker whose
// log the command prints, as for "minion worker status": the Worker of a
// Claude app installation is asked on the socket of its installation (G5),
// and an answer of a Worker with another state directory is not printed.
func TestAccessViewLogOfASelectedWorker(t *testing.T) {
	dir := filepath.Join(t.TempDir(), config.ClaudeStateDirName)
	at := ops.Timestamp(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC))
	answer := dir
	var asked string
	call := func(_ context.Context, stateDir, _ string, _ any) (json.RawMessage, error) {
		asked = stateDir
		return json.Marshal(agent.AccessReply{StateDir: answer, Enforcement: agent.AccessMapEnforced,
			Log: []agent.AccessLogEntry{{At: at, Serial: 9, Verdict: "applied", Summary: "user added: bob (u2): read"}}})
	}
	out, err := runAccessCmdAt(t, call, "log", "--state-dir", dir)
	if err != nil || asked != dir || !strings.Contains(out, "serial 9") {
		t.Fatalf("asked %q, err %v:\n%s", asked, err, out)
	}
	answer = t.TempDir()
	if _, err := runAccessCmdAt(t, call, "log", "--state-dir", dir); err == nil || !strings.Contains(err.Error(), "uses the state directory") {
		t.Fatalf("an answer of another Worker: %v", err)
	}
}

// TestAccessViewLogUnreadable: a Worker that cannot read its policy log says
// so in one line (C20); status still shows the live map, with one problem
// line for the log only.
func TestAccessViewLogUnreadable(t *testing.T) {
	reply := accessViewReply("")
	reply.LogError = "database is locked"
	_, err := runAccessCmd(t, func(context.Context, string, any) (json.RawMessage, error) { return json.Marshal(reply) }, "log")
	if err == nil || !strings.Contains(err.Error(), "cannot read its log of access maps: database is locked") {
		t.Fatalf("err %v", err)
	}

	dir := t.TempDir()
	enrollWorker(t, dir)
	sd := testStatusDeps(nil)
	sd.live = func(string) agent.LiveSource {
		return fakeLive{ls: agent.LiveStatus{Connector: agent.Status{State: agent.ConnConnected}, ApprovalKnown: true}}
	}
	sd.access = func(context.Context, string) (agent.AccessReply, error) {
		r := accessViewReply(dir)
		r.LogError = "database is locked"
		return r, nil
	}
	out, _, err := runWorkerCmds(t, sd, workerConfigDeps{}, "worker", "status", "--state-dir", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Who can access this Worker: access map serial 42 of 2026-12-06T10:00:00Z\n",
		"  Person alice (u1): read\n",
		"cannot read the log of access maps",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}
