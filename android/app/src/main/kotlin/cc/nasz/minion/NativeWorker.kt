package cc.nasz.minion

import android.content.Context
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Process
import android.system.Os
import android.system.OsConstants
import org.json.JSONArray
import org.json.JSONObject
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.nio.charset.StandardCharsets.UTF_8
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

internal data class UsageRegistration(
    val workerId: String,
    val hubFingerprint: String,
    val owner: String,
    val accepted: Boolean,
    val required: Boolean,
    val enabled: Boolean,
)

internal class NativeWorker(private val context: Context) {
    private val root = context.noBackupFilesDir
    private val run = File(root, "r")
    private val home = File(root, "home")
    private val minionFiles = File(home, MINION_FILES)
    private val state = File(root, "state")
    private val terminfo = File(run, "terminfo")
    private val tmuxConfig = File(run, "tmux.conf")
    private val tmuxSocket = File(run, "tmux.sock")
    private val controlSocket = File(run, "minion/worker.sock")
    private val bridgeSocket = File(run, "minion/adb-bridge.sock")
    private val shellRc = File(run, "minion.shrc")
    private val nativeDir = File(context.applicationInfo.nativeLibraryDir)
    private val command = AtomicReference<java.lang.Process>()
    private val cancellation = AtomicLong()
    private var prepared = false

    // The last stderr bytes of the long-lived children (tmux, worker run), in memory only, for the exit evidence
    // of AND-08. Removed when the service reads them.
    private val tails = java.util.concurrent.ConcurrentHashMap<java.lang.Process, StderrTail>()

    fun startTmux(): java.lang.Process {
        prepare()
        return start("libtmux.so", listOf("-S", tmuxSocket.path, "-f", tmuxConfig.path, "-D"), keepStderr = true)
    }

    /** The redacted summary of a child's last stderr lines ("" for none); forgets the child. */
    fun stderrSummary(process: java.lang.Process?): String {
        if (process == null) return ""
        val tail = tails.remove(process) ?: return ""
        return ExitEvidence.stderrSummary(tail.text())
    }

    fun tmuxReady(): Boolean = tmuxSocket.exists() &&
        run("libtmux.so", listOf("-N", "-S", tmuxSocket.path, "show-options", "-gqv", "exit-empty"), timeout = 2).success

    // The folder of every file transfer on this device (files.v1, BRD 5.4).
    val minionFilesPath: String get() = minionFiles.path

    // With device control compiled in, every Worker start gets a fresh bridge socket and token. The token goes to
    // the Worker's stdin as one line (never into the environment); the socket path goes into its environment.
    fun startWorker(): java.lang.Process {
        prepare()
        prepareMinionFiles()
        // Device control lives in the Minion controller (D18): it gives a token for this start, the app relays the
        // Worker's bridge connections to it. AND-35: a bridge that could not start is reported as such.
        val bridge = startBridge()
        val token = bridge.first
        val extra = when {
            token != null -> mapOf(BRIDGE_ENVIRONMENT to bridgeSocket.path)
            bridge.second.isNotEmpty() -> mapOf(BRIDGE_ERROR_ENVIRONMENT to bridge.second)
            else -> emptyMap()
        }
        val process = try { start("libminion.so", listOf("worker", "run"), extra = extra, keepStderr = true) } catch (e: Exception) {
            stopBridge()
            throw e
        }
        // D13: a fresh local key per launch, only on stdin and in this process's memory; the Worker admits the
        // local install and files ops of the files browser (AND-02) only with it. The bridge line comes first.
        val key = ByteArray(32).also(java.security.SecureRandom()::nextBytes).joinToString("") { "%02x".format(it.toInt() and 0xff) }
        appLocalKey = key
        runCatching {
            process.outputStream.use {
                if (token != null) it.write("MINION_ADB_BRIDGE_TOKEN=$token\n".toByteArray(UTF_8))
                it.write("$APP_LOCAL_KEY_PREFIX$key\n".toByteArray(UTF_8))
            }
        }
        return process
    }

