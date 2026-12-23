package policymap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const (
	recvID = "w-recv"
	peerA  = "w-a"
	peerC  = "w-c"
)

var pubA = bytes.Repeat([]byte{0xa}, 32)

// sampleMap is the map of the receiver w-recv with a peer w-a that has rules,
// a peer w-c that only holds a bound key, and two users. Lists are out of
// order and repeat actions on purpose: Encode puts them in order.
func sampleMap() Map {
	return Map{
		Serial: 7, WorkerID: recvID, IssuedAt: 1767225600000,
		Self: Self{WorkerActions: []ops.Action{ops.ActionRead, ops.ActionMessage, ops.ActionRead}},
		Peers: []Peer{
			{WorkerID: peerC, WorkerPub: bytes.Repeat([]byte{0xc}, 32), Name: "c", OwnerID: "u-alice"},
			{WorkerID: peerA, WorkerPub: pubA, Name: "a", OwnerID: "u-bob", SignsCalls: true, Rules: []Rule{
				// K5: a direct grant of s1 on t1 at control, command shell, both file flags.
				{SourceSession: "s1", TargetSession: "t1", Kind: KindDirect, Level: LevelControl,
					Flags: []ops.RuleFlag{ops.FlagFilesPush, ops.FlagCommandShell, ops.FlagFilesPull}},
				// K5: a grant of every session of w-a on t2 at view, pull.
				{TargetSession: "t2", Kind: KindDirect, Level: LevelView, Flags: []ops.RuleFlag{ops.FlagFilesPull}},
				// K4: the nomination of m1, accepted for the whole Worker, with apps_install.
				{SourceSession: "m1", Kind: KindControl, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagAppsInstall}},
				// K7: the bound master nomination of bm on t3.
				{SourceSession: "bm", TargetSession: "t3", Kind: KindControl, VerifiedSource: true, Level: LevelMessage},
				// K7: a legacy grant of p1 pinned to its incarnation.
				{SourceSession: "p1", TargetSession: "t4", Kind: KindDirect, VerifiedSource: true, Level: LevelView},
				// K5: a direct grant of s2 on the whole Worker at control with apps_install.
				{SourceSession: "s2", Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagAppsInstall}},
			}},
		},
		Users: []User{
			{UserID: "u-bob", Name: "Bob", Actions: []ops.Action{ops.ActionRead}},
			{UserID: "u-alice", Name: "Alice <owner>", Actions: []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage,
				ops.ActionFileRead, ops.ActionFileWrite, ops.ActionAppInstall}, Keys: []Key{
				{KeyID: "k-read", Name: "reader", Actions: []ops.Action{ops.ActionRead}},
				{KeyID: "k-bound", Name: "bound", Actions: []ops.Action{ops.ActionMessage, ops.ActionRead}, WorkerID: peerC},
				{KeyID: "k-msg", Name: "messenger", Actions: []ops.Action{ops.ActionRead, ops.ActionMessage}},
			}},
		},
	}
}

