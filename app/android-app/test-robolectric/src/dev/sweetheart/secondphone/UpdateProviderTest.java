package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

import android.os.Bundle;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowBinder;

/** setup and `secondphone update` set updates over adb, and nothing else may. */
@RunWith(RobolectricTestRunner.class)
public class UpdateProviderTest {
    private UpdateProvider provider;

    @Before
    public void setUp() {
        TestApp.reset();
        provider = Robolectric.setupContentProvider(UpdateProvider.class);
        ShadowBinder.setCallingUid(2000);
    }

    @After
    public void tearDown() {
        ShadowBinder.reset();
    }

    @Test
    public void adbSetsTheModeAndTheHubSwitch() {
        assertEquals("a fresh install has updates off", UpdateRules.MODE_OFF, provider.call("status", null, null).getString("mode"));
        provider.call("mode", "auto", null);
        assertEquals(UpdateRules.MODE_AUTO, Prefs.updateMode(TestApp.app()));
        provider.call("mode", "off", null);
        assertEquals(UpdateRules.MODE_OFF, Prefs.updateMode(TestApp.app()));
        assertTrue("the hub may update a fresh install (owner decision 2026-12-22)", Prefs.hubUpdatesEnabled(TestApp.app()));
        assertFalse(provider.call("hub", "off", null).getBoolean("hub"));
        assertFalse(Prefs.hubUpdatesEnabled(TestApp.app()));
        Bundle b = provider.call("hub", "on", null);
        assertTrue(b.getBoolean("hub"));
        assertTrue(Prefs.hubUpdatesEnabled(TestApp.app()));
    }

    @Test
    public void onlyAdbAndOnlyKnownValues() {
        for (String[] bad : new String[][] {{"mode", "AUTO"}, {"mode", null}, {"hub", "yes"}, {"install", null}, {"status", "x"}}) {
            try {
                provider.call(bad[0], bad[1], null);
                fail("accepted " + bad[0] + " " + bad[1]);
            } catch (IllegalArgumentException expected) {
            }
        }
        ShadowBinder.setCallingUid(10123);
        try {
            provider.call("mode", "auto", null);
            fail("another app set the mode");
        } catch (SecurityException expected) {
        }
        assertEquals(UpdateRules.MODE_OFF, Prefs.updateMode(TestApp.app()));
    }

    @Test
    public void aPausedPhoneIsNotUpdatedOverAdbEither() {
        BridgeService.setPaused(TestApp.app(), true);
        assertFalse(provider.call("begin", null, null).getBoolean("ok"));
    }
}