    @Volatile private var relay: BridgeRelay? = null

    /**
     * The controller's token for this Worker start and the relay of the bridge socket; (null, "") without a
     * controller that has device control, (null, code) when its bridge could not start. Never on the main thread.
     */
    private fun startBridge(): Pair<String?, String> {
        stopBridge()
        val client = ControllerClient.get(context)
        if (client.installed() != true) return null to ""
        // Gate B #21: the token belongs to this Worker start (it is on the Worker's stdin); after the controller restarted
        // or was replaced, the relay starts its bridge again with the same token on the next connection.
        val launchToken = ByteArray(32).also(java.security.SecureRandom()::nextBytes).joinToString("") { "%02x".format(it.toInt() and 0xff) }
        val (token, code) = client.bridgeStart(launchToken)
        if (token == null) return null to code
        return try {
            BridgeRelay(bridgeSocket) {
                BridgeRelay.connectOrRestart(connect = { client.bridgeConnect() }, restart = {
                    client.bridgeStart(token).first == token && run { ControllerRelay.get(context).resendShare(); true }
                })
            }.also { it.start(); relay = it }
            token to ""
        } catch (_: Exception) {
            client.bridgeStop()
            null to "bridge_start_failed"
        }
    }

    fun stopBridge() {
        relay?.stop()
        relay = null
        runCatching { if (ControllerClient.get(context).installed() == true) ControllerClient.get(context).bridgeStop() }
    }

    // The local file transfer switch as the Worker reads it at every request
    // (config.ResolveFileTransfer): the value saved in the config file, on when
    // none is saved. A file that cannot be read or holds another value is off
    // for the Worker; the app shows it as FileTransferStatus.UNREADABLE so the
    // screen names the cause (AND-22) instead of a plain Off.
    // The app removes every MINION_ variable, so no environment value applies.
    // AND-38: the Worker's remote_update as saved in its config file ("on" when none is saved, null when the file
    // cannot be read), to reconcile it with the app's update setting.
    fun remoteUpdate(): String? = runCatching {
        val file = File(state, CONFIG_FILE)
        if (!file.exists()) return@runCatching "on"
        check(file.length() <= 1 shl 20)
        val text = file.readText(UTF_8)
        if (text.isBlank()) return@runCatching "on"
        (JSONObject(text).opt("remote_update") as? String) ?: "on"
    }.getOrNull()

    fun fileTransferMode(): String = runCatching {
        val file = File(state, CONFIG_FILE)
        if (!file.exists()) return@runCatching FILE_TRANSFER_ON
        check(file.length() <= 1 shl 20)
        val text = file.readText(UTF_8)
        if (text.isBlank()) return@runCatching FILE_TRANSFER_ON
        when (val value = JSONObject(text).opt(FILE_TRANSFER_KEY)) {
            null -> FILE_TRANSFER_ON
            is String -> value.takeIf { it in FILE_TRANSFER_MODES } ?: FileTransferStatus.UNREADABLE
            else -> FileTransferStatus.UNREADABLE
        }
    }.getOrDefault(FileTransferStatus.UNREADABLE)

    fun provision(
        server: String?, code: String?, share: String, acceptUsage: Boolean, register: Boolean = false, hubKey: String? = null,
    ): Boolean {
        val (args, input) = provisioning(server, code, share, acceptUsage, register, hubKey)
        // A registration waits up to one minute for the Hub's first answer (worker_register.go, defaultFirstAnswer)
        // and then saves the settings.
        return run("libminion.so", args, input, timeout = if (register) 75L else 32L).success
    }

    fun workerCommand(vararg args: String): Boolean =
        run("libminion.so", listOf("worker") + args, timeout = 8).success

    // A Worker command that may wait longer than the default (the hard pause waits for the Hub link to close).
    fun workerCommandWithin(timeoutSeconds: Long, vararg args: String): Boolean =
        run("libminion.so", listOf("worker") + args, timeout = timeoutSeconds).success

