// Device control: the bridge (Worker -> controller). The Minion app keeps the filesystem socket the Worker dials
// (0600, peer uid == app uid, BridgeRelay.kt in the app) and hands each connection over Binder as one end of a socket
// pair (ControllerService TX_BRIDGE_CONNECT); this server reads one operation from it, with the per-start token.
// The adb key, the pairing and the connection stay in the controller's UID (Codex verdict 5, D18): the raw channel
// is the separate, dedicated-only legacy path; managed package work goes through Hub-authorized typed operations.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.devicecontrol

import android.os.ParcelFileDescriptor
import org.json.JSONObject
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.IOException
import java.util.concurrent.Semaphore
import java.util.concurrent.atomic.AtomicBoolean

/** What the server asks of the device-control core. */
interface BridgeHandler {
    fun status(): JSONObject
    fun disable(reason: String)
    /** Runs shell/screencap/input; returns the exit code or throws [BridgeException]. */
    fun run(op: String, request: JSONObject, sink: OutputSink): Int
}

class BridgeServer(private val token: String, private val handler: BridgeHandler) {
    private val stopped = AtomicBoolean()
    private val slots = Semaphore(OpLimits.MAX_CONCURRENT)
    private val clients = java.util.concurrent.ConcurrentHashMap.newKeySet<ParcelFileDescriptor>()

    /** One new connection: the far end goes to the app, this end is served on its own thread; null once stopped. */
    fun connect(): ParcelFileDescriptor? {
        if (stopped.get()) return null
        val (mine, theirs) = ParcelFileDescriptor.createSocketPair().let { it[0] to it[1] }
        clients.add(mine)
        Thread({ serve(mine) }, "adb-bridge-client").apply { isDaemon = true }.start()
        return theirs
    }

    fun stop() {
        if (!stopped.compareAndSet(false, true)) return
        for (c in clients) runCatching { c.close() }
    }

    private fun serve(client: ParcelFileDescriptor) {
        try {
            ParcelFileDescriptor.AutoCloseInputStream(client).use { input ->
                val out = DataOutputStream(ParcelFileDescriptor.AutoCloseOutputStream(client.dup()))
                val inp = DataInputStream(input)
                out.use {
                    val (channel, payload) = try { BridgeFrames.read(inp, 256 * 1024) } catch (_: IOException) { return }
                    val request = runCatching { JSONObject(String(payload, Charsets.UTF_8)) }.getOrNull()
                    if (channel != BridgeFrames.CONTROL || request == null) return error(out, "bad_request", "expected one JSON request")
                    if (!BridgeToken.matches(token, request.optString("token", ""))) return error(out, "bad_token", "bridge token mismatch")
                    when (val op = request.optString("op")) {
                        "status" -> control(out, handler.status().put("type", "status"))
                        "disable" -> {
                            handler.disable(request.optString("reason", "worker"))
                            control(out, JSONObject().put("type", "ok"))
                        }
                        "shell", "screencap", "input" -> runOp(op, request, inp, out)
                        else -> error(out, "bad_request", "unknown op")
                    }
                }
            }
        } catch (_: Exception) {
            // The caller sees the closed socket; nothing about the request is logged.
        } finally {
            clients.remove(client)
        }
    }

    private fun runOp(op: String, request: JSONObject, inp: DataInputStream, out: DataOutputStream) {
        if (!slots.tryAcquire()) return error(out, "busy", "too many device-control operations at once")
        try {
            var started = false
            val sink = CancellableSink { channel, data ->
                if (!started) { control(out, JSONObject().put("type", "started")); started = true }
                BridgeFrames.writeData(out, channel, data)
            }
            // The Worker sends nothing after its request: end of input means it hung up (caller left, its timeout, a
            // disable). Close the adb stream at once, also while the command prints nothing.
            Thread({ runCatching { inp.read() }; sink.cancel() }, "adb-bridge-hangup").apply { isDaemon = true }.start()
            val code = try { handler.run(op, request, sink) } catch (e: BridgeException) {
                return error(out, e.code, e.message ?: e.code)
            } catch (_: Exception) {
                return error(out, "internal", "device control failed")
            }
            if (!started) control(out, JSONObject().put("type", "started"))
            control(out, JSONObject().put("type", "exit").put("code", code))
        } finally {
            slots.release()
        }
    }

    private fun control(out: DataOutputStream, json: JSONObject) =
        BridgeFrames.write(out, BridgeFrames.CONTROL, json.toString().toByteArray(Charsets.UTF_8))

    private fun error(out: DataOutputStream, code: String, message: String) {
        runCatching { control(out, JSONObject().put("type", "error").put("code", code).put("message", message)) }
    }
}

/** Sink whose adb stream is closed by [cancel]; a stream bound after the cancel is closed at once. */
internal class CancellableSink(private val forward: (Int, ByteArray) -> Unit) : OutputSink {
    private var stream: java.io.Closeable? = null
    private var cancelled = false

    override fun write(channel: Int, data: ByteArray) = forward(channel, data)

    override fun bind(stream: java.io.Closeable) {
        val closeNow = synchronized(this) { if (!cancelled) this.stream = stream; cancelled }
        if (closeNow) runCatching { stream.close() }
    }

    fun cancel() {
        val s = synchronized(this) { cancelled = true; stream.also { stream = null } }
        runCatching { s?.close() }
    }
}
