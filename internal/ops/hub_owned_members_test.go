package ops

import (
	"slices"
	"testing"
)

// TestCallProofVectorsHubOwned: the members a signed call leaves to the Hub
// (epic E5) are the column "Hub members" of the caller inventory, per
// operation and as a copy: message_id of pipe_send, agent_only and submit of
// send_text, the transfer members of the file operations. A member that a
// caller declares (kind, size and entries of file_push) is the caller's,
// although producers do not offer it.
func TestCallProofVectorsHubOwned(t *testing.T) {
	for _, r := range CallerInventory() {
		got := HubOwnedMembers(r.Op)
		if !slices.Equal(got, r.HubMembers) || (got == nil) != (len(r.HubMembers) == 0) {
			t.Errorf("%s: %v, want %v", r.Op, got, r.HubMembers)
		}
	}
	legs := []string{"leg_token", "max_bytes", "max_entries", "transfer_id"}
	want := map[string][]string{
		OpPipeSend: {"message_id"}, OpSendText: {"agent_only", "submit"}, OpFilePull: legs, OpFilePush: legs,
		OpSendKeys: nil, OpSessionSnapshot: nil, OpWorkersList: nil, "no_such_op": nil,
	}
	for op, w := range want {
		if got := HubOwnedMembers(op); !slices.Equal(got, w) {
			t.Errorf("%s: %v, want %v", op, got, w)
		}
	}
	for _, m := range []string{"kind", "size", "entries"} {
		if !HiddenMember(OpFilePush, m) || slices.Contains(HubOwnedMembers(OpFilePush), m) {
			t.Errorf("file_push %s: the caller declares it", m)
		}
	}
	got := HubOwnedMembers(OpSendText)
	got[0] = "changed"
	if again := HubOwnedMembers(OpSendText); again[0] != "agent_only" {
		t.Errorf("the list shares memory with the inventory: %v", again)
	}
}
