package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// The access map on the Worker (epic E4, change map items A5 and A16; design
// 3.3, flow 4.5). The welcome states the enforcement model of a connection:
// without the member enforcement it is the legacy model, with the value map
// the connection is in map enforcement, and any other value ends it
// ([Connector] reads it before it applies the welcome). A connection in map
// enforcement holds its access map in memory only: it starts without one, a
// new map replaces the one before in one step, and the map ends with the
// connection.
//
// The Hub sends a map as the first frame of an op stream it opens
// (proto.TypePolicyMap). The Worker verifies the signature with the
// operational key of this connection's certificate (purpose policy-map)
// before it reads anything of the map, checks that the map is for this
// Worker, ignores a map older than the one it holds, swaps the map, decides
// the running reads of the Hub again (the op server ends those the new map no
// longer allows, change map item A18), writes the log row of the change and
// answers policy.ack with the serial it holds. A changed map whose log row
// cannot be written is not acknowledged: the connection keeps it in force and
// ends. A
// map that does not verify or is not for this Worker is not applied, is
// logged as refused and ends the connection. Until the first map arrives the
// op server refuses every request of the Hub with not_ready.

// mapLogTimeout bounds the write of one row of the policy log.
const mapLogTimeout = 10 * time.Second

// mapSummaryMax bounds, in runes, the summary of one row of the policy log.
const mapSummaryMax = 1000

// MapLog is the log of the access maps; *store.Store implements it.
type MapLog interface {
	AppendPolicyLog(ctx context.Context, row store.PolicyLogRow) error
}

var _ MapLog = (*store.Store)(nil)

// PolicyMapReceiver applies the Hub's signed access map, the first frame of
// an op stream that is not an op.request; *Connector implements it. It
// answers on the stream with answer.
type PolicyMapReceiver interface {
	HandlePolicyMap(l *Link, raw json.RawMessage, answer func(frame any))
}

var _ PolicyMapReceiver = (*Connector)(nil)

// linkMap is the access map of one connection in map enforcement.
type linkMap struct {
	// mu makes the serial check, the swap and the log row of a map one step.
	mu  sync.Mutex
	cur atomic.Pointer[policymap.Map]
	// runMu guards running: the reads of the Hub in flight on this
	// connection, which every new map decides again (opserver.go).
	runMu   sync.Mutex
	running map[*mapCall]struct{}
}

// accessMap returns the map the connection holds: nil in the legacy model and
// before the first map.
func (l *Link) accessMap() *policymap.Map {
	if l == nil || l.maps == nil {
		return nil
	}
	return l.maps.cur.Load()
}

// awaitsMap reports whether the connection is in map enforcement and holds no
// map yet: the Worker then refuses every request of the Hub with not_ready.
func (l *Link) awaitsMap() bool { return l != nil && l.maps != nil && l.maps.cur.Load() == nil }

// errNotReady is the answer to a request of the Hub that arrives before the
// first map of a connection in map enforcement. It is retryable.
func errNotReady() *proto.Error {
	return proto.NewError(proto.CodeNotReady, "this Worker has no access map from the Hub yet; retry shortly")
}

// mapLogBase is the content of the last map this process logged as applied:
// the log row of a new map says how the new map differs from it. No decision
// reads it; a map is applied only to the connection it arrived on.
type mapLogBase struct {
	mu   sync.Mutex
	last *policymap.Map
}