func mustEncode(t *testing.T, m Map) []byte {
	t.Helper()
	b, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPolicyMapEncoding: one map has one encoding, with the member names of
// the design; Decode accepts exactly that encoding and nothing written in
// another way.
func TestPolicyMapEncoding(t *testing.T) {
	small := Map{Serial: 1, WorkerID: recvID, IssuedAt: 5,
		Self:  Self{PreviewOnly: true, WorkerActions: []ops.Action{ops.ActionRead, ops.ActionMessage}},
		Peers: []Peer{{WorkerID: peerA, WorkerPub: pubA, Name: "a", OwnerID: "u-bob", Rules: []Rule{{SourceSession: "s1", Kind: KindDirect, Level: LevelView}}}},
		Users: []User{{UserID: "u-bob", Name: "Bob", Actions: []ops.Action{ops.ActionRead}, Keys: []Key{{KeyID: "k1", Name: "k", Actions: []ops.Action{ops.ActionRead}, WorkerID: peerA}}}},
	}
	want := `{"serial":1,"worker_id":"w-recv","issued_at":5,` +
		`"self":{"preview_only":true,"worker_actions":["message","read"]},` +
		`"peers":[{"worker_id":"w-a","worker_pub":"` + identity.EncodeB64(pubA) + `","name":"a","owner_id":"u-bob","signs_calls":false,` +
		`"rules":[{"source_session":"s1","kind":"direct","verified_source":false,"level":"view","flags":[]}]}],` +
		`"users":[{"user_id":"u-bob","name":"Bob","actions":["read"],"keys":[{"key_id":"k1","name":"k","actions":["read"],"worker_id":"w-a"}]}]}`
	if got := string(mustEncode(t, small)); got != want {
		t.Fatalf("encoding =\n%s\nwant\n%s", got, want)
	}
	if got := string(mustEncode(t, Map{Serial: 1, WorkerID: recvID})); got !=
		`{"serial":1,"worker_id":"w-recv","issued_at":0,"self":{"preview_only":false,"worker_actions":[]},"peers":[],"users":[]}` {
		t.Fatalf("empty map = %s", got)
	}

	m := sampleMap()
	before := sampleMap()
	doc := mustEncode(t, m)
	// Encode works on a copy.
	if m.Peers[0].WorkerID != peerC || m.Users[0].UserID != "u-bob" || len(m.Self.WorkerActions) != 3 {
		t.Fatal("Encode changed its argument")
	}
	// Another order of the same content has the same bytes.
	p := sampleMap()
	slices.Reverse(p.Peers)
	slices.Reverse(p.Users)
	slices.Reverse(p.Peers[0].Rules)
	slices.Reverse(p.Users[1].Keys)
	if !bytes.Equal(mustEncode(t, p), doc) {
		t.Fatal("the order of the lists changes the encoding")
	}
	got, err := Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustEncode(t, got), doc) || got.Serial != before.Serial || got.Peers[0].WorkerID != peerA ||
		!slices.Equal(got.Self.WorkerActions, []ops.Action{ops.ActionMessage, ops.ActionRead}) {
		t.Fatalf("round trip = %+v", got)
	}

	var indented bytes.Buffer
	_ = json.Indent(&indented, doc, "", " ")
	other := map[string][]byte{
		"whitespace":       indented.Bytes(),
		"trailing data":    append(slices.Clone(doc), []byte(" {}")...),
		"unknown member":   []byte(strings.Replace(string(doc), `"serial":7`, `"serial":7,"extra":1`, 1)),
		"repeated member":  []byte(strings.Replace(string(doc), `"serial":7`, `"serial":7,"serial":8`, 1)),
		"other case":       []byte(strings.Replace(string(doc), `"serial":7`, `"Serial":7`, 1)),
		"null list":        []byte(strings.Replace(string(doc), `"worker_actions":["message","read"]`, `"worker_actions":null`, 1)),
		"unsorted actions": []byte(strings.Replace(string(doc), `"worker_actions":["message","read"]`, `"worker_actions":["read","message"]`, 1)),
		"other order":      []byte(strings.Replace(string(doc), `{"serial":7,"worker_id":"w-recv"`, `{"worker_id":"w-recv","serial":7`, 1)),
		"padded key":       []byte(strings.Replace(string(doc), identity.EncodeB64(pubA), identity.EncodeB64(pubA)+"=", 1)),
		"not an object":    []byte(`[]`),
		"empty":            nil,
	}
	for name, b := range other {
		if bytes.Equal(b, doc) {
			t.Fatalf("%s: the test did not change the encoding", name)
		}
		if _, err := Decode(b); proto.CodeOf(err) != proto.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestPolicyMapBounds: the map stays within its byte bound and every member
// within its own; Validate refuses each break without echoing a value.
func TestPolicyMapBounds(t *testing.T) {
	huge := Map{Serial: 1, WorkerID: recvID}
	for i := 0; len(huge.Users)*300 <= proto.MaxPolicyMapBytes; i++ {
		huge.Users = append(huge.Users, User{UserID: "u-" + itoa(i), Name: strings.Repeat("n", 250), Actions: []ops.Action{ops.ActionRead}})
	}
	if _, err := Encode(huge); proto.CodeOf(err) != proto.CodeFrameTooLarge {
		t.Fatalf("a map over the bound: %v", err)
	}
	if _, err := Decode(bytes.Repeat([]byte{' '}, proto.MaxPolicyMapBytes+1)); proto.CodeOf(err) != proto.CodeFrameTooLarge {
		t.Fatalf("a document over the bound: %v", err)
	}

	long := strings.Repeat("x", proto.MaxOriginFieldLen+1)
	cases := map[string]func(m *Map){
		"serial 0":          func(m *Map) { m.Serial = 0 },
		"serial too big":    func(m *Map) { m.Serial = proto.MaxPolicyMapSerial + 1 },
		"no worker id":      func(m *Map) { m.WorkerID = "" },
		"worker id space":   func(m *Map) { m.WorkerID = "w recv" },
		"worker id long":    func(m *Map) { m.WorkerID = long },
		"negative time":     func(m *Map) { m.IssuedAt = -1 },
		"self action":       func(m *Map) { m.Self.WorkerActions = []ops.Action{"admin"} },
		"peer twice":        func(m *Map) { m.Peers = append(m.Peers, m.Peers[0]) },
		"peer no owner":     func(m *Map) { m.Peers[0].OwnerID = "" },
		"peer key short":    func(m *Map) { m.Peers[0].WorkerPub = pubA[:31] },
		"peer name long":    func(m *Map) { m.Peers[0].Name = strings.Repeat("n", proto.MaxPolicyLabelLen+1) },
		"peer name utf8":    func(m *Map) { m.Peers[0].Name = "\xff" },
		"rule kind":         func(m *Map) { m.Peers[1].Rules[0].Kind = "grant" },
		"rule level":        func(m *Map) { m.Peers[1].Rules[0].Level = "admin" },
		"rule session":      func(m *Map) { m.Peers[1].Rules[0].TargetSession = "a:b" },
		"rule source":       func(m *Map) { m.Peers[1].Rules[0].SourceSession = " s1" },
		"rule flag":         func(m *Map) { m.Peers[1].Rules[0].Flags = []ops.RuleFlag{"root"} },
		"rule flag empty":   func(m *Map) { m.Peers[1].Rules[0].Flags = []ops.RuleFlag{ops.FlagNone} },
		"user twice":        func(m *Map) { m.Users = append(m.Users, m.Users[0]) },
		"user id":           func(m *Map) { m.Users[0].UserID = "u\tbob" },
		"user action":       func(m *Map) { m.Users[0].Actions = []ops.Action{"all"} },
		"key twice":         func(m *Map) { m.Users[0].Keys = []Key{{KeyID: "k-read", Name: "again"}} },
		"key action":        func(m *Map) { m.Users[1].Keys[0].Actions = []ops.Action{"Read"} },
		"key worker id":     func(m *Map) { m.Users[1].Keys[0].WorkerID = long },
		"key no id":         func(m *Map) { m.Users[1].Keys[0].KeyID = "" },
		"key name too long": func(m *Map) { m.Users[1].Keys[0].Name = strings.Repeat("k", proto.MaxPolicyLabelLen+1) },
	}
	for name, change := range cases {
		m := sampleMap()
		change(&m)
		err := m.Validate()
		if proto.CodeOf(err) != proto.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), "xxxx") || strings.Contains(err.Error(), "admin") {
			t.Errorf("%s: the error echoes a value: %v", name, err)
		}
		if _, err := Encode(m); err == nil {
			t.Errorf("%s: Encode accepted it", name)
		}
	}
	m := sampleMap()
	m.Peers[0].Name = strings.Repeat("n", proto.MaxPolicyLabelLen)
	m.Serial = proto.MaxPolicyMapSerial
	m.Peers = append(m.Peers, Peer{WorkerID: recvID, WorkerPub: pubA, OwnerID: "u-alice"}) // the receiver itself
	if _, err := Encode(m); err != nil {
		t.Fatalf("a map at the bounds: %v", err)
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// TestPolicyMapSignature: the map is signed with the purpose policy-map over
// the SHA-256 digest of its one encoding; a signature for another purpose, by
// another key or over other bytes does not verify, and Open reads nothing of a
// map before its signature verified.
func TestPolicyMapSignature(t *testing.T) {
	op, _ := identity.GenerateKey()
	other, _ := identity.GenerateKey()
	m := sampleMap()
	f, err := Seal(op, 4, m)
	if err != nil {
		t.Fatal(err)
	}
	doc, sig, err := f.Decode()
	if err != nil || f.CertSerial != 4 {
		t.Fatal(err)
	}
	if !bytes.Equal(doc, mustEncode(t, m)) {
		t.Fatal("the frame does not carry the one encoding")
	}
	// The signed bytes: "minion/v1/policy-map" 0x00 SHA-256(map bytes).
	digest := sha256.Sum256(doc)
	signed := append([]byte("minion/v1/policy-map\x00"), digest[:]...)
	if !ed25519.Verify(op.Public(), signed, sig) {
		t.Fatal("the signature is not over the purpose and the digest")
	}
	got, err := Open(op.Public(), f)
	if err != nil || !bytes.Equal(mustEncode(t, got), doc) {
		t.Fatalf("Open = %v", err)
	}

	resign := func(p identity.Purpose, data []byte) proto.PolicyMapFrame {
		s, err := op.Sign(p, data)
		if err != nil {
			t.Fatal(err)
		}
		g, err := proto.NewPolicyMapFrame(doc, s, 4)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	otherSig, _ := Sign(other, doc)
	byOther, _ := proto.NewPolicyMapFrame(doc, otherSig, 4)
	changed := bytes.Replace(doc, []byte(`"serial":7`), []byte(`"serial":8`), 1)
	changedFrame, _ := proto.NewPolicyMapFrame(changed, sig, 4)
	refused := map[string]proto.PolicyMapFrame{
		"purpose revoke":   resign(identity.PurposeRevoke, digest[:]),
		"purpose hub hs":   resign(identity.PurposeHandshakeHub, digest[:]),
		"purpose hub cert": resign(identity.PurposeHubCert, digest[:]),
		"over the bytes":   resign(identity.PurposePolicyMap, doc),
		"other key":        byOther,
		"changed byte":     changedFrame,
	}
	for name, g := range refused {
		if _, err := Open(op.Public(), g); !errors.Is(err, identity.ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The signature is checked first: a document that is no map, with a
	// wrong signature, fails on the signature; signed, it fails on the map.
	junk := []byte("not a map")
	junkFrame, _ := proto.NewPolicyMapFrame(junk, sig, 4)
	if _, err := Open(op.Public(), junkFrame); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Errorf("junk with a wrong signature: %v", err)
	}
	junkSig, _ := Sign(op, junk)
	junkSigned, _ := proto.NewPolicyMapFrame(junk, junkSig, 4)
	if _, err := Open(op.Public(), junkSigned); proto.CodeOf(err) != proto.CodeInvalidArgument {
		t.Errorf("signed junk: %v", err)
	}
	if _, err := Open(op.Public(), proto.PolicyMapFrame{Type: proto.TypePolicyMap, Map: f.Map, Sig: f.Sig}); proto.CodeOf(err) != proto.CodeInvalidArgument {
		t.Errorf("a frame without a certificate serial: %v", err)
	}
	if _, err := Sign(nil, doc); err == nil {
		t.Error("signed without a key")
	}
	if _, err := Seal(op, 4, Map{}); err == nil {
		t.Error("sealed an invalid map")
	}
}

// Origins of the caller classes.
func userOrigin(id string) proto.Origin { return proto.Origin{Kind: proto.OriginUser, UserID: id} }

func keyOrigin(user, key, bound string) proto.Origin {
	o := proto.Origin{Kind: proto.OriginAPIKey, UserID: user, KeyID: key, KeyBoundWorkerID: bound}
	if bound != "" {
		o.SourceWorkerID, o.SourceWorkerFP, o.SourceWorkerOwnerID = bound, "fp-"+bound, "u-alice"
	}
	return o
}

func workerOrigin(src, session, proof string) proto.Origin {
	return proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: src, SourceWorkerFP: "fp-" + src, SourceWorkerOwnerID: "u-bob",
		SourceSession: session, SourceProof: proof}
}

const (
	claimed  = proto.OriginProofClaimed
	verified = proto.OriginProofVerified
)

var all = []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage, ops.ActionManage,
	ops.ActionFileRead, ops.ActionFileWrite, ops.ActionAppInstall}

// TestPolicyMapEvaluate: the decision of the map for every caller class of
// the inventory: the map entry of the caller, only in the classes of the
// operation's row, intersected with the request's actions.
func TestPolicyMapEvaluate(t *testing.T) {
	m := sampleMap()
	type want struct {
		code    proto.Code // "" when allowed
		actions []ops.Action
		granted bool
		shell   bool
	}
	ok := func(acts ...ops.Action) want { return want{actions: acts} }
	no := want{code: proto.CodeForbidden}
	cases := []struct {
		name    string
		op      string
		origin  proto.Origin
		session string
		actions []ops.Action
		want    want
	}{
		// K1, a person.
		{"K1 owner reads", ops.OpSessionSnapshot, userOrigin("u-alice"), "t1", all,
			ok(ops.ActionAppInstall, ops.ActionFileRead, ops.ActionFileWrite, ops.ActionMessage, ops.ActionOperate, ops.ActionRead)},
		{"K1 narrowed by the request", ops.OpSendText, userOrigin("u-alice"), "t1", []ops.Action{ops.ActionOperate, ops.ActionManage}, ok(ops.ActionOperate)},
		{"K1 request without the action", ops.OpSendText, userOrigin("u-alice"), "t1", []ops.Action{ops.ActionRead}, no},
		{"K1 entry without the action", ops.OpSendKeys, userOrigin("u-bob"), "t1", all, no},
		{"K1 not in the map", ops.OpSessionSnapshot, userOrigin("u-eve"), "t1", all, no},
		{"K1 manage only for an admin", ops.OpWorkerUpdate, userOrigin("u-alice"), "", all, no},
		{"K1 on the Worker", ops.OpShareGet, userOrigin("u-alice"), "", all,
			ok(ops.ActionAppInstall, ops.ActionFileRead, ops.ActionFileWrite, ops.ActionMessage, ops.ActionOperate, ops.ActionRead)},
		// K2, an API key that is not bound.
		{"K2 its entry", ops.OpSessionSnapshot, keyOrigin("u-alice", "k-read", ""), "t1", all, ok(ops.ActionRead)},
		{"K2 beyond its entry", ops.OpSendText, keyOrigin("u-alice", "k-msg", ""), "t1", all, no},
		{"K2 revoked key, another stays", ops.OpSessionSnapshot, keyOrigin("u-alice", "k-gone", ""), "t1", all, no},
		{"K2 key of another user", ops.OpSessionSnapshot, keyOrigin("u-bob", "k-read", ""), "t1", all, no},
		{"K2 bound key without its Worker", ops.OpSessionSnapshot, keyOrigin("u-alice", "k-bound", ""), "t1", all, no},
		// K6, a Worker-bound API key on its Worker's call stream.
		{"K6 bound key", ops.OpPipeSend, keyOrigin("u-alice", "k-bound", peerC), "t1", all, ok(ops.ActionMessage, ops.ActionRead)},
		{"K6 key bound elsewhere", ops.OpPipeSend, keyOrigin("u-alice", "k-bound", peerA), "t1", all, no},
		{"K6 unbound key named as bound", ops.OpPipeSend, keyOrigin("u-alice", "k-msg", peerC), "t1", all, no},
		{"K6 unknown device", ops.OpPipeSend, keyOrigin("u-alice", "k-bound", "w-x"), "t1", all, no},
		{"K6 outside its classes", ops.OpSessionSnapshot, keyOrigin("u-alice", "k-bound", peerC), "t1", all, no},
		// K3, the receiver's own call; K9, the Hub's own request.
		{"K3 self pipe_send", ops.OpPipeSend, workerOrigin(recvID, "", ""), "t1", all, ok(ops.ActionMessage, ops.ActionRead)},
		{"K3 self with its session", ops.OpPipeSend, workerOrigin(recvID, "own", claimed), "t1", all, ok(ops.ActionMessage, ops.ActionRead)},
		{"K3 self never operates", ops.OpSendText, workerOrigin(recvID, "own", claimed), "t1", all, no},
		{"K3 not on the master lane", ops.OpPipeSend, workerOrigin(recvID, "own", verified), "t1", all, no},
		// A calling session of K4 or K5 on its own Worker holds the
		// own-Worker rule too, as in Decide.
		{"K4 K5 on the own Worker", ops.OpSessionSnapshot, workerOrigin(recvID, "own", claimed), "t1", all, ok(ops.ActionMessage, ops.ActionRead)},
		{"K4 K5 own Worker not on the master lane", ops.OpSessionSnapshot, workerOrigin(recvID, "own", verified), "t1", all, no},
		{"K9 Hub usage request", ops.OpWorkerUsage, workerOrigin(recvID, "", ""), "", all, ok(ops.ActionMessage, ops.ActionRead)},
		// K4, a session-control nomination (call stream only).
		{"K4 nomination", ops.OpSendText, workerOrigin(peerA, "m1", claimed), "t9", all,
			want{actions: []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}, granted: true}},
		{"K4 lists the Worker", ops.OpSessionsList, workerOrigin(peerA, "m1", claimed), "", all,
			want{actions: []ops.Action{ops.ActionAppInstall, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}, granted: true}},
		{"K4 apps_install", ops.OpAppInstall, workerOrigin(peerA, "m1", claimed), "", all,
			want{actions: []ops.Action{ops.ActionAppInstall, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}, granted: true}},
		{"K4 pipe_send", ops.OpPipeSend, workerOrigin(peerA, "m1", claimed), "t9", []ops.Action{ops.ActionMessage},
			want{actions: []ops.Action{ops.ActionMessage}, granted: true}},
		{"K4 not on the master lane", ops.OpSendText, workerOrigin(peerA, "m1", verified), "t9", all, no},
		{"K4 other session", ops.OpSendText, workerOrigin(peerA, "m2", claimed), "t9", all, no},
		// K5, a direct session grant.
		{"K5 command shell", ops.OpSendKeys, workerOrigin(peerA, "s1", claimed), "t1", all,
			want{actions: []ops.Action{ops.ActionFileRead, ops.ActionFileWrite, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}, granted: true, shell: true}},
		{"K5 shell with operate only", ops.OpSendText, workerOrigin(peerA, "s1", claimed), "t1", []ops.Action{ops.ActionOperate},
			want{actions: []ops.Action{ops.ActionOperate}, granted: true, shell: true}},
		{"K5 pull", ops.OpFilePull, workerOrigin(peerA, "s1", claimed), "t1", []ops.Action{ops.ActionFileRead},
			want{actions: []ops.Action{ops.ActionFileRead}, granted: true}},
		{"K5 push", ops.OpFilePush, workerOrigin(peerA, "s1", claimed), "t1", []ops.Action{ops.ActionFileWrite},
			want{actions: []ops.Action{ops.ActionFileWrite}, granted: true}},
		{"K5 other target", ops.OpSendKeys, workerOrigin(peerA, "s1", claimed), "t2", all, no},
		{"K5 any session at view", ops.OpSessionSnapshot, workerOrigin(peerA, "s9", claimed), "t2", all,
			want{actions: []ops.Action{ops.ActionFileRead, ops.ActionRead}, granted: true}},
		{"K5 push needs control", ops.OpFilePush, workerOrigin(peerA, "s9", claimed), "t2", all, no},
		{"K5 never on pipe_send", ops.OpPipeSend, workerOrigin(peerA, "s1", claimed), "t1", all, no},
		{"K5 reads the Worker", ops.OpSessionsList, workerOrigin(peerA, "s1", claimed), "", all,
			want{actions: []ops.Action{ops.ActionRead}, granted: true}},
		{"K5 apps_install at control", ops.OpAppInstall, workerOrigin(peerA, "s2", claimed), "", all,
			want{actions: []ops.Action{ops.ActionAppInstall, ops.ActionRead}, granted: true}},
		{"K5 app_install without the flag", ops.OpAppInstall, workerOrigin(peerA, "s1", claimed), "", all, no},
		{"K5 pinned grant off the master lane", ops.OpSessionSnapshot, workerOrigin(peerA, "p1", claimed), "t4", all, no},
		{"K5 no session named", ops.OpSessionSnapshot, workerOrigin(peerA, "", ""), "t2", all, no},
		// K7, a verified master session.
		{"K7 bound nomination", ops.OpSendText, workerOrigin(peerA, "bm", verified), "t3", []ops.Action{ops.ActionMessage, ops.ActionRead}, no},
		{"K7 bound nomination reads", ops.OpSessionSnapshot, workerOrigin(peerA, "bm", verified), "t3", all,
			want{actions: []ops.Action{ops.ActionMessage, ops.ActionRead}, granted: true}},
		{"K7 bound nomination reaches the Worker of its session", ops.OpSessionsList, workerOrigin(peerA, "bm", verified), "", all,
			want{actions: []ops.Action{ops.ActionMessage, ops.ActionRead}, granted: true}},
		{"K7 bound nomination off its lane", ops.OpSessionSnapshot, workerOrigin(peerA, "bm", claimed), "t3", all, no},
		{"K7 outside its classes", ops.OpSessionCapture, workerOrigin(peerA, "bm", verified), "t3", all, no},
		{"K7 pinned grant", ops.OpSessionSnapshot, workerOrigin(peerA, "p1", verified), "t4", all,
			want{actions: []ops.Action{ops.ActionRead}, granted: true}},
		{"K7 direct grant", ops.OpSendText, workerOrigin(peerA, "s1", verified), "t1", all,
			want{actions: []ops.Action{ops.ActionFileRead, ops.ActionFileWrite, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}, granted: true, shell: true}},
		// Devices.
		{"unknown calling Worker", ops.OpSessionSnapshot, workerOrigin("w-x", "s1", claimed), "t1", all, no},
		{"peer without rules", ops.OpSessionSnapshot, workerOrigin(peerC, "s1", claimed), "t1", all, no},
		// Operations.
		{"Hub answers it", ops.OpPipeRead, userOrigin("u-alice"), "t1", all, no},
		{"call op of the Hub", proto.OpLocalAuditV1, workerOrigin(recvID, "", ""), "", all, no},
		{"master lane envelope", proto.OpMasterCallV1, workerOrigin(peerA, "bm", verified), "", all, no},
		{"not in the inventory", "adb_shell", userOrigin("u-alice"), "", all, no},
		{"unknown op", "no_such_op", userOrigin("u-alice"), "", all, no},
		{"K3 outside the classes", ops.OpSessionSnapshot, workerOrigin(recvID, "", ""), "t1", all, no},
		{"no target session", ops.OpSessionSnapshot, userOrigin("u-alice"), "", all, want{code: proto.CodeInvalidArgument}},
		{"malformed origin", ops.OpSessionSnapshot, proto.Origin{Kind: proto.OriginUser}, "t1", all, want{code: proto.CodePipeOriginRefused}},
	}
	for _, c := range cases {
		d, err := Evaluate(&m, Request{Op: c.op, Origin: c.origin, Session: c.session, Actions: c.actions})
		if c.want.code != "" {
			if proto.CodeOf(err) != c.want.code {
				t.Errorf("%s: %+v, %v; want %s", c.name, d, err, c.want.code)
			}
			continue
		}
		if err != nil || !slices.Equal(d.Actions, c.want.actions) || d.Granted != c.want.granted || d.ShellOK != c.want.shell {
			t.Errorf("%s: %+v, %v; want %+v", c.name, d, err, c.want)
		}
	}

	// A Message grant sends a prompt (agent-only, submitted, not forced) as
	// the Hub routes it: message accepts it, and the executor gets the
	// operate the Hub added. Nothing else gets the prompt rule.
	pm := sampleMap()
	pm.Peers[1].Rules = append(pm.Peers[1].Rules, Rule{SourceSession: "msg", TargetSession: "t5", Kind: KindDirect, Level: LevelMessage}) // peer A
	routed := []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	prompt := Request{Op: ops.OpSendText, Origin: workerOrigin(peerA, "msg", claimed), Session: "t5", Actions: routed, PromptOnly: true}
	if d, err := Evaluate(&pm, prompt); err != nil || !slices.Equal(d.Actions, routed) || !d.Granted || d.ShellOK {
		t.Errorf("Message grant prompt: %+v, %v", d, err)
	}
	for name, rq := range map[string]Request{
		"typed text of a Message grant":  {Op: ops.OpSendText, Origin: prompt.Origin, Session: "t5", Actions: routed},
		"prompt of a message nomination": {Op: ops.OpSendText, Origin: workerOrigin(peerA, "bm", verified), Session: "t3", Actions: routed, PromptOnly: true},
		"prompt of a key with message":   {Op: ops.OpSendText, Origin: keyOrigin("u-alice", "k-msg", ""), Session: "t1", Actions: routed, PromptOnly: true},
		"keys of a Message grant":        {Op: ops.OpSendKeys, Origin: prompt.Origin, Session: "t5", Actions: routed, PromptOnly: true},
		"prompt of a view grant":         {Op: ops.OpSendText, Origin: workerOrigin(peerA, "s9", claimed), Session: "t2", Actions: routed, PromptOnly: true},
	} {
		if d, err := Evaluate(&pm, rq); proto.CodeOf(err) != proto.CodeForbidden {
			t.Errorf("%s: %+v, %v; want forbidden", name, d, err)
		}
	}

	// Without a map every request is not ready (retryable); an empty map
	// allows nothing, for no class.
	rq := Request{Op: ops.OpSessionSnapshot, Origin: userOrigin("u-alice"), Session: "t1", Actions: all}
	if _, err := Evaluate(nil, rq); proto.CodeOf(err) != proto.CodeNotReady {
		t.Fatalf("no map: %v", err)
	}
	empty := Map{Serial: 1, WorkerID: recvID}
	for _, o := range []proto.Origin{userOrigin("u-alice"), keyOrigin("u-alice", "k-read", ""), keyOrigin("u-alice", "k-bound", peerC),
		workerOrigin(recvID, "", ""), workerOrigin(peerA, "s1", claimed), workerOrigin(peerA, "bm", verified)} {
		for _, op := range []string{ops.OpSessionSnapshot, ops.OpPipeSend, ops.OpSessionsList, ops.OpWorkerUsage} {
			session := "t1"
			if r, _ := ops.LookupCallers(op); r.Resource == ops.CallResourceWorker {
				session = ""
			}
			if d, err := Evaluate(&empty, Request{Op: op, Origin: o, Session: session, Actions: all}); proto.CodeOf(err) != proto.CodeForbidden {
				t.Errorf("empty map, %s by %+v: %+v, %v", op, o, d, err)
			}
		}
	}
}

var allFlags = []ops.RuleFlag{ops.FlagCommandShell, ops.FlagFilesPull, ops.FlagFilesPush, ops.FlagAppsInstall}

// TestPolicyMapEvaluateInventory: every operation that reaches a Worker is
// decided by its row: a request in a class outside the row is refused even
// when the map would allow its caller everything.
func TestPolicyMapEvaluateInventory(t *testing.T) {
	m := Map{Serial: 1, WorkerID: recvID,
		Self: Self{WorkerActions: all},
		Peers: []Peer{{WorkerID: peerA, WorkerPub: pubA, OwnerID: "u-bob", Rules: []Rule{
			{Kind: KindDirect, Level: LevelControl, Flags: allFlags}, {Kind: KindControl, Level: LevelControl, Flags: allFlags}}}},
		Users: []User{{UserID: "u-alice", Actions: all, Keys: []Key{{KeyID: "k1", Actions: all}, {KeyID: "k2", Actions: all, WorkerID: peerA}}}},
	}
	origins := map[ops.CallerClass]proto.Origin{
		ops.CallerUser:        userOrigin("u-alice"),
		ops.CallerAPIKey:      keyOrigin("u-alice", "k1", ""),
		ops.CallerBoundKey:    keyOrigin("u-alice", "k2", peerA),
		ops.CallerWorkerSelf:  workerOrigin(recvID, "own", claimed),
		ops.CallerNomination:  workerOrigin(peerA, "s1", claimed),
		ops.CallerDirectGrant: workerOrigin(peerA, "s1", claimed),
		ops.CallerMasterLease: workerOrigin(peerA, "s1", verified),
	}
	for _, row := range ops.CallerInventory() {
		op, inCatalog := ops.Lookup(row.Op)
		for class, o := range origins {
			session := ""
			if row.Resource == ops.CallResourceSession {
				session = "t1"
			}
			_, err := Evaluate(&m, Request{Op: row.Op, Origin: o, Session: session, Actions: all})
			// K4 and K5 share an origin: either class of the row lets the
			// rule of that class count. The own-Worker rule of a calling
			// session counts in K4 and K5 as well.
			callingSession := class == ops.CallerNomination || class == ops.CallerDirectGrant || class == ops.CallerWorkerSelf
			member := slices.Contains(row.Classes, class) ||
				callingSession && (slices.Contains(row.Classes, ops.CallerNomination) || slices.Contains(row.Classes, ops.CallerDirectGrant))
			reaches := inCatalog && !row.HubAnswers && (row.Resource == ops.CallResourceSession || row.Resource == ops.CallResourceWorker)
			allowed := reaches && member && op.Actions.Permits(all...)
			if allowed != (err == nil) {
				t.Errorf("%s in %s: %v, want allowed %v", row.Op, class, err, allowed)
			}
		}
	}
}

// The Minion files folder uses Worker scope and a named destination grant
// cannot reach it.
func TestPolicyMapEvaluateWorkerScope(t *testing.T) {
	m := sampleMap()
	write := []ops.Action{ops.ActionFileWrite}
	d, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: userOrigin("u-alice"), Actions: write, WorkerScope: true})
	if err != nil || len(d.Actions) != 1 || d.Actions[0] != ops.ActionFileWrite {
		t.Fatalf("owner push = %+v, %v", d, err)
	}
	if _, err := Evaluate(&m, Request{Op: ops.OpFileList, Origin: userOrigin("u-alice"), Actions: []ops.Action{ops.ActionFileRead}, WorkerScope: true}); err != nil {
		t.Fatalf("owner list: %v", err)
	}
	// Without the area the session op still needs a session.
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: userOrigin("u-alice"), Actions: write}); err == nil {
		t.Fatal("a session push without a session was allowed")
	}
	// The direct grant of s1 (both file flags, control) does not reach it.
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: workerOrigin(peerA, "s1", claimed), Actions: write, WorkerScope: true}); err == nil {
		t.Fatal("a session grant reached the Minion files folder")
	}
	// A user without the action, a session named with it, another op.
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: userOrigin("u-bob"), Actions: write, WorkerScope: true}); err == nil {
		t.Fatal("a user without file_write pushed")
	}
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: userOrigin("u-alice"), Session: "t1", Actions: write, WorkerScope: true}); err == nil {
		t.Fatal("a Worker-scoped request with a session was allowed")
	}
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePull, Origin: userOrigin("u-alice"), Actions: []ops.Action{ops.ActionFileRead}, WorkerScope: true}); err != nil {
		t.Fatalf("owner pull: %v", err)
	}
	m.user("u-alice").Keys = append(m.user("u-alice").Keys,
		Key{KeyID: "files", Actions: write},
		Key{KeyID: "bound-files", Actions: write, WorkerID: peerA})
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: keyOrigin("u-alice", "files", ""), Actions: write, WorkerScope: true}); err != nil {
		t.Fatalf("unbound key push: %v", err)
	}
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: keyOrigin("u-alice", "bound-files", peerA), Actions: write, WorkerScope: true}); err == nil {
		t.Fatal("a Worker-bound API key pushed")
	}
}

