package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FileTransferStatusTest {
    @Test
    fun everyDirectionIsShownWithItsLayer() {
        assertEquals("Send: on  Receive: on", FileTransferStatus.lines("", "").first())
        assertEquals("Send: on  Receive: on", FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_ON, "").first())
        val sendOnly = FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_SEND_ONLY, "")
        assertEquals("Send: on  Receive: off", sendOnly[0])
        assertTrue(sendOnly[1].contains("this device's setting"))
        val receiveOnly = FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_RECEIVE_ONLY, "")
        assertEquals("Send: off  Receive: on", receiveOnly[0])
        assertEquals("Send: off  Receive: off", FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_OFF, "")[0])
        assertTrue(FileTransferStatus.lines("", "").last().contains("Hub"))
    }

    @Test
    fun corruptSettingsAreNamedNotSilentlyOff() {
        val lines = FileTransferStatus.lines(FileTransferStatus.UNREADABLE, "")
        assertEquals("Send: off  Receive: off", lines[0])
        assertTrue(lines[1].contains("cannot be read"))
        assertEquals(-1, FileTransferStatus.choiceIndex(FileTransferStatus.UNREADABLE))
    }

    @Test
    fun unavailableDeviceSaysWhy() {
        val lines = FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_ON, "no safe path resolution")
        assertEquals("Send: off  Receive: off", lines[0])
        assertTrue(lines[1].contains("no safe path resolution"))
    }

    @Test
    fun choicesKeepExplicitRestrictions() {
        assertEquals(4, FileTransferStatus.CHOICES.size)
        assertEquals(0, FileTransferStatus.choiceIndex(""))
        assertEquals(1, FileTransferStatus.choiceIndex(NativeWorker.FILE_TRANSFER_SEND_ONLY))
        assertEquals(2, FileTransferStatus.choiceIndex(NativeWorker.FILE_TRANSFER_RECEIVE_ONLY))
        assertEquals(3, FileTransferStatus.choiceIndex(NativeWorker.FILE_TRANSFER_OFF))
        assertFalse(FileTransferStatus.send(NativeWorker.FILE_TRANSFER_RECEIVE_ONLY))
        assertFalse(FileTransferStatus.receive(FileTransferStatus.UNREADABLE))
    }

    // Gate finding 24: the effective direction is this device's setting and the Hub's side together, with the
    // restricting layer: Hub off, push only, pull only and administrators only.
    @Test
    fun theEffectiveDirectionIncludesTheHub() {
        val on = NativeWorker.FILE_TRANSFER_ON
        val hubOff = FileTransferStatus.lines(on, "", FileTransferStatus.HUB_OFF, FileTransferStatus.HUB_OFF)
        assertEquals("Send: off  Receive: off", hubOff[0])
        assertTrue(hubOff.contains("Send is off by the Hub's file transfer policy."))
        assertTrue(hubOff.contains("Receive is off by the Hub's file transfer policy."))
        // push only: files may arrive on this device, none leave.
        val pushOnly = FileTransferStatus.lines(on, "", FileTransferStatus.HUB_OFF, FileTransferStatus.HUB_ALLOWED)
        assertEquals("Send: off  Receive: on", pushOnly[0])
        // pull only: files may leave, none arrive.
        val pullOnly = FileTransferStatus.lines(on, "", FileTransferStatus.HUB_ALLOWED, FileTransferStatus.HUB_OFF)
        assertEquals("Send: on  Receive: off", pullOnly[0])
        val admins = FileTransferStatus.lines(on, "", FileTransferStatus.HUB_ADMINS_ONLY, FileTransferStatus.HUB_ADMINS_ONLY)
        assertEquals("Send: administrators only  Receive: administrators only", admins[0])
        assertTrue(admins.any { it.contains("Hub administrators only") })
        // The device's own refusal is named first and the Hub adds nothing for that direction.
        val local = FileTransferStatus.lines(NativeWorker.FILE_TRANSFER_SEND_ONLY, "", FileTransferStatus.HUB_ALLOWED, FileTransferStatus.HUB_OFF)
        assertEquals("Send: on  Receive: off", local[0])
        assertTrue(local.contains("Receive is off by this device's setting (send only)."))
        assertFalse(local.any { it.startsWith("Receive is off by the Hub") })
        // A Hub that states its side: no generic line.
        assertFalse(FileTransferStatus.lines(on, "", FileTransferStatus.HUB_ALLOWED, FileTransferStatus.HUB_ALLOWED).any { it.contains("can narrow") })
    }

    @Test
    fun hubPolicyFileCarriesTheHubSide() {
        val f = HubPolicy.parseFiles("""{"schema":1,"unattended":false,"files_send":"hub_off","files_receive":"allowed","updated_at":"x"}""")
        assertEquals(HubPolicy.Files("hub_off", "allowed"), f)
        assertEquals(HubPolicy.Files(), HubPolicy.parseFiles("""{"schema":1,"unattended":true}"""))
    }
}
