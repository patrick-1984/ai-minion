package cc.nasz.minion

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.ContentValues
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import android.system.Os
import android.system.OsConstants
import android.view.Gravity
import android.view.View
import android.view.WindowInsets
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import java.io.FileDescriptor
import java.io.FileInputStream
import java.io.InputStream
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * The in-app Minion files browser (AND-02). The Minion files folder is the
 * app's private folder (no file manager sees it), so this screen lists it with
 * the Worker's own confined listing and relative paths, and offers per APK:
 * Install (the ordinary install intake with the local source; Android's own
 * confirmation then comes through the shared pending-action handler) and
 * Export to Downloads (a copy in Download/Minion through MediaStore, pending
 * until it is complete, removed when it is not). Minion's own APK goes to the
 * signed Update. Not exported: reached only from the main screen.
 */
class MinionFilesActivity : Activity() {
    private val work = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private val cancelled = AtomicBoolean(false)
    private lateinit var native: NativeWorker
    private lateinit var list: LinearLayout
    private lateinit var title: TextView
    private lateinit var message: TextView
    private var dir = ""
    private var television = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        native = NativeWorker(this)
        television = resources.configuration.uiMode and Configuration.UI_MODE_TYPE_MASK == Configuration.UI_MODE_TYPE_TELEVISION
        dir = savedInstanceState?.getString(DIR)?.takeIf { MinionFilesRules.validRel(it, folder = true) }.orEmpty()
        setContentView(screen())
        load("")
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putString(DIR, dir)
    }

    override fun onResume() {
        super.onResume()
        // AND-05: this screen is resumed, so Android's confirmation of an install started here opens here, once.
        PendingActions.resumed(this, ::launchSystem, null)
    }

    override fun onPause() {
        PendingActions.paused()
        super.onPause()
    }

    override fun onDestroy() {
        // A running export stops and removes its incomplete copy.
        cancelled.set(true)
        work.shutdown()
        super.onDestroy()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (dir.isNotEmpty()) {
            dir = MinionFilesRules.parent(dir)
            load("")
        } else {
            @Suppress("DEPRECATION")
            super.onBackPressed()
        }
    }

    private fun launchSystem(confirm: Intent): Boolean {
        if (isFinishing || isDestroyed) return false
        return try {
            startActivity(confirm)
            true
        } catch (_: ActivityNotFoundException) {
            false
        } catch (_: SecurityException) {
            false
        }
    }

    private fun screen(): View {
        val scroll = ScrollView(this).apply { isFillViewport = true }
        val inset = if (television) 48 else 22
        scroll.setPadding(dp(inset), dp(28), dp(inset), dp(28))
        scroll.clipToPadding = false
        if (Build.VERSION.SDK_INT >= 30) {
            scroll.setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
                view.setPadding(dp(inset) + bars.left, dp(28) + bars.top, dp(inset) + bars.right, dp(28) + bars.bottom)
                insets
            }
        } else {
            scroll.fitsSystemWindows = true
        }
        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        val available = resources.configuration.screenWidthDp - inset * 2
        val width = if (available > 760) dp(760) else FrameLayout.LayoutParams.MATCH_PARENT
        scroll.addView(page, FrameLayout.LayoutParams(width, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        title = label("Minion files", if (television) 30f else 26f, Color.WHITE, true)
        page.addView(title)
        page.addView(label("This folder is private to Minion; file managers do not see it. Export a copy to Downloads to " +
            "open it elsewhere.", 15f, ink), row(6))
        message = label("", 16f, mint)
        message.accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        page.addView(message, row(10))
        list = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        page.addView(list, row(10))
        return scroll
    }

    /** Lists [dir] from [cursor] ("" the first page; a later page is appended). */
    private fun load(cursor: String) {
        val folder = dir
        if (cursor.isEmpty()) {
            list.removeAllViews()
            title.text = if (folder.isEmpty()) "Minion files" else "Minion files / $folder"
            if (folder.isNotEmpty()) list.addView(button("Up") { dir = MinionFilesRules.parent(folder); load("") }, row(6))
        }
        runInBackground {
            val result = runCatching { native.appFiles(folder, cursor) }
            main.post {
                if (isFinishing || isDestroyed || folder != dir) return@post
                result.fold({ show(it, folder) }, { showMessage("The folder cannot be listed: ${it.message ?: "the Worker does not answer"}") })
            }
        }
    }

    private fun show(json: org.json.JSONObject, folder: String) {
        when (json.optString("files_state")) {
            "unavailable" -> {
                showMessage(json.optString("files_reason").ifBlank { "The folder cannot be read." })
                return
            }
            "empty" -> if (list.childCount <= 1) list.addView(label("No APK files and no folders here.", 16f, ink), row(8))
        }
        val dirs = json.optJSONArray("dirs")
        for (i in 0 until (dirs?.length() ?: 0)) {
            val path = dirs!!.optString(i)
            if (!MinionFilesRules.validRel(path)) continue
            val entry = FileRow(path, 0, true)
            list.addView(button("Folder: ${entry.name}") { dir = path; load("") }, row(6))
        }
        val files = json.optJSONArray("files")
        for (i in 0 until (files?.length() ?: 0)) {
            val o = files!!.optJSONObject(i) ?: continue
            val entry = FileRow(o.optString("path"), o.optLong("size"), false)
            if (!MinionFilesRules.validRel(entry.path)) continue
            list.addView(fileRow(entry), row(8))
        }
        val next = json.optString("next_cursor")
        if (next.isNotEmpty()) {
            lateinit var more: Button
            more = button("More") { list.removeView(more); load(next) }
            list.addView(more, row(8))
        }
        if (folder.isEmpty() && json.optString("files_state") == "ok") showMessage("")
    }

    private fun fileRow(file: FileRow): View {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = surface("#20272D", "#3A484D")
            setPadding(dp(14), dp(10), dp(14), dp(12))
        }
        box.addView(label(file.name, 17f, Color.WHITE, true))
        val info = label("${file.path} · ${MinionFilesRules.size(file.size)}", 14f, ink)
        box.addView(info, row(2))
        val actions = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        box.addView(actions, row(6))
        // Minion's own APK goes to the signed Update (AND-02); read from the confined file once.
        runInBackground {
            val pkg = packageOf(file.path)
            main.post {
                if (isFinishing || isDestroyed) return@post
                when (MinionFilesRules.action(pkg, packageName)) {
                    RowAction.INSTALL -> actions.addView(button("Install") { install(file) })
                    RowAction.SIGNED_UPDATE -> {
                        val v = ApkUpdater.get(this).view
                        info.text = "${file.path} · ${MinionFilesRules.size(file.size)}\nThis is Minion: this copy is never installed. " +
                            MinionFilesRules.signedCandidateLine(v.requestPresent, v.version, v.state, v.reason, v.offer)
                        // Only an actionable signed candidate gets a button, named after it.
                        if (v.offer && v.requestKey.isNotEmpty()) {
                            val shown = v.requestKey
                            actions.addView(button("Install signed update ${v.version}".trim()) { signedUpdate(shown) })
                        }
                    }
                }
                actions.addView(button("Export to Downloads") { export(file) }, row(6))
            }
        }
        return box
    }

    private fun install(file: FileRow) {
        showMessage("Installing ${file.name}…")
        runInBackground {
            val result = runCatching { native.installLocal(file.path) }
            main.post {
                if (isFinishing || isDestroyed) return@post
                result.fold({
                    showMessage(MinionFilesRules.installLine(file.name, it.optString("phase"),
                        it.optString("reason"), it.optString("job_id")))
                }, { showMessage("${file.name} was not installed: ${it.message ?: "the Worker does not answer"}") })
            }
        }
    }

    // AND-02 (D14): Minion itself only through the signed Update. The copied file is never installed; the row shows
    // the signed candidate the Worker staged and its state, and its action is bound to that one request.
    // Gate A #19: the button acts only on the candidate it showed; a changed request refreshes the list instead.
    private fun signedUpdate(shown: String) {
        val v = ApkUpdater.get(this).view
        if (!MinionFilesRules.boundCandidate(shown, v.requestKey, v.offer)) {
            showMessage("The staged Minion update changed; the list now shows the current one.")
            load("")
            return
        }
        showMessage(MinionFilesRules.signedCandidateLine(v.requestPresent, v.version, v.state, v.reason, v.offer))
        ApkUpdater.get(this).installNow(shown)
    }

    private fun export(file: FileRow) {
        showMessage("Exporting ${file.name}…")
        runInBackground {
            val result = runCatching { exportCopy(file) }
            main.post {
                if (isFinishing || isDestroyed) return@post
                result.fold({ showMessage("Exported a copy: $it") },
                    { showMessage("${file.name} was not exported: ${it.message ?: it.javaClass.simpleName}") })
            }
        }
    }

    /**
     * Copies [file] into Download/Minion through MediaStore (AND-02): pending
     * while it is written, published after the copy is closed and its SHA-256
     * matches the source, removed when anything fails or the screen closes.
     * Returns the resulting location.
     */
    private fun exportCopy(file: FileRow): String {
        val resolver = contentResolver
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, MinionFilesRules.exportName(file.path))
            put(MediaStore.Downloads.MIME_TYPE, MinionFilesRules.APK_MIME)
            put(MediaStore.Downloads.RELATIVE_PATH, MinionFilesRules.EXPORT_DIR)
            put(MediaStore.Downloads.IS_PENDING, 1)
        }
        val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: error("Android refused to create the copy")
        try {
            val source = openConfined(file.path)
            val digest = MessageDigest.getInstance("SHA-256")
            source.use { input ->
                (resolver.openOutputStream(uri, "w") ?: error("Android refused to open the copy")).use { out ->
                    val buffer = ByteArray(64 * 1024)
                    while (true) {
                        if (cancelled.get()) error("cancelled")
                        val n = input.read(buffer)
                        if (n < 0) break
                        digest.update(buffer, 0, n)
                        out.write(buffer, 0, n)
                    }
                }
            }
            // The copy must hold exactly the bytes read (same SHA-256) before it is published.
            val copied = MessageDigest.getInstance("SHA-256")
            (resolver.openInputStream(uri) ?: error("Android refused to read the copy back")).use { input ->
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    val n = input.read(buffer)
                    if (n < 0) break
                    copied.update(buffer, 0, n)
                }
            }
            if (!copied.digest().contentEquals(digest.digest())) error("the copy does not match the file")
            if (cancelled.get()) error("cancelled")
            resolver.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
        } catch (e: Exception) {
            // An incomplete row never stays.
            runCatching { resolver.delete(uri, null, null) }
            throw e
        }
        return location(uri, MinionFilesRules.exportName(file.path))
    }

    private fun location(uri: Uri, fallback: String): String = runCatching {
        contentResolver.query(uri, arrayOf(MediaStore.Downloads.DISPLAY_NAME, MediaStore.Downloads.RELATIVE_PATH), null, null, null)
            ?.use { c ->
                if (!c.moveToFirst()) null
                else MinionFilesRules.exportLocation(c.getString(0) ?: fallback, c.getString(1))
            }
    }.getOrNull() ?: MinionFilesRules.exportLocation(fallback, null)

    /** Opens [rel] inside the Minion files folder, never through a link out of it. */
    private fun openConfined(rel: String): InputStream {
        val file = MinionFilesRules.confined(java.io.File(native.minionFilesPath), rel) ?: error("the file is outside the Minion files folder")
        val fd: FileDescriptor = Os.open(file.path, OsConstants.O_RDONLY or OsConstants.O_NOFOLLOW or OsConstants.O_CLOEXEC, 0)
        return object : FileInputStream(fd) {
            override fun close() {
                super.close()
                runCatching { Os.close(fd) }
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun packageOf(rel: String): String? = runCatching {
        val file = MinionFilesRules.confined(java.io.File(native.minionFilesPath), rel) ?: return@runCatching null
        if (Build.VERSION.SDK_INT >= 33) packageManager.getPackageArchiveInfo(file.path, android.content.pm.PackageManager.PackageInfoFlags.of(0))?.packageName
        else packageManager.getPackageArchiveInfo(file.path, 0)?.packageName
    }.getOrNull()

    private fun runInBackground(task: () -> Unit) {
        runCatching { work.execute(task) }
    }

    private fun showMessage(text: String) {
        message.text = text
        message.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
        if (text.isNotEmpty() && television) Toast.makeText(this, text, Toast.LENGTH_SHORT).show()
    }

    private fun label(text: String, size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        this.text = text
        textSize = size
        setTextColor(color)
        setLineSpacing(dp(2).toFloat(), 1f)
        if (bold) setTypeface(typeface, Typeface.BOLD)
    }

    private fun button(text: String, action: () -> Unit) = Button(this).apply {
        id = View.generateViewId()
        this.text = text
        isAllCaps = false
        minHeight = dp(48)
        textSize = if (television) 18f else 16f
        gravity = Gravity.CENTER_VERTICAL or Gravity.START
        setPadding(dp(16), dp(8), dp(16), dp(8))
        setTextColor(Color.WHITE)
        background = StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(android.R.attr.state_pressed), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(), surface("#252F35", "#3B4B51"))
        }
        setOnClickListener { action() }
    }

    private fun surface(fill: String, stroke: String, line: Int = 1) = GradientDrawable().apply {
        setColor(Color.parseColor(fill))
        setStroke(dp(line), Color.parseColor(stroke))
        cornerRadius = dp(9).toFloat()
    }

    private fun dp(value: Int) = (value * resources.displayMetrics.density + 0.5f).toInt()
    private fun row(top: Int) = LinearLayout.LayoutParams(
        LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT,
    ).apply { topMargin = dp(top) }

    private val mint = Color.parseColor("#83E2BA")
    private val ink = Color.parseColor("#CFD8DA")

    private companion object {
        const val DIR = "dir"
    }
}
