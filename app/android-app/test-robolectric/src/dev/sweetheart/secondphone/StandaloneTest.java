package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.content.Intent;
import android.view.View;
import android.widget.TextView;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
public class StandaloneTest {
    @Before public void relayOnly() {
        TestApp.reset();
        TestApp.prefs().edit().remove(Prefs.KEY_LEGACY_NETWORK).commit();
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

    @Test public void relayAlertChannelDescribesCurrentEvents() {
        String description = TestApp.app().getString(R.string.channel_alerts_desc);
        assertFalse(description.contains("Tailscale"));
        assertTrue(description.contains("approval"));
    }

    @Test @Config(qualifiers = "ko-rKR")
    public void standaloneGuidanceOnlyAfterAllChecksAndRelayAreReady() {
        TestApp.allow(true, true, true, false);
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.tsOnline = true;
            e.mcpUrl = "https://device.sp.log8.kr/mcp";
        });
        Screen s = Screen.launch(new Transcript());
        TextView detail = ReflectionHelpers.getField(s.activity, "statusDetail");
        assertFalse(detail.getText().toString().contains("USB"));
        s.allow(true, true, true, true);
        assertTrue(TestApp.prefs().getBoolean(Prefs.KEY_SETUP_COMPLETED, false));
        assertEquals(View.VISIBLE, detail.getVisibility());
        for (String term : new String[]{"USB", "무선 디버깅", "전원", "잠금"}) {
            assertTrue("missing " + term, detail.getText().toString().contains(term));
        }
        s.state("relay lost", e -> TsEvents.apply(e, "RELAY_OFFLINE", false, true, 0L, AndroidStrings.of(s.activity)));
        assertFalse(detail.getText().toString().contains("USB"));
        s.state("transport only", e -> TsEvents.apply(e, "RELAY_ONLINE", false, true, 0L, AndroidStrings.of(s.activity)));
        assertFalse(detail.getText().toString().contains("USB"));
        s.state("listener back", e -> TsEvents.apply(e, "RELAY_READY", false, true, 0L, AndroidStrings.of(s.activity)));
        assertTrue(detail.getText().toString().contains("USB"));
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        ReflectionHelpers.callInstanceMethod(s.activity, "updateUi");
        assertFalse(detail.getText().toString().contains("USB"));
    }
}