    // A Worker command that prints one JSON object (--json); null when it failed.
    fun workerJson(vararg args: String): JSONObject? {
        val result = run("libminion.so", listOf("worker") + args, timeout = 8, capture = true)
        return if (result.success && result.output.isNotBlank()) runCatching { JSONObject(result.output) }.getOrNull() else null
    }

    fun report(): JSONObject? {
        val result = run("libminion.so", listOf("worker", "status", "--json"), timeout = 4, capture = true)
        return if (result.success && result.output.isNotBlank()) JSONObject(result.output) else null
    }

    // The self-update's offline re-authentication of the staged APK: a fresh
    // process of the installed libminion.so checks the Sigstore signature of
    // the staged checksums.txt for this tag and the APK's digest.
    fun verifyStagedApk(tag: String): JSONObject? {
        val result = run("libminion.so", listOf("worker", "apk-verify", "--tag", tag, "--json"), timeout = 60, capture = true)
        return if (result.success && result.output.isNotBlank()) runCatching { JSONObject(result.output) }.getOrNull() else null
    }

    fun usageRegistration(): UsageRegistration? {
        val result = run("libminion.so", listOf("worker", "config", "usage", "--json"), timeout = 4, capture = true)
        if (!result.success || result.output.isBlank()) return null
        val json = JSONObject(result.output)
        val workerId = json.optString("worker_id")
        val hubFingerprint = json.optString("hub_fingerprint")
        val owner = json.optString("owner")
        if (!json.optBoolean("enrolled") || workerId.isBlank() || hubFingerprint.isBlank() || owner.isBlank()) return null
        return UsageRegistration(workerId, hubFingerprint, owner, json.optBoolean("accepted"), json.optBoolean("required"),
            json.optBoolean("enabled", json.optBoolean("accepted")))
    }

    fun acceptUsage(registration: UsageRegistration): Boolean = workerCommand(
        "config", "usage", "--accept",
        "--expect-worker-id", registration.workerId,
        "--expect-hub-fingerprint", registration.hubFingerprint,
        "--expect-owner", registration.owner,
    )

    // Only the app UID can connect to this filesystem socket. Keep the private
    // fields in memory and verify the UID and state directory before use.
    // The live status of the running Worker: its registration (epic E2).
    fun liveStatus(): JSONObject? = runCatching {
        val frame = localCall(JSONObject().put("type", "op.request").put("op", "worker_status"))
        val result = frame.optJSONObject("result")
        if (frame.optString("type") != "op.result" || result?.optString("state_dir") != state.path) null else result
    }.getOrNull()

    // The person's choice of an identity provider for the registration that asks for one (worker_register_choose).
    fun chooseProvider(id: String): Boolean = runCatching {
        val frame = localCall(
            JSONObject().put("type", "op.request").put("op", "worker_register_choose")
                .put("args", JSONObject().put("provider_id", id))
        )
        frame.optString("type") == "op.result"
    }.getOrDefault(false)

    // AND-02: one folder of the Minion files folder, with the Worker's confined listing and relative paths
    // (worker_app_files_local). Throws with the Worker's message when it refuses.
    fun appFiles(dir: String, cursor: String): JSONObject =
        localResult(JSONObject().put("type", "op.request").put("op", "worker_app_files_local")
            .put("args", JSONObject().put("dir", dir).put("cursor", cursor).put("app_key", appLocalKey)), 5_000)

    // AND-02: the local Install gesture of the files browser: the ordinary install intake with the local source
    // (worker_app_install_local); the answer is the job (id, phase, reason). The Worker stages the APK before it
    // answers, so this waits longer.
    fun installLocal(path: String): JSONObject =
        localResult(JSONObject().put("type", "op.request").put("op", "worker_app_install_local")
            .put("args", JSONObject().put("path", path).put("intent", "install").put("app_key", appLocalKey)), 120_000)

    private fun localResult(request: JSONObject, timeoutMs: Int): JSONObject {
        val frame = localCall(request, timeoutMs)
        if (frame.optString("type") == "op.result") return frame.optJSONObject("result") ?: JSONObject()
        throw IllegalStateException(frame.optString("message").ifBlank { "the Worker refused (${frame.optString("code")})" })
    }

