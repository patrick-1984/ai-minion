// Package claude is the session host of the Worker of one Claude desktop app
// installation (managed_host claude): a host without terminals whose
// sessions are the app's connections.
//
// The Claude desktop app starts the local server of the Minion app plugin ("minion
// mcp" in the mode claude) once per surface that uses it. Every such process
// attaches to the one Worker of the installation over its control socket with
// a random token, and the Worker lists the attachment as a session named
// app-<4 hex> with one pane of kind agent:claude, busy during a tool call and
// stable otherwise. A session ends when its process detaches. The token never
// leaves the Worker; it maps a local request to its session (the calling
// session of a call the Worker forwards to the Hub).
//
// The host has no screen and writes nothing: Snapshot and Capture return a
// short status card that the host writes itself (the session, its state, since
// when it is attached, its last tool call; nothing of a conversation, which
// the Worker never sees); PasteText, SendKeys, CreateSession and SetOption
// refuse, and the Worker announces none of the operations that would need
// them. Kind and state come from the host itself (term.StateReporter).
//
// Owner: Story A136 (Claude desktop app and Duet, DESIGN-v3 M3).
package claude
