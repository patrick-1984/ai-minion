// Package transport implements the WebSocket transport, the handshake, the encrypted secure channel, yamux multiplexing and the stream kinds between Worker and Hub (AD-3, AD-6). It is the only package that imports yamux and websocket.
//
// Story 4.1 (handshake and secure channel) provides:
//
//   - handshake.go: the Worker and Hub state machines of the AD-6 handshake,
//     WorkerHandshake and HubHandshake, for the modes connect, enroll_invite,
//     pair_code, enroll_code and register. They run on any net.Conn (a
//     WebSocket NetConn, net.Pipe in tests), exchange raw handshake frames
//     (uint32 length plus JSON, at most 64 KiB) and return a Channel. The
//     Worker checks the Hub key against its pin (after applying the Hub's
//     transition chain), against the invitation fingerprint, or through CPace
//     confirmation (AD-8, internal/pake). Trust depends on TLS only where no
//     code and no fingerprint from the person authenticates the Hub: an
//     admitted pairing request (pair.admit) and the first contact of register
//     mode (epic E2) accept the Hub's root on a dial that was verified TLS
//     straight to the configured host (DialFacts.DirectVerified, decision
//     D9). register mode has no code and no CPace; a Worker that reconnects
//     in it accepts only the root of its resume record.
//     sig_worker is sent only after the Hub is authenticated, in every mode.
//     In the CPace modes the Worker's pake.confirm goes first, because the
//     Hub, which alone counts attempts, never reveals its tag to an
//     unverified peer. enroll_code (epic E1) is the pair_code exchange with
//     an invitation code that the Hub made: the Hub claims the code before
//     it sends anything (a refusal or busy is then the only frame) and
//     answers at once; a Worker that resumes with a record accepts only the
//     recorded root.
//   - cert.go (protocol 3.0, hub-identity-v2): the Hub hello carries the root
//     as hub_pub and the 153-byte certificate of its operational key as
//     hub_cert, in every mode. The Worker validates in this order and stops
//     at the first failure: shape, root (pin chain, invitation fingerprint,
//     or the root of a pair_resume, enrolment or registration resume record),
//     certificate under that candidate root, wall-clock window, serial scope
//     (verdict kept), then sig_hub with the operational key (and, in the
//     CPace modes, the CPace confirmation signed by the operational key).
//     sig_worker follows only when no verdict is pending.
//     Ratchet is the Worker's certificate memory; Expiry fixes the end of the
//     connection on both the wall and the monotonic clock.
//   - transcript.go: transcript_hash over the raw hello bytes as sent.
//   - kdf.go: HKDF-SHA256 key schedule, two directional keys.
//   - channel.go: the ChaCha20-Poly1305 record layer with an implicit 64-bit
//     counter nonce per direction. Channel implements net.Conn so yamux can
//     run on it. A replayed, reordered or modified record closes it.
//
// Story 4.2 adds, on top of Channel:
//
//   - ws.go: Dial (Worker) and Accept (Hub) for GET /api/v1/worker/connect
//     with subprotocol minion.v1 and binary messages, exposed as net.Conn
//     through coder/websocket NetConn. The WSS dial accepts any server
//     certificate (A-15): trust is the AD-6 handshake, never TLS.
//   - mux.go: Session, the yamux client (Worker) or server (Hub) over the
//     Channel, with ConnectWorker and AcceptWorker running dial, handshake
//     and session in one call.
//   - streams.go: the two-byte stream kind prefix op, ca (the call kind), ev
//     (A-7) and fx (data legs, files.v1), Stream with frame helpers (uint32
//     length, at most 1 MiB), and the reset of streams with an unknown kind,
//     a kind from the wrong side or fx without files.v1.
//   - fxconn.go: a data leg as net.Conn, its one-shot HTTP/1.1 server and
//     client transport; pacer.go: the bulk pacer of the data legs.
//   - keepalive.go: a ping every 30 s and a dead connection after
//     2 min without traffic, on an injectable Clock.
//   - backoff.go: reconnect delays growing to a 60 s cap with jitter, never
//     giving up.
//
// Owner: Stories 4.1 and 4.2.
package transport
