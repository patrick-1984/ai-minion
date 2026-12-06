package ops

import "testing"

// TestRetirementOperationsAreUnknown (epic E6, item H34): the operations of
// the retired pairing code are no operations any more; the Hub answers them
// like any unknown operation.
func TestRetirementOperationsAreUnknown(t *testing.T) {
	for _, name := range []string{"pairing_claim", "worker_pairing_reissue"} {
		if _, ok := Lookup(name); ok {
			t.Errorf("%s is still in the operation catalog", name)
		}
	}
}
