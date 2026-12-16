package proto

// HubPolicyApply is the Hub's private control frame that hands a Worker the
// Hub policy of its device (D10, contract C1): the Unattended preset an
// administrator assigned or removed. It is the first frame of an op stream the
// Hub opened on the authenticated link of a Worker that announced
// FeatureHubPolicyV1; it is not an op, so no caller can produce it. The
// Worker persists the value for the app and acknowledges the revision only
// after it was stored (HubPolicyAck); the Hub records it as applied then.
// The welcome still carries the value for the initial state.
type HubPolicyApply struct {
	Type string `json:"type"`
	// WorkerID is the Worker the frame is addressed to; the Worker refuses a
	// frame for another id.
	WorkerID string `json:"worker_id"`
	// Revision orders the Hub's changes of this Worker's policy (from 1).
	Revision uint64 `json:"revision"`
	// Unattended is the Unattended preset now.
	Unattended bool `json:"unattended"`
	// MigrateAsk: the Hub mapped the device's legacy Ask to Hub Manual
	// (AND-38); the app switches its own setting to Automatic once.
	MigrateAsk bool `json:"migrate_ask,omitempty"`
	// FilesSend and FilesReceive are what the Hub's side allows for files
	// leaving and arriving on this Worker (gate finding 24, the values of
	// ops.HubFileRule); empty from a Hub that does not say.
	FilesSend    string `json:"files_send,omitempty"`
	FilesReceive string `json:"files_receive,omitempty"`
}

// Check validates the frame without the connection.
func (f HubPolicyApply) Check() *Error {
	switch {
	case f.Type != TypeHubPolicyApply:
		return NewError(CodeInvalidArgument, "not a hub.policy frame")
	case f.WorkerID == "" || f.Revision == 0:
		return NewError(CodeInvalidArgument, "the hub.policy frame lacks its Worker or revision")
	}
	return nil
}

// HubPolicyAck is the result of an applied HubPolicyApply: the revision the
// Worker stored.
type HubPolicyAck struct {
	Revision uint64 `json:"revision"`
}
