package cc.nasz.minion

// The invitation code of epic E1: the Hub's Add worker page shows a code
// MN-XXXX-XXXX (MN-XXXX-XXXX-XXXX for several machines), and the app's join
// dialog takes it with the Hub address. The app hands it to the embedded
// Worker on stdin (worker up --code -); it is never in an argument list, the
// environment or the app's preferences.
internal object InvitationCode {
    // The build switch of epic E1, EnrollCodeEnabled in internal/proto/features.go, which the build reads: the app
    // offers the invitation code exactly when its embedded Worker takes one, and the join token until then.
    val enabled: Boolean get() = BuildConfig.ENROLL_CODE

    private const val CROCKFORD = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
    private const val PREFIX = "MN"

    // The display form of a code as typed, or null when it is not a code. It accepts what the embedded Worker
    // accepts (identity.ParsePairingCode): 8 or 12 Crockford base32 characters in any letter case, with optional
    // hyphens and spaces, an optional MN prefix, and the aliases O to 0 and I, L to 1. Only ASCII is read.
    fun parse(value: String): String? {
        if (value.any { it.code > 127 }) return null
        val chars = StringBuilder()
        for (c in value.uppercase()) {
            when (c) {
                '-', ' ' -> continue
                'O' -> chars.append('0')
                'I', 'L' -> chars.append('1')
                else -> chars.append(c)
            }
        }
        var norm = chars.toString()
        if ((norm.length == 10 || norm.length == 14) && norm.startsWith(PREFIX)) norm = norm.substring(PREFIX.length)
        if (norm.length != 8 && norm.length != 12) return null
        if (norm.any { it !in CROCKFORD }) return null
        return PREFIX + "-" + norm.chunked(4).joinToString("-")
    }
}
