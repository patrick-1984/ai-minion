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
}
