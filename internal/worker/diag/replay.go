package diag

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// ReplayFile holds the connection the journal tail is replayed for: the
// latest welcomed connection, kept across process death, so that the next
// connection sends what was recorded after it once.
const ReplayFile = "replay.json"

// replayState is the content of ReplayFile.
type replayState struct {
	Conn proto.ConnGeneration `json:"conn"`
}

// Replay returns the records the Hub has not seen of the previous welcomed
// connection: those after its start and before cur started, newest first
// cut to proto.MaxDiagReplay, oldest first in the result. prev is the id of
// that connection; "" when there is none.
func (j *Journal) Replay(cur proto.ConnGeneration) (prev string, recs []proto.DiagRecord) {
	b, err := os.ReadFile(filepath.Join(j.dir, ReplayFile))
	if err != nil {
		return "", nil
	}
	var st replayState
	if json.Unmarshal(b, &st) != nil || st.Conn.ID == "" || st.Conn.ID == cur.ID {
		return "", nil
	}
	since, ok := parseStamp(st.Conn.At)
	if !ok {
		return "", nil
	}
	until, ok := parseStamp(cur.At)
	if !ok {
		until = j.now()
	}
	res, err := j.Read(Query{Since: since, Until: until, Limit: proto.MaxDiagReplay})
	if err != nil {
		return st.Conn.ID, nil
	}
	// The window starts at the attempt's millisecond: a record of that same
	// millisecond belongs to the old connection only when it names it (a
	// process start just before the attempt does not).
	out := res.Records[:0]
	for _, r := range res.Records {
		if t, ok := parseStamp(r.TS); r.Conn == st.Conn.ID || ok && t.After(since) {
			out = append(out, r)
		}
	}
	return st.Conn.ID, out
}

// Connected records cur as the latest welcomed connection: the next
// connection replays what follows it.
func (j *Journal) Connected(cur proto.ConnGeneration) {
	b, err := json.Marshal(replayState{Conn: cur})
	if err != nil {
		return
	}
	tmp := filepath.Join(j.dir, ReplayFile+".tmp")
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(j.dir, ReplayFile))
}

// LastConnected returns when the latest welcomed connection of this
// enrollment started, across restarts; zero when unknown.
func (j *Journal) LastConnected() time.Time {
	b, err := os.ReadFile(filepath.Join(j.dir, ReplayFile))
	if err != nil {
		return time.Time{}
	}
	var st replayState
	if json.Unmarshal(b, &st) != nil {
		return time.Time{}
	}
	t, _ := parseStamp(st.Conn.At)
	return t
}
