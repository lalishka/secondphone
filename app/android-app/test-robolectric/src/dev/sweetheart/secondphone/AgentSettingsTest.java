package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.os.Looper;
import android.os.SystemClock;
import java.time.Duration;
import java.util.Collections;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

/** What the app does with a setting an AI changed through phone_settings. */
@RunWith(RobolectricTestRunner.class)
public class AgentSettingsTest {
    private static final String OTHER = "relay.example.net:443";

    @Before public void reset() {
        TestApp.reset();
        notices().cancelAll();
    }

    private static NotificationManager notices() {
        return TestApp.app().getSystemService(NotificationManager.class);
    }

    private static String apply(String setting, String value, String name) throws Exception {
        JSONObject p = new JSONObject().put("setting", setting).put("value", value).put("name", name)
                .put(RpcDispatcher.PARAM_CALLER_ID, "driver");
        return new RpcDispatcher(TestApp.app()).dispatch("apply_setting", p, SystemClock.uptimeMillis() + 3000, "Claude", 0).toString();
    }

    private static String shown() {
        return shadowOf(notices()).getAllNotifications().stream()
                .map(n -> n.extras.getString(Notification.EXTRA_TEXT, "")).filter(t -> t.contains("Claude"))
                .reduce("", (a, b) -> a + b + "\n");
    }

    private static final String CHANGED = "{\"ok\":true,\"changed\":true}";

    @Test public void updateModeIsSavedAndShownOnce() throws Exception {
        assertEquals(CHANGED, apply("updates", "auto", ""));
        assertEquals("auto", Prefs.updateMode(TestApp.app()));
        assertEquals("Claude set updates to: Automatic\n", shown());
        assertEquals("{\"ok\":true,\"changed\":false}", apply("updates", "auto", ""));
        assertEquals("Claude set updates to: Automatic\n", shown());
        for (String bad : new String[] {"", "always", "AUTO"}) assertEquals("{\"ok\":false}", apply("updates", bad, ""));
        assertEquals("auto", Prefs.updateMode(TestApp.app()));
    }

    /** While the owner keeps updates from AIs, an AI makes them only stricter: automatic, tell me first, off. */
    @Test public void updatesTheOwnerKeptFromAIsOnlyGetStricter() throws Exception {
        String refused = "{\"ok\":false,\"error_code\":\"owner_only\"}";
        Prefs.setAgentUpdates(TestApp.app(), false);
        Prefs.setUpdateMode(TestApp.app(), "off");
        for (String more : new String[] {"auto", "notify"}) assertEquals(more, refused, apply("updates", more, ""));
        assertEquals("off", Prefs.updateMode(TestApp.app()));
        assertEquals("", shown());
        Prefs.setUpdateMode(TestApp.app(), "auto");
        assertEquals(CHANGED, apply("updates", "notify", ""));
        assertEquals(refused, apply("updates", "auto", ""));
        assertEquals("notify", Prefs.updateMode(TestApp.app()));
        assertEquals(CHANGED, apply("updates", "off", ""));
        Prefs.setAgentUpdates(TestApp.app(), true);
        assertEquals(CHANGED, apply("updates", "auto", ""));
    }