// HandlePolicyMap handles a policy.map frame that the Hub sent over the live
// connection l, as the first frame of an op stream, and answers it with
// answer. On a connection in the legacy model it is refused as unsupported.
func (c *Connector) HandlePolicyMap(l *Link, raw json.RawMessage, answer func(frame any)) {
	if l.maps == nil {
		answer(proto.NewError(proto.CodeUnsupportedOp, "the Hub stated no map enforcement for this connection").Frame())
		return
	}
	l.maps.mu.Lock()
	defer l.maps.mu.Unlock()
	row := store.PolicyLogRow{Verdict: store.PolicyRefused}
	refuse := func(e *proto.Error, why string) {
		// The connection ends: from here on it decides nothing by the map it
		// held (requests get not_ready, running reads end).
		l.maps.cur.Store(nil)
		l.maps.decideRunning()
		row.Summary = why
		c.log.Warn("refused an access map of the Hub; the connection is ended", "reason", why)
		if err := c.appendMapLog(l, row); err != nil {
			c.log.Warn("the log row of a refused access map was not written", "error", err.Error())
		}
		answer(e.Frame())
		_ = l.Session.Close()
	}
	var f proto.PolicyMapFrame
	if err := proto.DecodeFrame(raw, &f); err != nil {
		refuse(errorAsProto(err), "the policy.map frame cannot be read")
		return
	}
	doc, sig, err := f.Decode()
	if err != nil {
		refuse(errorAsProto(err), "the policy.map frame cannot be read")
		return
	}
	digest := sha256.Sum256(doc)
	row.MapSHA256, row.Sig, row.CertSerial = digest[:], sig, f.CertSerial
	// Nothing of the map is read before its signature verified.
	if err := policymap.Verify(l.opPub, doc, sig); err != nil {
		refuse(proto.NewError(proto.CodeForbidden, "the access map is not signed by the key of this connection"),
			"the signature does not verify with the operational key of this connection")
		return
	}
	if f.CertSerial != l.certSerial {
		refuse(proto.NewError(proto.CodeForbidden, "the access map names another certificate than the one of this connection"),
			"the map names another certificate than the one of this connection")
		return
	}
	m, err := policymap.Decode(doc)
	if err != nil {
		refuse(errorAsProto(err), "the map is not a valid access map")
		return
	}
	row.Serial = m.Serial
	if m.WorkerID != l.Welcome.WorkerID {
		refuse(proto.NewError(proto.CodeForbidden, "the access map is for another Worker"), "the map is for another Worker")
		return
	}
	if held := l.maps.cur.Load(); held != nil && m.Serial < held.Serial {
		// An older map is ignored; the answer names the map in force.
		c.log.Warn("ignored an access map older than the one this Worker holds", "serial", m.Serial, "held", held.Serial)
		answer(proto.PolicyAck{Type: proto.TypePolicyAck, Serial: held.Serial})
		return
	}
	if m.Self.PreviewOnly && c.cfg.Policy != nil {
		// The signed map restricts the Worker to preview: enforced before the
		// map is acknowledged (the welcome said it too, or the change of the
		// restriction ends the connection after this map).
		c.cfg.Policy.SetHubPreviewOnly(true)
	}
	l.maps.cur.Store(&m)
	// The running reads are decided again with the swap, before the log row
	// is written: a read the map withdrew does not finish during that write.
	l.maps.decideRunning()
	if err := c.logAppliedMap(l, row, &m); err != nil {
		// A changed map is acknowledged only once its log row is recorded
		// (P2, one row per applied change). The Hub opens no op stream before
		// the acknowledgement; without it the connection ends and the Hub
		// sends the map again on the next one. The new map stays in force
		// until then: what it withdrew is never given back, and no request
		// falls back to the legacy model.
		c.log.Warn("the log row of an applied access map was not written; the map is not acknowledged and the connection is ended",
			"serial", m.Serial, "error", err.Error())
		answer(proto.NewError(proto.CodeInternal, "this Worker could not record the access map in its log; it is not acknowledged").Frame())
		_ = l.Session.Close()
		return
	}
	answer(proto.PolicyAck{Type: proto.TypePolicyAck, Serial: m.Serial})
}

// logAppliedMap writes the log row of an applied map that differs from the
// last map this process logged. It returns the error of a row that cannot be
// written; the next row then describes the change from the last row written.
func (c *Connector) logAppliedMap(l *Link, row store.PolicyLogRow, m *policymap.Map) error {
	c.mapLog.mu.Lock()
	defer c.mapLog.mu.Unlock()
	summary, changed := mapChange(c.mapLog.last, m)
	if !changed {
		c.log.Debug("applied the access map of the Hub; it did not change", "serial", m.Serial)
		return nil
	}
	c.log.Info("applied a changed access map of the Hub", "serial", m.Serial, "peers", len(m.Peers), "users", len(m.Users))
	row.Verdict, row.Summary = store.PolicyApplied, summary
	if err := c.appendMapLog(l, row); err != nil {
		return err
	}
	c.mapLog.last = m
	return nil
}

// appendMapLog writes one row of the policy log, when the Worker keeps one.
func (c *Connector) appendMapLog(l *Link, row store.PolicyLogRow) error {
	if c.cfg.PolicyLog == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(l.Context()), mapLogTimeout)
	defer cancel()
	return c.cfg.PolicyLog.AppendPolicyLog(ctx, row)
}

