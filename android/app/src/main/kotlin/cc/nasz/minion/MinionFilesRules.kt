package cc.nasz.minion

import java.io.File
import java.util.Locale

// The pure rules of the in-app Minion files browser (AND-02), free of Android
// types so the JVM unit tests cover them.

/** One row of a listed folder: a subfolder or an APK file, by its path relative to the Minion files folder. */
internal data class FileRow(val path: String, val size: Long, val folder: Boolean) {
    val name: String get() = path.substringAfterLast('/')
}

/** What a row of an APK offers. */
internal enum class RowAction {
    /** Another app: Install (the ordinary intake, local source) and Export to Downloads. */
    INSTALL,
    /** Minion itself: only the signed Update installs it; Export stays available. */
    SIGNED_UPDATE,
}

internal object MinionFilesRules {
    /** Where an export lands, relative to the shared storage root (MediaStore RELATIVE_PATH). */
    const val EXPORT_DIR = "Download/Minion"
    const val APK_MIME = "application/vnd.android.package-archive"

    /**
     * A path relative to the Minion files folder as the Worker's listing gives
     * it: no leading slash, no backslash, no empty, "." or ".." part, bounded.
     * The browser opens nothing else.
     */
    fun validRel(path: String, folder: Boolean = false): Boolean {
        if (path.isEmpty()) return folder
        if (path.length > 1024 || path.startsWith("/") || path.contains('\\') || path.contains('\u0000')) return false
        return path.split('/').none { it.isEmpty() || it == "." || it == ".." }
    }

    /** The folder above [dir] ("" is the top). */
    fun parent(dir: String): String = if (!dir.contains('/')) "" else dir.substringBeforeLast('/')

    /**
     * The file of [rel] inside [root], only when it stays inside once links
     * are resolved; null otherwise.
     */
    fun confined(root: File, rel: String): File? {
        if (!validRel(rel)) return null
        val base = runCatching { root.canonicalFile }.getOrNull() ?: return null
        val file = runCatching { File(base, rel).canonicalFile }.getOrNull() ?: return null
        return if (file.path.startsWith(base.path + File.separator)) file else null
    }

    /** Minion's own APK goes to the signed Update, never to the ordinary installer. */
    fun action(packageName: String?, own: String): RowAction = if (packageName == own) RowAction.SIGNED_UPDATE else RowAction.INSTALL

    /** The display name of an export: the file's own name, without separators or control characters. */
    fun exportName(rel: String): String {
        val base = rel.substringAfterLast('/').filter { it >= ' ' && it != '/' && it != '\\' }.trim()
        return base.ifEmpty { "minion-file.apk" }
    }

    /** The resulting location line shown after an export ("Download/Minion/name.apk"). */
    fun exportLocation(displayName: String, relativePath: String?): String {
        val dir = (relativePath ?: "$EXPORT_DIR/").trimEnd('/')
        return "$dir/$displayName"
    }

    /** One line about the result of a local Install (the job the Worker answered with). */
    fun installLine(label: String, phase: String, reason: String, id: String): String {
        val state = when (phase) {
            "queued" -> "queued"
            "checking", "installing" -> "installing"
            "waiting_for_android" -> "Android asks to confirm it on this device"
            "installed" -> "installed"
            "already_installed" -> "already installed"
            "" -> "started"
            else -> phase.replace('_', ' ')
        }
        val detail = if (reason.isBlank() || phase == "waiting_for_android") "" else ": $reason"
        return "$label: $state$detail" + if (id.isBlank()) "" else " (job $id)"
    }

    /** A size for people. */
    fun size(bytes: Long): String = when {
        bytes >= 1L shl 20 -> String.format(Locale.ROOT, "%.1f MB", bytes / 1048576.0)
        bytes >= 1L shl 10 -> String.format(Locale.ROOT, "%.0f KB", bytes / 1024.0)
        else -> "$bytes bytes"
    }

    /**
     * The passive line about Minion's signed candidate (D14): the version and
     * state of the update the Worker staged, or that none is staged and how
     * one comes (the Hub's Update); never an install of a copied file.
     */
    fun signedCandidateLine(present: Boolean, version: String, state: String, reason: String, actionable: Boolean): String {
        if (!present || state.isEmpty()) {
            return "No signed Minion update is staged; the Hub's Update (or Automatic from the Hub) stages and installs one."
        }
        val v = version.ifBlank { "update" }
        val what = when (state) {
            ApkUpdater.WAITING_APPROVAL -> if (actionable) "staged and waits for your Install update" else "staged"
            ApkUpdater.READY -> "staged, waits until no session is busy"
            ApkUpdater.WAITING_THROTTLE -> "staged, waits for Android's 60 s gap between silent updates"
            ApkUpdater.INSTALLING -> "installing"
            ApkUpdater.NEEDS_CONFIRMATION -> "waits for Android's confirmation"
            ApkUpdater.INSTALLED -> "installed"
            else -> state.replace('_', ' ')
        }
        return "Signed Minion $v: $what" + if (reason.isBlank()) "." else " ($reason)."
    }

    /** Whether a button that showed candidate [shown] may act now: the same request, still actionable (Gate A #19). */
    fun boundCandidate(shown: String, current: String, actionable: Boolean): Boolean =
        shown.isNotEmpty() && shown == current && actionable
}
