package diag

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newJournal(t *testing.T) (*Journal, *fakeClock) {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	return New(t.TempDir(), clk.now), clk
}

// AND-10: no secret, code, URL with secrets, private path or e-mail reaches a
// record (redaction canaries).
func TestRedactCanaries(t *testing.T) {
	canaries := map[string]string{
		"https://user:hunter2@hub.example/path?token=abc":         "hunter2",
		"dial https://hub.example/x?secret=s3cr3t":                "s3cr3t",
		"password=correct-horse":                                  "correct-horse",
		"api_key: AAAAKEYVALUE":                                   "AAAAKEYVALUE",
		"open /data/user/0/cc.nasz.minion/files/home/x":           "/data/user/0",
		`C:\Users\alice\secret.txt failed`:                        `alice`,
		"code MN-ABCD-EFGH":                                       "ABCD-EFGH",
		"mn_abcdefghijklmnopqrstuvwxyz234567abcdefghijklmnopqrst": "mn_abcdefghijklmnop",
		"token 0123456789abcdef0123456789abcdef0123":              "0123456789abcdef0123456789abcdef",
		"mail alice@example.com":                                  "alice@example.com",
	}
	for in, secret := range canaries {
		got := Redact(in)
		if strings.Contains(got, secret) {
			t.Errorf("Redact(%q) = %q: still holds %q", in, got, secret)
		}
	}
	if got := Redact("https://hub.example:8443/a/b?x=1"); !strings.Contains(got, "https://hub.example:8443") || strings.Contains(got, "/a/b") {
		t.Errorf("a URL is cut to scheme and host: %q", got)
	}
	if got := Redact(strings.Repeat("x ", 400)); len(got) > proto.MaxDiagDetail {
		t.Errorf("the detail is bounded: %d", len(got))
	}
	if got := Redact("read tcp: connection reset by peer"); got != "read tcp: connection reset by peer" {
		t.Errorf("plain text is kept: %q", got)
	}
}

