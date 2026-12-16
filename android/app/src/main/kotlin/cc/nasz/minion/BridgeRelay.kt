package cc.nasz.minion

import android.net.LocalServerSocket
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.ParcelFileDescriptor
import android.os.Process
import android.system.Os
import android.system.OsConstants
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.atomic.AtomicBoolean

/**
 * The Worker's device control bridge socket (the optional paired adb path, D18): a filesystem socket, 0600, peer uid
 * == the app's uid, as before; each connection is relayed byte for byte to the Minion controller over a socket-pair
 * end it hands over Binder (TX_BRIDGE_CONNECT). The adb key, the pairing, the token check and the connection are the
 * controller's; this relay holds no secret and decides nothing.
 */
internal class BridgeRelay(private val socketFile: File, private val connect: () -> ParcelFileDescriptor?) {
    companion object {
        /**
         * One connection (Gate B #21): when the controller has no bridge (it restarted or was replaced), start it again
         * with the launch token once, then connect.
         */
        fun <T> connectOrRestart(connect: () -> T?, restart: () -> Boolean): T? = connect() ?: if (restart()) connect() else null
    }

    private val stopped = AtomicBoolean()
    private val clients = java.util.concurrent.ConcurrentHashMap.newKeySet<java.io.Closeable>()
    private var bound: LocalSocket? = null
    private var server: LocalServerSocket? = null

    fun start() {
        val dir = socketFile.parentFile!!
        check(dir.isDirectory || dir.mkdirs())
        Os.chmod(dir.path, 448) // 0700
        socketFile.delete()
        check(socketFile.path.toByteArray(Charsets.UTF_8).size <= 100) { "bridge socket path too long" }
        val s = LocalSocket(LocalSocket.SOCKET_STREAM)
        s.bind(LocalSocketAddress(socketFile.path, LocalSocketAddress.Namespace.FILESYSTEM))
        Os.chmod(socketFile.path, 384) // 0600
        bound = s
        server = LocalServerSocket(s.fileDescriptor)
        Thread({ acceptLoop() }, "adb-bridge-relay").apply { isDaemon = true }.start()
    }

    fun stop() {
        if (!stopped.compareAndSet(false, true)) return
        runCatching { bound?.fileDescriptor?.let { Os.shutdown(it, OsConstants.SHUT_RDWR) } }
        runCatching { server?.close() }
        runCatching { bound?.close() }
        for (c in clients) runCatching { c.close() }
        socketFile.delete()
    }

    private fun acceptLoop() {
        while (!stopped.get()) {
            val client = try { server?.accept() ?: return } catch (_: IOException) { if (stopped.get()) return else continue }
            if (stopped.get()) { runCatching { client.close() }; return }
            Thread({ relay(client) }, "adb-bridge-relay-client").apply { isDaemon = true }.start()
        }
    }

    private fun relay(client: LocalSocket) {
        clients.add(client)
        try {
            if (client.peerCredentials.uid != Process.myUid()) return
            val far = connect() ?: return
            clients.add(far)
            val farIn = ParcelFileDescriptor.AutoCloseInputStream(far)
            val farOut = ParcelFileDescriptor.AutoCloseOutputStream(far.dup())
            val up = Thread({ pump(client.inputStream, farOut) { runCatching { farOut.close() } } }, "adb-bridge-relay-up")
                .apply { isDaemon = true; start() }
            pump(farIn, client.outputStream) {}
            runCatching { client.shutdownOutput() }
            up.join(1_000)
            runCatching { farIn.close() }
        } catch (_: Exception) {
            // The Worker sees the closed socket.
        } finally {
            runCatching { client.close() }
            clients.remove(client)
        }
    }

    private fun pump(from: InputStream, to: OutputStream, done: () -> Unit) {
        val buf = ByteArray(64 * 1024)
        try {
            while (true) {
                val n = from.read(buf)
                if (n < 0) break
                to.write(buf, 0, n)
                to.flush()
            }
        } catch (_: IOException) {
        } finally {
            done()
        }
    }
}
