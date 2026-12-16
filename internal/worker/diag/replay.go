package diag

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// ReplayFile holds the replay state across process death: the latest
// welcomed connection, and the tails of earlier connections that the Hub has
// not acknowledged yet. The two are kept apart, so that a reconnect that ends
// before its replay was acknowledged does not lose the older evidence.
const ReplayFile = "replay.json"

// MaxPendingReplays bounds the unacknowledged tails kept; the oldest goes.
const MaxPendingReplays = 4

// pendingWindow is the tail of one ended connection: its records from Since
// (the connection's start) to Until (the start of the connection after it).
type pendingWindow struct {
	Conn  string `json:"conn"`
	Since string `json:"since"`
	Until string `json:"until"`
}

// replayState is the content of ReplayFile.
type replayState struct {
	Conn    proto.ConnGeneration `json:"conn"`
	Pending []pendingWindow      `json:"pending,omitempty"`
}

// PendingReplay is the tail of an ended connection that waits for the Hub's
// acknowledgement.
type PendingReplay struct {
	Conn    string
	Records []proto.DiagRecord
}

func (j *Journal) loadReplay() replayState {
	var st replayState
	if b, err := os.ReadFile(filepath.Join(j.dir, ReplayFile)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (j *Journal) saveReplay(st replayState) {
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	tmp := filepath.Join(j.dir, ReplayFile+".tmp")
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(j.dir, ReplayFile))
}

// Begin records cur as the latest welcomed connection, turns the previous
// one into a pending tail, and returns every tail the Hub has not
// acknowledged (oldest first), each with its records (newest kept, at most
// proto.MaxDiagReplay, oldest first). [Journal.Ack] removes a tail once the
// Hub took it.
func (j *Journal) Begin(cur proto.ConnGeneration) []PendingReplay {
	j.mu.Lock()
	st := j.loadReplay()
	if st.Conn.ID != "" && st.Conn.ID != cur.ID && !slices.ContainsFunc(st.Pending, func(p pendingWindow) bool { return p.Conn == st.Conn.ID }) {
		st.Pending = append(st.Pending, pendingWindow{Conn: st.Conn.ID, Since: st.Conn.At, Until: cur.At})
	}
	if n := len(st.Pending); n > MaxPendingReplays {
		st.Pending = st.Pending[n-MaxPendingReplays:]
	}
	st.Conn = cur
	j.saveReplay(st)
	pending := slices.Clone(st.Pending)
	j.mu.Unlock()
	var out []PendingReplay
	for _, p := range pending {
		out = append(out, PendingReplay{Conn: p.Conn, Records: j.window(p)})
	}
	return out
}

// window reads the records of one pending tail.
func (j *Journal) window(p pendingWindow) []proto.DiagRecord {
	since, ok := parseStamp(p.Since)
	if !ok {
		return nil
	}
	until, ok := parseStamp(p.Until)
	if !ok {
		until = j.now()
	}
	res, err := j.Read(Query{Since: since, Until: until, Limit: proto.MaxDiagReplay})
	if err != nil {
		return nil
	}
	// The window starts at the attempt's millisecond: a record of that same
	// millisecond belongs to the old connection only when it names it (a
	// process start just before the attempt does not).
	out := res.Records[:0]
	for _, r := range res.Records {
		if t, ok := parseStamp(r.TS); r.Conn == p.Conn || ok && t.After(since) {
			out = append(out, r)
		}
	}
	return out
}

// Ack removes the pending tail of conn: the Hub took it.
func (j *Journal) Ack(conn string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.loadReplay()
	n := len(st.Pending)
	st.Pending = slices.DeleteFunc(st.Pending, func(p pendingWindow) bool { return p.Conn == conn })
	if len(st.Pending) != n {
		j.saveReplay(st)
	}
}

// LastConnected returns when the latest welcomed connection of this
// enrollment started, across restarts; zero when unknown.
func (j *Journal) LastConnected() time.Time {
	j.mu.Lock()
	st := j.loadReplay()
	j.mu.Unlock()
	t, _ := parseStamp(st.Conn.At)
	return t
}
