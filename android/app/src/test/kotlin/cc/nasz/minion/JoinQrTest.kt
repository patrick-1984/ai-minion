package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class JoinQrTest {
    @Test
    fun theHubsQrCodeGivesTheAddressAndTheCode() {
        assertEquals(JoinQr.Invitation("https://hub.example.com:8443", "MN-7K3Q-9FXT"),
            JoinQr.parse("https://hub.example.com:8443/join#code=MN-7K3Q-9FXT"))
        // A code for several machines, a Hub below a path, plain http and the WebSocket schemes.
        assertEquals(JoinQr.Invitation("https://hub.example", "MN-7K3Q-9FXT-AB12"),
            JoinQr.parse("https://hub.example/join#code=MN-7K3Q-9FXT-AB12"))
        assertEquals(JoinQr.Invitation("https://example.com/minion", "MN-7K3Q-9FXT"),
            JoinQr.parse("https://example.com/minion/join#code=MN-7K3Q-9FXT"))
        assertEquals(JoinQr.Invitation("http://192.0.2.10:8080", "MN-7K3Q-9FXT"),
            JoinQr.parse("http://192.0.2.10:8080/join#code=MN-7K3Q-9FXT"))
        assertEquals(JoinQr.Invitation("wss://hub.example", "MN-7K3Q-9FXT"), JoinQr.parse("wss://hub.example/join#code=MN-7K3Q-9FXT"))
        assertEquals(JoinQr.Invitation("http://[2001:db8::1]:8443", "MN-7K3Q-9FXT"),
            JoinQr.parse("http://[2001:db8::1]:8443/join#code=MN-7K3Q-9FXT"))
        // The code is read as the dialog reads it.
        assertEquals("MN-7K3Q-9FXT", JoinQr.parse("https://hub.example/join#code=mn-7k3q-9fxt")?.code)
    }

    @Test
    fun anythingElseIsNotAnInvitation() {
        for (text in listOf(
            "", "MN-7K3Q-9FXT", "https://hub.example", "https://hub.example/join", "https://hub.example/join#",
            "https://hub.example/join#MN-7K3Q-9FXT", // no code=
            "https://hub.example/join#code=", "https://hub.example/join#code=MN-7K3Q", // no code, half a code
            "https://hub.example/join#code=MN-7K3Q-9FXT&x=1", // more than the code
            "https://hub.example/register#code=MN-7K3Q-9FXT", "https://hub.example/joins#code=MN-7K3Q-9FXT",
            "https://hub.example/join?x=1#code=MN-7K3Q-9FXT", // a query
            "https://user@hub.example/join#code=MN-7K3Q-9FXT", // a user name
            "HTTPS://hub.example/join#code=MN-7K3Q-9FXT", // the Worker wants the scheme in lowercase
            "ftp://hub.example/join#code=MN-7K3Q-9FXT", "file:///join#code=MN-7K3Q-9FXT", "https:///join#code=MN-7K3Q-9FXT",
            "/join#code=MN-7K3Q-9FXT", "minion:join#code=MN-7K3Q-9FXT",
            "https://hub.example/join #code=MN-7K3Q-9FXT", "https://hüb.example/join#code=MN-7K3Q-9FXT",
            "https://hub.example/join#code=MN-7K3Q-9FXT\n",
            "https://" + "a".repeat(JoinQr.MAX_LENGTH) + ".example/join#code=MN-7K3Q-9FXT",
        )) assertNull(text, JoinQr.parse(text))
    }
}