// mapChange compares the map m with base, the last map this process logged
// (nil before the first). It reports whether m differs from base in anything
// but its serial and its time of issue, and a summary of the change for the
// policy log.
func mapChange(base, m *policymap.Map) (string, bool) {
	if base == nil {
		keys := 0
		for _, u := range m.Users {
			keys += len(u.Keys)
		}
		return fmt.Sprintf("first map since the Worker started: %d peers, %d users, %d API keys", len(m.Peers), len(m.Users), keys), true
	}
	var items []string
	add := func(format string, a ...any) { items = append(items, fmt.Sprintf(format, a...)) }
	if base.Self.PreviewOnly != m.Self.PreviewOnly {
		add("preview-only %s", onOff(m.Self.PreviewOnly))
	}
	if !slices.Equal(base.Self.WorkerActions, m.Self.WorkerActions) {
		add("own actions: %s -> %s", actionList(base.Self.WorkerActions), actionList(m.Self.WorkerActions))
	}

	peers := map[string]policymap.Peer{}
	for _, p := range base.Peers {
		peers[p.WorkerID] = p
	}
	for _, p := range m.Peers {
		old, ok := peers[p.WorkerID]
		delete(peers, p.WorkerID)
		switch {
		case !ok:
			add("peer added: %s", mapLabel(p.Name, p.WorkerID))
		case !reflect.DeepEqual(old, p):
			add("peer changed: %s", mapLabel(p.Name, p.WorkerID))
		}
	}
	for _, p := range base.Peers {
		if _, gone := peers[p.WorkerID]; gone {
			add("peer removed: %s", mapLabel(p.Name, p.WorkerID))
		}
	}

	users := map[string]policymap.User{}
	for _, u := range base.Users {
		users[u.UserID] = u
	}
	for _, u := range m.Users {
		old, ok := users[u.UserID]
		delete(users, u.UserID)
		switch {
		case !ok:
			add("user added: %s: %s", mapLabel(u.Name, u.UserID), actionList(u.Actions))
		case !slices.Equal(old.Actions, u.Actions):
			add("user changed: %s: %s -> %s", mapLabel(u.Name, u.UserID), actionList(old.Actions), actionList(u.Actions))
		case old.Name != u.Name:
			add("user changed: %s", mapLabel(u.Name, u.UserID))
		}
	}
	for _, u := range base.Users {
		if _, gone := users[u.UserID]; gone {
			add("user removed: %s", mapLabel(u.Name, u.UserID))
		}
	}

	type userKey struct {
		policymap.Key
		userID string
	}
	keysOf := func(mm *policymap.Map) []userKey {
		var out []userKey
		for _, u := range mm.Users {
			for _, k := range u.Keys {
				out = append(out, userKey{Key: k, userID: u.UserID})
			}
		}
		return out
	}
	keys := map[string]userKey{}
	for _, k := range keysOf(base) {
		keys[k.KeyID] = k
	}
	for _, k := range keysOf(m) {
		old, ok := keys[k.KeyID]
		delete(keys, k.KeyID)
		switch {
		case !ok:
			add("API key added: %s: %s", mapLabel(k.Name, k.KeyID), actionList(k.Actions))
		case !slices.Equal(old.Actions, k.Actions):
			add("API key changed: %s: %s -> %s", mapLabel(k.Name, k.KeyID), actionList(old.Actions), actionList(k.Actions))
		case !reflect.DeepEqual(old, k):
			add("API key changed: %s", mapLabel(k.Name, k.KeyID))
		}
	}
	for _, k := range keysOf(base) {
		if _, gone := keys[k.KeyID]; gone {
			add("API key removed: %s", mapLabel(k.Name, k.KeyID))
		}
	}
	if len(items) == 0 {
		return "", false
	}
	return proto.SafeText(strings.Join(items, "; "), mapSummaryMax), true
}

// mapLabel names a principal of the map in the log: its name (a label of the
// Hub, made terminal-safe) and its id.
func mapLabel(name, id string) string {
	if name = proto.SafeText(name, 64); name == "" {
		return id
	}
	return name + " (" + id + ")"
}

func actionList(as []ops.Action) string {
	if len(as) == 0 {
		return "none"
	}
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = string(a)
	}
	return strings.Join(s, ",")
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
