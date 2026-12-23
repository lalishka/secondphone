package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

@RunWith(RobolectricTestRunner.class)
public class RelayScreenTest {
    @Test public void aPhoneFromBeforeTheRelayStartsPaused() {
        TestApp.reset();
        TestApp.prefs().edit().putBoolean(Prefs.KEY_LEGACY_NETWORK, true).commit();
        DroidPodApplication.initializePreferences(TestApp.prefs());
        assertTrue(Prefs.isPaused(TestApp.app()));
        assertFalse("once only", TestApp.prefs().contains(Prefs.KEY_LEGACY_NETWORK));
    }

    @Test
    public void defaultRelaySettingsAndAddress() {
        TestApp.reset();
        assertEquals("relay.sp.log8.kr:443", Prefs.relayAddress(TestApp.app()));
        Screen s = Screen.launch(new Transcript()).tap("Settings");
        assertTrue(s.canTap("Save & Restart"));
        s.type(0, "https://invalid.example.com").tap("Save & Restart");
        assertEquals("relay.sp.log8.kr:443", Prefs.relayAddress(TestApp.app()));
        s.type(0, "relay.example.net:8443").tap("Save & Restart");
        assertEquals("relay.example.net:8443", Prefs.relayAddress(TestApp.app()));
    }
}
