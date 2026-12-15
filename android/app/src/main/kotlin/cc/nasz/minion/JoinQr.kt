package cc.nasz.minion

import java.net.URI

// The QR code of an invitation (the Hub's Add worker and Show code answers): "<Hub address>/join#code=<code>", for
// example https://hub.example:8443/join#code=MN-7K3Q-9FXT. The code is in the fragment, so a browser that opens the
// address never sends it. The scan screen reads only this form; anything else is "not a Minion invitation".
internal object JoinQr {
    // The most characters the app reads from a QR code; the Hub draws none longer than 512 bytes.
    const val MAX_LENGTH = 1024
    private const val SUFFIX = "/join"
    private const val CODE_KEY = "code="
    private val schemes = setOf("https", "http", "wss", "ws")

    // What a QR code names: the Hub address as the join dialog takes it, and the code in its display form.
    data class Invitation(val server: String, val code: String)

    // The invitation of a QR code's text, or null when the text is not one. It accepts only ASCII, a lowercase
    // scheme (https, http, wss, ws), a host, no user name, no query, a path that ends in /join and the fragment
    // code=<code>, where the code is what InvitationCode.parse accepts.
    fun parse(text: String): Invitation? {
        if (text.isEmpty() || text.length > MAX_LENGTH || text.any { it.code <= 32 || it.code > 126 }) return null
        val hash = text.indexOf('#')
        if (hash < 0 || text.indexOf('?') >= 0) return null
        val address = text.substring(0, hash)
        val fragment = text.substring(hash + 1)
        if (!fragment.startsWith(CODE_KEY)) return null
        val code = InvitationCode.parse(fragment.substring(CODE_KEY.length)) ?: return null
        if (!address.endsWith(SUFFIX)) return null
        val server = address.substring(0, address.length - SUFFIX.length)
        if (!validServer(server)) return null
        return Invitation(server, code)
    }

    // The same check as the join dialog's Hub URL, with the scheme written in lowercase as the Worker requires.
    fun validServer(value: String): Boolean = runCatching {
        val uri = URI(value)
        val scheme = uri.scheme ?: return false
        scheme in schemes && value.startsWith("$scheme://") && !uri.host.isNullOrEmpty() &&
            uri.userInfo == null && uri.rawQuery == null && uri.rawFragment == null
    }.getOrDefault(false)
}
