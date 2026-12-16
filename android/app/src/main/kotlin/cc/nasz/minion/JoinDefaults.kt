package cc.nasz.minion

// The defaults of every join (scan, typed invitation code, sign-in): baseline usage reported and all sessions shared,
// with one passive line instead of ticks (AGENTS.md, UX directive). Security comes from the Hub side (the approval of
// the device with its key words, the invitation, the confirmation code of a sign-in), not from boxes on the phone.
// Sharing changes later on the main screen.
internal object JoinDefaults {
    const val SHARE = "all"
    // An approved welcome enables baseline usage. A join alone is not an explicit
    // request to install extra exporters into other tools' profiles.
    const val EXPLICIT_USAGE_ACCEPTANCE = false
    const val NOTICE =
        "This device reports usage and shares its sessions with your Hub; change sharing later on the main screen."
    // The part of "What is shared?" about sessions (the usage part is R.string.usage_enrollment_disclosure).
    const val SHARING =
        "Joining also shares this device's terminal sessions with the Hub: the people the Hub lets operate this Worker " +
            "(its owner, the administrators and the access they grant) can see and type into shared sessions, and " +
            "their content passes through the Hub. Choose \"Change sharing\" on the main screen, or Sharing on the Worker " +
            "page in the Hub, to stop sharing."
}