    private fun localCall(request: JSONObject, timeoutMs: Int = 750): JSONObject =
        LocalSocket().use { socket ->
            socket.soTimeout = timeoutMs
            socket.connect(LocalSocketAddress(controlSocket.path, LocalSocketAddress.Namespace.FILESYSTEM))
            check(socket.peerCredentials.uid == Process.myUid())
            val bytes = request.toString().toByteArray(UTF_8)
            DataOutputStream(socket.outputStream).apply {
                writeInt(bytes.size)
                write(bytes)
                flush()
            }
            val input = DataInputStream(socket.inputStream)
            val size = input.readInt()
            check(size in 1..(1 shl 20))
            val response = ByteArray(size)
            input.readFully(response)
            JSONObject(String(response, UTF_8))
        }

    fun cancelCommand() {
        cancellation.incrementAndGet()
        command.get()?.destroy()
    }

    private fun prepare() {
        if (prepared) return
        for (directory in listOf(root, run, home, state)) {
            check(directory.isDirectory || directory.mkdirs())
            Os.chmod(directory.path, 448) // 0700
        }
        check(controlSocket.path.toByteArray(UTF_8).size <= 100)
        copyAssets("terminfo", terminfo)
        copyAssets("tmux.conf", tmuxConfig)
        // Interactive shells of the panes get `minion` as an alias of the packaged binary (design 4.6). The
        // owner's own ~/.mkshrc still runs, because ENV replaces it.
        shellRc.writeText(
            "alias minion='\"\$MINION_BINARY\"'\n" +
                "[ -r \"\$HOME/.mkshrc\" ] && . \"\$HOME/.mkshrc\"\n", UTF_8,
        )
        prepared = true
    }

    // The app-private "Minion files" folder (mode 0700, no storage permission).
    // The Go Worker derives the same path from HOME (agent.AndroidConfine),
    // creates it as well and confines every transfer to it, so nothing else is
    // passed to it. A failure here never stops the Worker: it then reports file
    // transfer as unavailable. A name that is not a directory of the app UID,
    // such as a symlink a shell put there, is left alone for the Worker to refuse.
    private fun prepareMinionFiles() {
        runCatching {
            if (!minionFiles.exists()) Os.mkdir(minionFiles.path, 448) // 0700
            val stat = Os.lstat(minionFiles.path)
            if (OsConstants.S_ISDIR(stat.st_mode) && stat.st_uid == Os.getuid() && (stat.st_mode and 511) != 448) {
                Os.chmod(minionFiles.path, 448)
            }
        }
    }

    private fun copyAssets(path: String, dest: File) {
        val contents = context.assets.list(path).orEmpty()
        if (contents.isNotEmpty()) {
            check(dest.isDirectory || dest.mkdirs())
            for (entry in contents) copyAssets("$path/$entry", File(dest, entry))
        } else {
            val temp = File.createTempFile("asset", ".tmp", dest.parentFile)
            try {
                context.assets.open(path).use { input -> temp.outputStream().use { input.copyTo(it) } }
                check(temp.renameTo(dest))
            } finally {
                temp.delete()
            }
        }
    }

