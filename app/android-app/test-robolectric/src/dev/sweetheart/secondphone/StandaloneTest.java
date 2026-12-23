package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.content.Intent;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

@RunWith(RobolectricTestRunner.class)
public class StandaloneTest {
    @Before public void relayOnly() {
        TestApp.reset();
    }

    @Test public void bootAndUpgradeRestartWithoutOpeningPairingOrResuming() {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        BootReceiver receiver = new BootReceiver();
        while (shadowOf(TestApp.app()).getNextStartedService() != null) { }
        receiver.onReceive(TestApp.app(), new Intent(Intent.ACTION_LOCKED_BOOT_COMPLETED));
        receiver.onReceive(TestApp.app(), new Intent("test.unrelated"));
        assertNull(shadowOf(TestApp.app()).getNextStartedService());
        for (String action : new String[]{Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED}) {
            receiver.onReceive(TestApp.app(), new Intent(action));
            Intent start = shadowOf(TestApp.app()).getNextStartedService();
            assertNotNull(start);
            assertEquals(BridgeService.class.getName(), start.getComponent().getClassName());
            assertTrue(Prefs.isPaused(TestApp.app()));
            assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
        }
    }

    @Test public void accessibilityRebindBringsBackAnAbsentBridge() {
        while (shadowOf(TestApp.app()).getNextStartedService() != null) { }
        TestApp.allow(true, true, true, true);
        PhoneAccessibilityService.instance.onServiceConnected();
        Intent start = shadowOf(TestApp.app()).getNextStartedService();
        assertNotNull(start);
        assertEquals(BridgeService.class.getName(), start.getComponent().getClassName());
        assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
    }
}