    @Test public void aRelayIsSavedAtOnceAndTheConnectionMovesAfterTheAnswer() throws Exception {
        BridgeState.update(s -> s.mcpUrl = "https://old.example/mcp");
        assertEquals("the owner has not used it", "{\"ok\":false}", apply("relay", OTHER, ""));
        assertEquals("", shown());
        TestApp.prefs().edit().putString("owner_relays", OTHER).commit();
        assertEquals(CHANGED, apply("relay", OTHER, ""));
        assertEquals(OTHER, Prefs.relayAddress(TestApp.app()));
        assertEquals("Claude moved this phone to another relay. Its MCP URL has changed.\n", shown());
        assertEquals("the old connection carries the answer", "https://old.example/mcp", BridgeState.get().mcpUrl);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(4));
        assertEquals("", BridgeState.get().mcpUrl);
        for (String bad : new String[] {"", "https://x.example", "10.0.0.1:443", "relay.example.net:8443", "relay.example.net.evil.example:443"}) assertEquals("{\"ok\":false}", apply("relay", bad, ""));
        assertEquals(OTHER, Prefs.relayAddress(TestApp.app()));
    }

    /** A Pause that came right after the call stops the change, but never hides one that is done. */
    @Test public void pauseStopsWhatTheAppKeeps() throws Exception {
        String relay = Prefs.relayAddress(TestApp.app()), mode = Prefs.updateMode(TestApp.app());
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        assertEquals("{\"ok\":false,\"error_code\":\"paused\"}", apply("updates", "notify", ""));
        assertEquals("{\"ok\":false,\"error_code\":\"paused\"}", apply("relay", OTHER, ""));
        assertEquals(relay, Prefs.relayAddress(TestApp.app()));
        assertEquals(mode, Prefs.updateMode(TestApp.app()));
        assertEquals("", shown());
        assertEquals(CHANGED, apply("script", "off", "job"));
        assertEquals("Claude switched off the script job\n", shown());
    }

    /** What the owner sets by hand, and where the phone was before, are the relays an AI may choose. */
    @Test public void theOwnersRelaysAreRemembered() throws Exception {
        assertEquals("", Prefs.ownerRelays(TestApp.app()));
        assertTrue(BridgeService.setRelayAddress(TestApp.app(), "Relay.One.example"));
        assertTrue(BridgeService.setRelayAddress(TestApp.app(), "relay.two.example:8443"));
        assertEquals("relay.two.example:8443,relay.one.example:443", Prefs.ownerRelays(TestApp.app()));
        assertEquals(CHANGED, apply("relay", "relay.one.example:443", ""));
        assertEquals(CHANGED, apply("relay", RelayAddress.DEFAULT, ""));
        assertEquals("relay.one.example:443,relay.two.example:8443", Prefs.ownerRelays(TestApp.app()));
        for (int i = 0; i < 12; i++) assertTrue(BridgeService.setRelayAddress(TestApp.app(), "r" + i + ".example.net"));
        assertEquals(8, Prefs.ownerRelays(TestApp.app()).split(",").length);
        // A phone that was moved by hand before the list existed.
        TestApp.prefs().edit().remove("owner_relays").putString(Prefs.KEY_RELAY_ADDR, OTHER).commit();
        assertEquals(CHANGED, apply("relay", RelayAddress.DEFAULT, ""));
        assertEquals(CHANGED, apply("relay", OTHER, ""));
    }

    /** A relay the owner gave up, or mistyped, comes off the list on the Settings screen. */
    @Test public void theOwnerTakesARelayOffTheList() throws Exception {
        TestApp.prefs().edit().remove(Prefs.KEY_LEGACY_NETWORK).commit();
        Screen s = Screen.launch(new Transcript()).tap("Settings");
        String gone = "relay.typo.example:443 · Delete";
        assertFalse("nothing to take off", s.canTap(gone));
        assertTrue(BridgeService.setRelayAddress(TestApp.app(), "relay.typo.example"));
        assertTrue(BridgeService.setRelayAddress(TestApp.app(), "relay.mine.example"));
        BridgeState.update(b -> b.mcpUrl = "https://phone.mine.example/mcp");
        s.refresh();
        assertFalse("the one in use is not listed", s.canTap("relay.mine.example:443 · Delete"));
        s.tap(gone);
        assertEquals("relay.mine.example:443", Prefs.ownerRelays(TestApp.app()));
        assertEquals("tsfunnel starts again without it, and a trial there ends", "", BridgeState.get().mcpUrl);
        assertFalse(s.canTap(gone));
        assertEquals("{\"ok\":false}", apply("relay", "relay.typo.example:443", ""));
        assertEquals("relay.mine.example:443", Prefs.relayAddress(TestApp.app()));
        assertFalse("the one in use stays", BridgeService.forgetRelay(TestApp.app(), "relay.mine.example:443"));
    }

    @Test public void keepScreenOnGoesBothWays() throws Exception {
        assertTrue(Prefs.keepScreenOn(TestApp.app()));
        assertEquals(CHANGED, apply("switch", "off", "keep_screen_on"));
        assertFalse(Prefs.keepScreenOn(TestApp.app()));
        assertEquals("Claude switched off: Keep screen on while controlling\n", shown());
        assertEquals("{\"ok\":true,\"changed\":false}", apply("switch", "off", "keep_screen_on"));
        assertEquals(CHANGED, apply("switch", "on", "keep_screen_on"));
        assertTrue(Prefs.keepScreenOn(TestApp.app()));
    }

    /** It shows the owner that an AI is at work: an AI may switch it on, never off. */
    @Test public void anAIDoesNotHideTheControlIndicator() throws Exception {
        assertTrue(Prefs.showOverlayEnabled(TestApp.app()));
        assertEquals("{\"ok\":false}", apply("switch", "off", "control_indicator"));
        assertTrue(Prefs.showOverlayEnabled(TestApp.app()));
        assertEquals("", shown());
        Prefs.setShowOverlay(TestApp.app(), false);
        assertEquals(CHANGED, apply("switch", "on", "control_indicator"));
        assertTrue(Prefs.showOverlayEnabled(TestApp.app()));
        assertEquals("Claude switched on: Control indicator\n", shown());
    }

    /** What AIs may do: an AI makes it stricter, only the owner loosens it. */
    @Test public void permissionsOnlyGetStricter() throws Exception {
        Prefs.setAgentConnections(TestApp.app(), true);
        Prefs.setAgentUpdates(TestApp.app(), true);
        Prefs.setRemoteResume(TestApp.app(), true);
        Prefs.setHubUpdates(TestApp.app(), true);
        Prefs.setHubWindow(TestApp.app(), false);
        String[][] rows = {{"ai_connections", "off"}, {"ai_updates", "off"}, {"ai_resume", "off"}, {"hub_updates", "off"}, {"hub_calls_limited", "on"}};
        for (String[] r : rows) {
            String back = "on".equals(r[1]) ? "off" : "on";
            assertEquals(r[0], "{\"ok\":false}", apply("switch", back, r[0]));
            assertEquals(r[0], CHANGED, apply("switch", r[1], r[0]));
            assertEquals(r[0], "on".equals(r[1]), AgentSwitches.isOn(TestApp.app(), r[0]));
            assertEquals(r[0], "{\"ok\":false}", apply("switch", back, r[0]));
            assertEquals(r[0], "on".equals(r[1]), AgentSwitches.isOn(TestApp.app(), r[0]));
        }
        for (String bad : new String[] {"", "true", "ON"}) assertEquals("{\"ok\":false}", apply("switch", bad, "keep_screen_on"));
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        assertEquals("{\"ok\":false,\"error_code\":\"paused\"}", apply("switch", "off", "keep_screen_on"));
        assertTrue(Prefs.keepScreenOn(TestApp.app()));
    }

    @Test public void theSettingsAreRead() throws Exception {
        String got = new RpcDispatcher(TestApp.app()).dispatch("read_settings", new JSONObject(), SystemClock.uptimeMillis() + 3000, "Claude", 0).toString();
        assertTrue(got, got.contains("\"updates\":\"" + Prefs.updateMode(TestApp.app()) + "\""));
        for (String name : AgentSwitches.NAMES) assertTrue(got, got.contains("\"" + name + "\":" + AgentSwitches.isOn(TestApp.app(), name)));
    }

    /** The open screen follows what an AI changed, without a toast or an hour of hub calls. */
    @Test public void theOpenScreenFollows() throws Exception {
        Prefs.setAgentUpdates(TestApp.app(), true);
        Screen s = Screen.launch(new Transcript()).tap("Settings");
        assertTrue(s.isOn("Let agents update SecondPhone"));
        assertEquals(CHANGED, apply("switch", "off", "ai_updates"));
        assertEquals(CHANGED, apply("switch", "off", "keep_screen_on"));
        s.refresh();
        assertFalse(s.isOn("Let agents update SecondPhone"));
        assertFalse(s.isOn("Keep screen on while controlling"));
    }

    @Test public void hubTiesAreShown() throws Exception {
        String[][] rows = {{"phone_added", "An AI added a phone to this hub", "Phone: sp2"}, {"phone_removed", "An AI removed a phone from this hub", "Phone: sp2"},
                {"hub_joined", "An AI added this phone to a hub", "Hub: sp2"}, {"hub_left", "A hub removed this phone", "Hub: sp2"}};
        for (String[] r : rows) {
            notices().cancelAll();
            JSONObject p = new JSONObject().put("kind", r[0]).put("client_id", "").put("client_name", "sp2").put(RpcDispatcher.PARAM_CALLER_ID, "driver");
            assertTrue(new RpcDispatcher(TestApp.app()).dispatch("connection_notice", p, SystemClock.uptimeMillis() + 3000, "Claude", 0).toString().contains("\"ok\":true"));
            Notification n = shadowOf(notices()).getAllNotifications().get(0);
            assertEquals(r[1], n.extras.getString(Notification.EXTRA_TITLE));
            assertEquals(r[2], n.extras.getString(Notification.EXTRA_TEXT));
            assertEquals(!"hub_left".equals(r[0]), n.extras.getCharSequence(Notification.EXTRA_BIG_TEXT).toString().contains("Claude"));
        }
    }

    @Test public void nothingElseIsASetting() throws Exception {
        for (String s : new String[] {"", "guard_apps", "paused", "agent_connections", "hub_updates"}) {
            assertEquals("{\"ok\":false}", apply(s, "on", ""));
        }
        assertEquals("", shown());
    }

    @Test public void theActivityLogSaysWhatChanged() throws Exception {
        String[][] rows = {{"update_mode_changed", "notify", "Update mode set to Tell me first"}, {"relay_changed", "", "Relay address changed"},
                {"switch_changed", "ai_updates:off", "Switched off: Let agents update SecondPhone"}, {"switch_changed", "hub_calls_limited:on", "Switched on: Hub calls: 1 hour after opening"},
                {"hub_joined", "", "This phone was added to a hub"}, {"phone_added", "", "Phone added to this hub"}, {"phone_removed", "", "Phone removed from this hub"}};
        for (String[] r : rows) {
            JSONObject e = new JSONObject().put("kind", r[0]).put("detail", r[1]).put("by", "Claude").put("count", 1);
            ActivityLog.Entry entry = ActivityLog.parse(new JSONObject().put("entries", new JSONArray(Collections.singletonList(e)))).get(0);
            assertEquals(r[2], ActivityLog.title(TestApp.app(), entry));
            assertTrue(ActivityLog.meta(TestApp.app(), entry, "now").contains("by Claude"));
        }
    }
}
