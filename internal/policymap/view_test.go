package policymap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestAccessViewOfAMap: the readable form of a map is in the order of its one
// encoding, so the Hub's view of the map it builds and the Worker's view of
// the map it decoded agree; it carries the names, the rules and the keys of
// the people, but not the Workers' keys, and empty lists stay lists.
func TestAccessViewOfAMap(t *testing.T) {
	m := sampleMap()
	doc, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	built, _ := json.Marshal(m.View())
	held, _ := json.Marshal(decoded.View())
	if string(built) != string(held) {
		t.Fatalf("the view of the built map differs from the view of the decoded one:\n%s\n%s", built, held)
	}
	v := m.View()
	if v.Serial != 7 || v.WorkerID != recvID || !v.IssuedAt.Time().Equal(time.UnixMilli(1767225600000)) ||
		len(v.Peers) != 2 || v.Peers[0].WorkerID != peerA || v.Peers[0].Name != "a" || len(v.Peers[0].Rules) != 6 ||
		v.Peers[1].WorkerID != peerC || v.Peers[1].Rules == nil || len(v.Peers[1].Rules) != 0 ||
		len(v.Users) != 2 || v.Users[0].UserID != "u-alice" || len(v.Users[0].Keys) != 3 || v.Users[0].Keys[0].KeyID != "k-bound" ||
		v.Users[0].Keys[0].WorkerID != peerC || v.Users[1].Keys == nil {
		t.Fatalf("view = %+v", v)
	}
	if strings.Contains(string(built), "pub") || strings.Contains(string(built), "null") {
		t.Fatalf("view = %s", built)
	}
	// The view does not share the lists of the map.
	v.Self.WorkerActions[0] = "changed"
	if m.Self.WorkerActions[0] == "changed" {
		t.Fatal("the view aliases the map")
	}
}
