package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

@RunWith(RobolectricTestRunner.class)
public class RelayScreenTest {
    @Test public void oldNetworkPreferenceCannotReopenLegacySettingsOrPublishAPrivateServer() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_NETWORK_MODE, Prefs.MODE_TAILNET).commit();
        DroidPodApplication.initializePreferences(TestApp.prefs());
        assertEquals(Prefs.MODE_RELAY, Prefs.networkMode(TestApp.app()));
        assertTrue(Prefs.isPaused(TestApp.app()));
        Screen s = Screen.launch(new Transcript()).tap("Settings");
        assertFalse(s.canTap("Public Funnel"));
        assertFalse(s.canTap("Tailnet Only"));
    }

    @Test
    public void defaultRelaySettingsAndAddress() {
        TestApp.reset();
        TestApp.prefs().edit().remove(Prefs.KEY_LEGACY_NETWORK).commit();
        assertEquals(Prefs.MODE_RELAY, Prefs.networkMode(TestApp.app()));
        assertEquals("relay.sp.log8.kr:443", Prefs.relayAddress(TestApp.app()));
        Screen s = Screen.launch(new Transcript()).tap("Settings");
        assertFalse(s.canTap("Public Funnel"));
        assertFalse(s.canTap("Tailnet Only"));
        assertFalse(s.canTap("Reset"));
        assertTrue(s.canTap("Save & Restart"));
        s.type(0, "https://invalid.example.com").tap("Save & Restart");
        assertEquals("relay.sp.log8.kr:443", Prefs.relayAddress(TestApp.app()));
        s.type(0, "relay.example.net:8443").tap("Save & Restart");
        assertEquals("relay.example.net:8443", Prefs.relayAddress(TestApp.app()));
    }
}
