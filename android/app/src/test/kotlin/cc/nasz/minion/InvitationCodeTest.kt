package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test

class InvitationCodeTest {
    @Test
    fun theDialogTakesBothFormsAsTheWorkerDoes() {
        assertEquals("MN-7K3Q-9FXT", InvitationCode.parse("MN-7K3Q-9FXT"))
        assertEquals("MN-7K3Q-9FXT-AB12", InvitationCode.parse("MN-7K3Q-9FXT-AB12"))
        // Any letter case, without the prefix or the hyphens, with spaces, and the aliases O, I and L.
        assertEquals("MN-7K3Q-9FXT", InvitationCode.parse("mn-7k3q-9fxt"))
        assertEquals("MN-7K3Q-9FXT", InvitationCode.parse("7K3Q9FXT"))
        assertEquals("MN-7K3Q-9FXT-AB12", InvitationCode.parse("7k3q 9fxt ab12"))
        assertEquals("MN-0113-0113", InvitationCode.parse("MN-OIL3-oil3"))
    }

    @Test
    fun theDialogRefusesWhatIsNotACode() {
        for (value in listOf(
            "", "MN-", "MN-7K3Q", "MN-7K3Q-9FX", "MN-7K3Q-9FXT-A", "MN-7K3Q-9FXT-AB12-CD34",
            "MN-7K3Q-9FXU", // U is not in the alphabet
            "MN-7K3Q-9FXÄ", // nor anything that is not ASCII
            "mnj1-eyJodWIiOiJodHRwczovL2h1Yi5leGFtcGxlIn0", // a join token
            "https://hub.example",
        )) assertNull(value, InvitationCode.parse(value))
    }

    @Test
    fun theCodeGoesToTheEmbeddedWorkerOnStdinOnly() {
        val (args, input) = NativeWorker.provisioning("https://hub.example", "MN-7K3Q-9FXT", "all", true)
        assertEquals(
            listOf("worker", "up", "--configure-only", "--non-interactive-share", "all", "--accept-usage",
                "--server", "https://hub.example", "--code", "-"),
            args,
        )
        assertEquals("MN-7K3Q-9FXT", input)
        assertFalse(args.any { "7K3Q" in it })
    }

    // Epic E6: the join token and the pairing code are retired; the app sets up a Worker with a Hub address and
    // an invitation code or a registration only, and never hands --join to the embedded Worker.
    @Test
    fun theJoinTokenIsRetired() {
        val (args, nothing) = NativeWorker.provisioning("https://hub.example", null, "all", true)
        assertEquals(
            listOf("worker", "up", "--configure-only", "--non-interactive-share", "all", "--accept-usage", "--server", "https://hub.example"),
            args,
        )
        assertNull(nothing)
        assertFalse(args.any { it.startsWith("--join") })
    }
}