    private fun start(
        binary: String, args: List<String>, stdout: File? = null, extra: Map<String, String> = emptyMap(),
        keepStderr: Boolean = false,
    ): java.lang.Process {
        prepare()
        val executable = File(nativeDir, binary)
        val launcher = File(nativeDir, "libminion-launch.so")
        val nullFile = File("/dev/null")
        val builder = ProcessBuilder(listOf(launcher.path, Process.myPid().toString(), executable.path) + args)
            .directory(home)
            .redirectOutput(stdout ?: nullFile)
        if (keepStderr) builder.redirectError(ProcessBuilder.Redirect.PIPE) else builder.redirectError(nullFile)
        builder.environment().apply {
            keys.removeAll { it.startsWith("MINION_") || it.startsWith("XDG_") || it.startsWith("LC_") }
            remove("TMUX")
            remove("TMUX_PANE")
            put("HOME", home.path)
            put("TMPDIR", run.path)
            put("TMUX_TMPDIR", run.path)
            put("XDG_RUNTIME_DIR", run.path)
            put("TERMINFO", terminfo.path)
            put("TERM", "xterm-256color")
            put("LANG", "C.UTF-8")
            put("SHELL", "/system/bin/sh")
            put("PATH", "/system/bin:/system/xbin:/sbin:/debug_ramdisk:/su/bin:/data/adb/ksu/bin:/vendor/bin")
            put("MINION_STATE_DIR", state.path)
            put("MINION_MANAGED_HOST", "android")
            put("MINION_TMUX_BINARY", File(nativeDir, "libtmux.so").path)
            put("MINION_TMUX_SOCKET", tmuxSocket.path)
            put("MINION_TMUX_CONFIG", tmuxConfig.path)
            // nativeLibraryDir changes on every APK update: refreshed on every start, inherited by the panes.
            put("MINION_BINARY", File(nativeDir, "libminion.so").path)
            put("ENV", shellRc.path)
            putAll(extra)
            // Read on every start, so it survives Worker, app and device restarts.
            HubDialOverride.saved(context).takeIf { it.isNotBlank() }?.let { put(HubDialOverride.ENVIRONMENT, it) }
        }
        val process = builder.start()
        if (keepStderr) drainStderr(process, binary)
        return process
    }

    // Reads a child's stderr until it ends, keeping only the last bytes in memory (a full pipe would block it).
    private fun drainStderr(process: java.lang.Process, name: String) {
        val tail = StderrTail()
        tails[process] = tail
        Thread({
            runCatching {
                process.errorStream.use { input ->
                    val buffer = ByteArray(4096)
                    while (true) {
                        val n = input.read(buffer)
                        if (n < 0) break
                        tail.append(buffer, n)
                    }
                }
            }
        }, "stderr-$name").apply { isDaemon = true }.start()
    }

    private data class Result(val success: Boolean, val output: String = "")

    private fun run(
        binary: String,
        args: List<String>,
        token: String? = null,
        timeout: Long,
        capture: Boolean = false,
    ): Result {
        prepare()
        val generation = cancellation.get()
        val stdout = if (capture) File.createTempFile("status", ".json", run) else null
        try {
            val process = start(binary, args, stdout)
            command.set(process)
            try {
                if (cancellation.get() != generation) return Result(false)
                process.outputStream.use { output ->
                    if (token != null) output.write((token + "\n").toByteArray(UTF_8))
                }
                if (!process.waitFor(timeout, TimeUnit.SECONDS) || process.exitValue() != 0) return Result(false)
                if (stdout != null && stdout.length() <= 256 * 1024) return Result(true, stdout.readText(UTF_8))
                return Result(true)
            } finally {
                command.compareAndSet(process, null)
                reap(process)
            }
        } finally {
            stdout?.delete()
        }
    }

