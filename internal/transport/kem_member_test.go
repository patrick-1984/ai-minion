package transport

import (
	"encoding/json"
	"os"
	"testing"
)

// The rule on the kem_ct member, with the vectors that the thin Worker's tests
// share (clients/core/tests/gen_vectors.py): a member name that encoding/json
// would read as kem_ct must be spelled exactly so and appear once.
func TestCheckKEMMemberSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/kem_member_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name string `json:"name"`
			JSON string `json:"json"`
			OK   bool   `json:"ok"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) == 0 {
		t.Fatalf("vectors: %v", err)
	}
	for _, c := range doc.Cases {
		if err := checkKEMMember([]byte(c.JSON), "kem_ct"); (err == nil) != c.OK {
			t.Errorf("%s: %v, want ok=%v", c.Name, err, c.OK)
		}
	}
	// What the rule protects: encoding/json reads every refused spelling as
	// the field, so without the rule Go and C would disagree.
	var h HubHello
	if err := json.Unmarshal([]byte(`{"kem_ct":"AAAA"}`), &h); err != nil || len(h.KemCT) == 0 {
		t.Fatalf("encoding/json no longer reads an escaped member name: %v", err)
	}
}
