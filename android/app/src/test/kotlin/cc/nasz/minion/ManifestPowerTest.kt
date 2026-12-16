package cc.nasz.minion

import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import javax.xml.parsers.DocumentBuilderFactory

// AND-07 and AND-28: the manifest declares the wake lock, the battery exemption request, and the receivers of the
// locked boot and of the bounded start retry (none of them exported).
class ManifestPowerTest {
    private val ns = "http://schemas.android.com/apk/res/android"

    private fun manifest() = DocumentBuilderFactory.newInstance().apply { isNamespaceAware = true }
        .newDocumentBuilder().parse(File("src/main/AndroidManifest.xml"))

    @Test
    fun declaresThePowerPermissions() {
        val doc = manifest()
        val nodes = doc.getElementsByTagName("uses-permission")
        val names = (0 until nodes.length).map { (nodes.item(it) as org.w3c.dom.Element).getAttributeNS(ns, "name") }.toSet()
        for (p in listOf("android.permission.WAKE_LOCK", "android.permission.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS")) {
            assertTrue("$p missing", p in names)
        }
    }

    @Test
    fun receiversAreNotExported() {
        val doc = manifest()
        val nodes = doc.getElementsByTagName("receiver")
        val receivers = (0 until nodes.length).map { nodes.item(it) as org.w3c.dom.Element }.associateBy { it.getAttributeNS(ns, "name") }
        for (name in listOf(".LockedBootReceiver", ".StartRetryReceiver")) {
            val r = receivers[name]
            assertTrue("$name missing", r != null)
            assertTrue("$name exported", r!!.getAttributeNS(ns, "exported") == "false")
        }
        assertTrue(receivers[".LockedBootReceiver"]!!.getAttributeNS(ns, "directBootAware") == "true")
    }
}
