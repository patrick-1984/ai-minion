// Package workers is the Hub side of the Worker connection: the permanent Hub
// identity, the registry of online Workers and the connect endpoint (AD-3 to
// AD-6, AD-9, AD-17).
//
// Story 4.3 provides:
//
//   - identity.go: [Identity], the Hub's two-tier identity as this package sees
//     it (design hub-identity-v2, protocol 3.0): the ROOT key that Workers pin
//     and an OPERATIONAL key with its certificate, which signs sig_hub, the
//     pairing confirmation and every revoke. The keys live in the Hub identity
//     service (internal/hub/hubid); a connection takes the snapshot (root,
//     operational key, certificate, activation generation) once, and the
//     registry admits it only while its generation is current. [ReadIdentity]
//     reads a plain 0.6 root file without creating anything.
//   - registry.go: [Registry], the online Workers with their negotiated
//     version and announced ops, and [Registry.OpenOp], the only way the Hub
//     opens an op stream. It refuses an op the Worker did not announce with
//     unsupported_op and an offline Worker with worker_offline.
//   - connect.go: [Handler], the handler of GET /api/v1/worker/connect, and
//     [Service], which ties identity, registry and handler together.
//
// # Connect phase
//
// The endpoint applies the "connect" rate limit by client IP before the
// WebSocket upgrade, then runs the AD-6 handshake. After the handshake, and
// before yamux starts, the Hub answers inside the encrypted channel with
// exactly one frame, a uint32 big-endian length plus a JSON object (at most
// proto.StreamFrameLimit bytes), written to and read from the transport
// Channel:
//
//	{"type":"welcome","worker_id":"...","name":"...","owner":"...","kind":"private|infrastructure",
//	 "policy":{"preview_only":false},"proto_min":"3.0","proto_max":"3.0"}
//	{"type":"revoke","sig":"<base64url>"}   // sig: purpose "revoke" over transcript_hash, by the Hub key
//	{"type":"not_enrolled"}                 // non-destructive: the Worker keeps its state
//
// After welcome both sides start yamux on the same Channel (Worker client, Hub
// server). After revoke or not_enrolled the Hub closes the connection. A Worker
// therefore uses transport.Dial, transport.WorkerHandshake, reads this frame
// from the Channel and then transport.NewSession. proto_min and proto_max are
// the Hub's supported protocol range (current minor and N-1) that
// "minion update" compares against (AD-4).
//
// Only the connect handshake mode is served here. Stories 4.5 (enroll_invite)
// and 4.8 (pair_code) register their [ModeHandler] on the [Handler].
//
// # Transition chain
//
// rotate.go holds [ChainSource], which feeds the stored transition chain to the
// connect endpoint. It is sent in connect mode and cut at the root of the
// connection's snapshot; a Worker pinned to any older root follows it (the
// transport handshake skips the links before the pinned root and verifies the
// rest). The master-key rotation itself is hubid.Service.RotateMaster.
//
// # Pairing recovery
//
// pairing.go resumes a pairing the Hub committed but the Worker never recorded
// (same code, same Worker key, same owner, until the code's expiry), and
// pairing_reissue.go lets the owner re-issue the pairing of a Worker that never
// connected (design 12.2 and 12.3).
//
// # Invitation codes
//
// invitations.go also makes, lists and revokes invitation codes MN-XXXX-XXXX
// ([Invitations.CreateCode]): a validity per invitation (one hour by default,
// at most a week for a non-admin, unlimited for an admin), a number of uses
// (one by default, at most 100 for a non-admin, 1 000 000 for an admin; a
// code with more than one use has the long form MN-XXXX-XXXX-XXXX) and, for
// an admin, "approve at once" and the kind infrastructure. The code is kept
// sealed with the data key while it can be redeemed; the enrollment with a
// code is store.Store.EnrollWithCode.
//
// The invitation keys stay for one use: the Hub page makes one-time keys for
// small devices that cannot use codes (Q1), and [Invitations.Create] refuses a
// reusable key. The enroll_invite mode refuses a one-time key from a client
// whose hello announces
// proto.FeatureEnrollCode ("use an invitation code"); reusable keys and the
// infrastructure key file are not affected.
//
// enroll.go serves the handshake mode enroll_code ([RegisterCodeEnroller]):
// the enroll rate limit and the lookup of the code before any key work, one
// handshake per code at a time (busy for a second one), a wrong code retires
// a code with one use and is counted on a code with several uses (the 1000th
// retires it), a handshake that ends before the Worker's confirmation
// releases it, and a Worker that proved the code is enrolled in one
// transaction or, for a removed key, gets the signed revoke. A claim ends when the identity
// generation of its handshake is no longer admitted.
//
// invitation_reveal.go shows an unused code again to its creator or an admin
// ([Invitations.RevealCode]); the credential check made for that invitation is
// the caller's, and every reveal is audited. enrollment_reissue.go issues a
// repair code for a Worker that enrolled with a code and never connected
// ([Invitations.ReissueEnrollment]): it is bound to the Worker row and its
// key, and only that key can use it. The operations that serve codes are in
// internal/hub/api (h_invitation_codes.go).
//
// # Access map
//
// policy_push.go delivers the access map of epic E4 to the Workers that
// announce it: the welcome of a Worker that announced
// proto.FeaturePolicyMap states the enforcement model map; an approved one is
// registered for the change marks of the store before the facts of its first
// map are read, and gets the map signed with the operational key of its
// connection as the first frame of an op stream the Hub opens. A change mark
// sends a new map about a second later, an expiry of a grant or an API key in
// the map is marked at its time, and a map that is not acknowledged in time
// ends the connection. [Registry.OpenOpChecked] opens no op stream towards
// the Worker until it acknowledged a current map. [Service.WorkerAccess] shows
// who can access a Worker (worker_access_get): the map the Hub would send it
// now and the serial its connection acknowledged ([Registry.AckedMap]).
//
// # Signed calls
//
// call_sign.go relays the signed Worker calls of epic E5 behind its build
// switch (proto.CallSignEnabled): the welcome states call_sign_v1 to a Worker
// that announced proto.FeatureCallSign; the call server answers
// target_resolve itself; the Router sends a target that announced the feature
// the caller's proof with the bytes of its arguments unchanged and the Hub's
// own members in hub_args, in place of the arguments; and the access maps
// list each peer with signs_calls from its latest connection. The Hub does
// not check the proof; the target does.
//
// Owner: Story 4.3 and later stories of epic 4.
package workers
