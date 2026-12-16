package cc.nasz.minion

/**
 * The one recovery predicate of joining (D7, AND-30), shared by the main screen, the scanner and the service: whether
 * a join (Scan QR code, invitation code, sign-in) is offered and accepted now, and whether it first replaces an
 * ended registration. An established enrollment and a registration that still waits are never replaced; an unpaired
 * registration that ended (rejected, expired or stopped) is replaced by the next join with one submission.
 */
internal object JoinEligibility {
    enum class Join {
        /** No join now: busy, paired, or a registration that waits. */
        NONE,
        /** A first join: no Hub, or a saved Hub without enrollment or registration, with nothing running. */
        NEW,
        /** The join first clears the ended, unpaired registration (stops its Worker, resets the pairing). */
        REPLACE,
    }

    fun of(
        busy: Boolean, hubBlank: Boolean, reported: Boolean, wanted: Boolean, paired: Boolean,
        registration: Registration?, registrationSaved: Boolean,
    ): Join = when {
        busy || paired -> Join.NONE
        registration != null && registration.waiting -> Join.NONE
        registration != null -> Join.REPLACE
        registrationSaved -> Join.NONE
        hubBlank -> Join.NEW
        reported && !wanted -> Join.NEW
        else -> Join.NONE
    }
}