    companion object {
        /** The stdin line prefix of the local key (agent.AppLocalKeyPrefix). */
        private const val APP_LOCAL_KEY_PREFIX = "MINION_APP_LOCAL_KEY="

        /** The local key of the Worker this process started last ("" none): memory only, never on disk. */
        @Volatile private var appLocalKey = ""
        const val BRIDGE_ENVIRONMENT = "MINION_ADB_BRIDGE_SOCKET"
        const val BRIDGE_ERROR_ENVIRONMENT = "MINION_ADB_BRIDGE_ERROR"
        const val MINION_FILES = "Minion files"
        const val FILE_TRANSFER_KEY = "file_transfer"
        const val FILE_TRANSFER_ON = "on"
        const val FILE_TRANSFER_OFF = "off"
        const val FILE_TRANSFER_SEND_ONLY = "send_only"
        const val FILE_TRANSFER_RECEIVE_ONLY = "receive_only"
        private const val CONFIG_FILE = "config.json"
        private val FILE_TRANSFER_MODES = setOf(
            FILE_TRANSFER_ON, FILE_TRANSFER_SEND_ONLY, FILE_TRANSFER_RECEIVE_ONLY, FILE_TRANSFER_OFF,
        )

        // The arguments and the stdin line of "worker up --configure-only" for a setup from the app. An invitation
        // code (--server URL --code -) goes to the embedded Worker on stdin, never into the argument list. A registration (epic E2) is --server URL --register: without a terminal the command
        // hands the request over after the Hub's first answer, and the Worker the app starts continues it. hubKey is
        // the Hub's key (six words or 52 characters, hub_fingerprint), optional, for a Hub address with an invitation
        // code or a registration: one --hub-fingerprint=<key> argument.
        fun provisioning(
            server: String?, code: String?, share: String, acceptUsage: Boolean, register: Boolean = false,
            hubKey: String? = null,
        ): Pair<List<String>, String?> {
            require(!register || server != null && code == null) { "a registration takes the Hub address only" }
            val args = mutableListOf("worker", "up", "--configure-only", "--non-interactive-share", share)
            if (acceptUsage) args.add("--accept-usage")
            if (server != null) args.addAll(listOf("--server", server))
            if (code != null) args.addAll(listOf("--code", "-"))
            if (register) args.add("--register")
            val key = hubKey?.trim().orEmpty()
            if (key.isNotEmpty() && server != null) args.add("--hub-fingerprint=$key")
            return args to code
        }

        // Whether "worker up --configure-only" set the Worker up. An invitation code enrols at once (paired). The
        // code of a pre-registration (epic E2, while the embedded Worker registers) completes unpaired: its request
        // waits for approval, and the Worker continues it when it runs. A registration completes with the Hub
        // saved; the Worker continues it from its resume record.
        fun provisioned(code: String?, completed: Boolean, configured: Boolean, paired: Boolean, registers: Boolean): Boolean =
            when {
                code != null -> configured && (paired || registers && completed)
                else -> completed && configured
            }

        // The registration in the live status (agent.RegistrationView), or null when the Worker reports none.
        fun registration(json: JSONObject?): Registration? {
            if (json == null) return null
            val state = json.optString("state")
            if (state.isBlank()) return null
            val providers = json.optJSONArray("providers")?.let { list ->
                (0 until list.length()).mapNotNull { i ->
                    list.optJSONObject(i)?.let { Registration.Provider(it.optString("id"), it.optString("name")) }
                        ?.takeIf { it.id.isNotBlank() }
                }
            }.orEmpty()
            return Registration(
                state = state, providers = providers, method = json.optString("method"), address = json.optString("address"),
                addressComplete = json.optString("address_complete"), signInCode = json.optString("signin_code"),
                signInExpiresAt = json.optString("signin_expires_at"), qr = modules(json.optJSONArray("qr")),
                account = json.optString("account"), confirmationCode = json.optString("confirmation_code"),
                approveUrl = json.optString("approve_url"), refused = json.optString("refused"), error = json.optString("error"),
                providerName = json.optString("provider_name"), requestExpiresAt = json.optString("request_expires_at"),
            )
        }

        // The QR matrix: square, rows of booleans; anything else is no QR code.
        private fun modules(rows: JSONArray?): List<List<Boolean>> {
            if (rows == null || rows.length() !in 21..177) return emptyList()
            val matrix = (0 until rows.length()).map { y ->
                val row = rows.optJSONArray(y) ?: return emptyList()
                if (row.length() != rows.length()) return emptyList()
                (0 until row.length()).map { x -> row.optBoolean(x) }
            }
            return matrix
        }

        fun reap(process: java.lang.Process?) {
            if (process == null) return
            if (process.isAlive) process.destroy()
            if (!process.waitFor(3, TimeUnit.SECONDS)) {
                process.destroyForcibly()
                check(process.waitFor(3, TimeUnit.SECONDS)) { "A supervised child did not exit" }
            }
        }
    }
}