func TestPolicyMapEvaluateMinionFilesDirectGrant(t *testing.T) {
	tests := []struct {
		name   string
		rule   Rule
		source string
		proof  string
		op     string
		want   ops.Action
	}{
		{"claimed list", Rule{Kind: KindDirect, Level: LevelView, Flags: []ops.RuleFlag{ops.FlagFilesPull}}, "s", claimed, ops.OpFileList, ops.ActionFileRead},
		{"verified pull", Rule{SourceSession: "s", Kind: KindDirect, Level: LevelView, Flags: []ops.RuleFlag{ops.FlagFilesPull}}, "s", verified, ops.OpFilePull, ops.ActionFileRead},
		{"control push", Rule{Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPush}}, "s", claimed, ops.OpFilePush, ops.ActionFileWrite},
		{"both flags push", Rule{Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPull, ops.FlagFilesPush}}, "s", claimed, ops.OpFilePush, ops.ActionFileWrite},
		{"both flags list", Rule{Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPull, ops.FlagFilesPush}}, "s", verified, ops.OpFileList, ops.ActionFileRead},
		{"view push", Rule{Kind: KindDirect, Level: LevelView, Flags: []ops.RuleFlag{ops.FlagFilesPush}}, "s", verified, ops.OpFilePush, ""},
		{"missing flag", Rule{Kind: KindDirect, Level: LevelControl}, "s", verified, ops.OpFileList, ""},
		{"named target", Rule{TargetSession: "t", Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPush}}, "s", claimed, ops.OpFilePush, ""},
		{"other source session", Rule{SourceSession: "other", Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPull}}, "s", claimed, ops.OpFilePull, ""},
		{"bare Worker", Rule{Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPull}}, "", claimed, ops.OpFileList, ""},
		{"nomination", Rule{Kind: KindControl, VerifiedSource: true, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPush}}, "s", verified, ops.OpFilePush, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := sampleMap()
			m.peer(peerA).Rules = []Rule{tt.rule}
			d, err := Evaluate(&m, Request{Op: tt.op, Origin: workerOrigin(peerA, tt.source, tt.proof), Actions: all, WorkerScope: true})
			if tt.want == "" {
				if err == nil {
					t.Fatalf("allowed: %+v", d)
				}
				return
			}
			if err != nil || !d.Granted || d.ShellOK || !slices.Equal(d.Actions, []ops.Action{tt.want}) {
				t.Fatalf("decision = %+v, %v", d, err)
			}
		})
	}
	m := sampleMap()
	peer := m.peer(peerA)
	peer.WorkerID = m.WorkerID
	peer.Rules = []Rule{{Kind: KindDirect, Level: LevelControl, Flags: []ops.RuleFlag{ops.FlagFilesPush}}}
	if _, err := Evaluate(&m, Request{Op: ops.OpFilePush, Origin: workerOrigin(m.WorkerID, "s", claimed), Actions: all, WorkerScope: true}); err == nil {
		t.Fatal("the target Worker used a peer's grant to push to itself")
	}
}
