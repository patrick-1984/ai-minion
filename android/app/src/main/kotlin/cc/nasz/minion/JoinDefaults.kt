package cc.nasz.minion

// The defaults of every join (scan, typed invitation code, sign-in): usage monitoring accepted and all sessions shared,
// with one passive line instead of ticks (AGENTS.md, UX directive). Security comes from the Hub-side approval of the
// device (its six key words), not from boxes on the phone. Sharing changes later on the main screen.
internal object JoinDefaults {
    const val SHARE = "all"
    const val ACCEPT_USAGE = true
    const val NOTICE =
        "This device reports usage and shares its sessions with your Hub; change sharing later on the main screen."
}