func TestAppendAndReadBothSources(t *testing.T) {
	j, clk := newJournal(t)
	j.SetConn("c1")
	j.Append("connected", "", "")
	clk.t = clk.t.Add(time.Second)
	// The app's record, written by another process, may carry a reason that
	// is not a code and a secret: it is cleaned on read.
	app := `{"ts":"` + Stamp(clk.t) + `","boot_id":"b","seq":7,"kind":"service_stop","reason":"user tapped Stop","detail":"token=abc123"}` + "\n" +
		"not json\n"
	if err := os.WriteFile(filepath.Join(j.Dir(), AppFile), []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(time.Second)
	j.Append("planned_close", proto.ClosingStop, "")
	res, err := j.Read(Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 3 {
		t.Fatalf("records = %+v", res.Records)
	}
	if r := res.Records[0]; r.Kind != "connected" || r.Conn != "c1" || r.Src != proto.DiagSrcWorker || r.Seq != 1 {
		t.Errorf("first = %+v", r)
	}
	if r := res.Records[1]; r.Src != proto.DiagSrcApp || r.Kind != "service_stop" || r.Reason != "" || strings.Contains(r.Detail, "abc123") || !strings.Contains(r.Detail, "user tapped Stop") {
		t.Errorf("app record = %+v", r)
	}
	if r := res.Records[2]; r.Reason != proto.ClosingStop || r.Seq != 2 {
		t.Errorf("last = %+v", r)
	}
	if res.Truncated || res.Partial {
		t.Errorf("flags = %+v", res)
	}
}

// AND-10: the window is the last hour, across process death (a new Journal
// on the same directory reads the old records), and a read is paged.
func TestReadWindowRestartAndPagination(t *testing.T) {
	j, clk := newJournal(t)
	j.Append("old", "", "")
	clk.t = clk.t.Add(2 * time.Hour)
	for i := 0; i < 5; i++ {
		clk.t = clk.t.Add(time.Second)
		j.Append("tick", "", "")
	}
	// A new process (restart) on the same directory.
	j2 := New(j.Dir(), clk.now)
	clk.t = clk.t.Add(time.Second)
	j2.Append("process_start", "", "")
	res, err := j2.Read(Query{Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 4 || !res.Truncated || res.NextBefore == "" {
		t.Fatalf("page 1 = %d records, %+v", len(res.Records), res)
	}
	if res.Records[3].Kind != "process_start" {
		t.Errorf("newest last: %+v", res.Records[3])
	}
	res2, err := j2.Read(Query{Limit: 4, Before: res.NextBefore})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Records) != 2 || res2.Truncated || res2.NextBefore != "" {
		t.Fatalf("page 2 = %+v", res2)
	}
	for _, r := range append(res.Records, res2.Records...) {
		if r.Kind == "old" {
			t.Errorf("a record older than the window was returned")
		}
	}
	if _, err := j2.Read(Query{Before: "bogus"}); err == nil {
		t.Error("an invalid cursor is refused")
	}
}

// AND-10: rotation by time and by bytes keeps the files bounded and reports
// a window that is no longer complete.
func TestRotationBySizeAndAge(t *testing.T) {
	j, clk := newJournal(t)
	j.maxFile = 2048
	for i := 0; i < 100; i++ {
		clk.t = clk.t.Add(time.Second)
		j.Append("tick", "", strings.Repeat("d", 50))
	}
	for _, name := range []string{WorkerFile, rotated(WorkerFile)} {
		fi, err := os.Stat(filepath.Join(j.Dir(), name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Size() > j.maxFile {
			t.Errorf("%s is %d bytes", name, fi.Size())
		}
	}
	res, err := j.Read(Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Partial {
		t.Error("records of the window were rotated out: the read says so")
	}
	// Age: a file whose first record is an hour old is rotated.
	j2, clk2 := newJournal(t)
	j2.Append("first", "", "")
	clk2.t = clk2.t.Add(RotateAge + time.Second)
	j2.Append("second", "", "")
	b, _ := os.ReadFile(filepath.Join(j2.Dir(), WorkerFile))
	if strings.Contains(string(b), "first") {
		t.Errorf("the hour-old file was not rotated: %s", b)
	}
}

func TestPurgeRemovesEverything(t *testing.T) {
	j, _ := newJournal(t)
	j.Append("connected", "", "")
	_ = os.WriteFile(filepath.Join(j.Dir(), AppFile), []byte(`{"ts":"2026-12-01T10:00:00Z","kind":"x","seq":1}`+"\n"), 0o600)
	j.Begin(j.Generation("c1"))
	j.Purge()
	res, err := j.Read(Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 0 {
		t.Errorf("records after purge: %+v", res.Records)
	}
	if p := j.Begin(j.Generation("c2")); len(p) != 0 {
		t.Errorf("replay state survived the purge: %+v", p)
	}
}

// AND-08: the tail after the previous connection is replayed, never a
// record written after the replacement connection started; it stays pending
// until acknowledged, also across a reconnect that ended before (gate
// finding 22).
func TestReplayWindow(t *testing.T) {
	j, clk := newJournal(t)
	j.SetConn("c1")
	g1 := j.Generation("c1")
	if p := j.Begin(g1); len(p) != 0 {
		t.Fatalf("first connection replays %+v", p)
	}
	clk.t = clk.t.Add(time.Second)
	j.Append("planned_close", proto.ClosingPause, "")
	j.SetConn("")
	clk.t = clk.t.Add(time.Second)
	g2 := j.Generation("c2")
	clk.t = clk.t.Add(time.Second)
	j.SetConn("c2")
	j.Append("connected", "", "")
	p := j.Begin(g2)
	if len(p) != 1 || p[0].Conn != "c1" || len(p[0].Records) != 1 || p[0].Records[0].Kind != "planned_close" || p[0].Records[0].Conn != "c1" {
		t.Fatalf("replay = %+v", p)
	}
	// c2 ends before its report was acknowledged; c3 still replays c1, and c2.
	clk.t = clk.t.Add(time.Second)
	g3 := j.Generation("c3")
	p = j.Begin(g3)
	if len(p) != 2 || p[0].Conn != "c1" || len(p[0].Records) != 1 || p[1].Conn != "c2" {
		t.Fatalf("after an unacknowledged reconnect = %+v", p)
	}
	j.Ack("c1")
	j.Ack("c2")
	if p := j.Begin(g3); len(p) != 0 {
		t.Errorf("acknowledged tails are replayed again: %+v", p)
	}
	if !j.LastConnected().Equal(clk.t) {
		t.Errorf("last connected = %v", j.LastConnected())
	}
	// The pending tails are bounded.
	for i := 0; i < MaxPendingReplays+3; i++ {
		clk.t = clk.t.Add(time.Second)
		j.Begin(j.Generation("x" + string(rune('a'+i))))
	}
	if p := j.Begin(j.Generation("last")); len(p) != MaxPendingReplays {
		t.Errorf("%d pending tails kept", len(p))
	}
}

func TestReadAndroidStatus(t *testing.T) {
	dir := t.TempDir()
	if st, err := ReadAndroidStatus(dir); st != nil || err != nil {
		t.Fatalf("missing = %s %v", st, err)
	}
	_ = os.MkdirAll(filepath.Join(dir, "device"), 0o700)
	path := filepath.Join(dir, AndroidStatusPath)
	_ = os.WriteFile(path, []byte(`{ "schema": 1, "service": {"running": true} }`), 0o600)
	w := NewWatcher(dir, time.Hour)
	var seen []json.RawMessage
	w.OnChange(func(b json.RawMessage) { seen = append(seen, b) })
	if string(w.Current()) != `{"schema":1,"service":{"running":true}}` {
		t.Fatalf("current = %s", w.Current())
	}
	_ = os.WriteFile(path, []byte(`[1,2]`), 0o600)
	if w.Poll() || len(seen) != 0 {
		t.Error("an invalid document keeps the last valid status")
	}
	_ = os.WriteFile(path, []byte(`{"schema":1,"pause":{"mode":"none"}}`), 0o600)
	if !w.Poll() || len(seen) != 1 || w.Poll() {
		t.Errorf("a change is told once: %d", len(seen))
	}
	_ = os.WriteFile(path, []byte(`{"x":"`+strings.Repeat("a", proto.MaxAndroidStatus)+`"}`), 0o600)
	if _, err := ReadAndroidStatus(dir); err == nil {
		t.Error("an oversized document is refused")
	}
}
