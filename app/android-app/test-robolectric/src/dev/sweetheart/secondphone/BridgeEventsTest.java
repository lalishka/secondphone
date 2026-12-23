package dev.sweetheart.secondphone;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

/**
 * What BridgeService makes of each line tsfunnel prints: the state it
 * keeps, the text of its ongoing notification, and the alert it raises.
 */
@RunWith(RobolectricTestRunner.class)
public class BridgeEventsTest {
    private static final String BASE = "https://k7x2m.sp.log8.kr";

    @Before
    public void freshInstall() {
        TestApp.reset();
    }

    @Test
    public void relayConnectsDropsAndComesBack() {
        Transcript log = new Transcript();
        Bridge b = new Bridge(log);
        log.title("the relay connects, drops and comes back");
        b.says("RELAY_CONNECTING");
        b.says("MCP_URL=" + BASE + "/mcp");
        b.says("RELAY_ONLINE");
        b.says("RELAY_READY");
        b.says("RELAY_OFFLINE");
        b.says("RELAY_OFFLINE");
        b.says("RELAY_ONLINE");
        b.says("RELAY_READY");

        log.title("lines the app does nothing with");
        b.says("hello");
        b.says("");
        b.says("relay_offline");
        b.says(" RELAY_OFFLINE");

        log.title("paused: the ongoing notification says so, whatever the status is");
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        log.effects();
        b.says("RELAY_OFFLINE");
        log.step("the user resumes; the next status shows again");
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, false).commit();
        log.effects();
        b.says("RELAY_READY");
        Golden.check("events-relay", log.text());
    }

    @Test
    public void alerts() {
        Transcript log = new Transcript();
        log.title("the alert notification, one condition at a time");
        alert(log, "nothing wrong, setup not finished, battery optimization on", () -> { });
        alert(log, "Android stopped the app, setup not finished", () -> BridgeState.update(e ->
                e.recentBackgroundKillNotice = "Android stopped SecondPhone in the background 2 hours ago."));
        alert(log, "the same again", () -> { });
        alert(log, "the notice is dismissed", () -> BridgeService.dismissBackgroundKillNotice(TestApp.app()));
        alert(log, "setup finished, battery optimization still on",
                () -> TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit());
        alert(log, "battery optimization off", () -> TestApp.allow(false, false, false, true));
        Golden.check("alerts", log.text());
    }

    private static void alert(Transcript log, String what, Runnable change) {
        log.step(what);
        change.run();
        BridgeService.refreshAlertNotification(TestApp.app());
        log.effects();
    }
}
