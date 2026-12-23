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

    @Test public void aRelayIsSavedAtOnceAndTheConnectionMovesAfterTheAnswer() throws Exception {
        BridgeState.update(s -> s.mcpUrl = "https://old.example/mcp");
        assertEquals(CHANGED, apply("relay", OTHER, ""));
        assertEquals(OTHER, Prefs.relayAddress(TestApp.app()));
        assertEquals("Claude moved this phone to another relay. Its MCP URL has changed.\n", shown());
        assertEquals("the old connection carries the answer", "https://old.example/mcp", BridgeState.get().mcpUrl);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(4));
        assertEquals("", BridgeState.get().mcpUrl);
        for (String bad : new String[] {"", "https://x.example", "10.0.0.1:443"}) assertEquals("{\"ok\":false}", apply("relay", bad, ""));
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

    @Test public void nothingElseIsASetting() throws Exception {
        for (String s : new String[] {"", "guard_apps", "paused", "agent_connections", "hub_updates"}) {
            assertEquals("{\"ok\":false}", apply(s, "on", ""));
        }
        assertEquals("", shown());
    }

    @Test public void theActivityLogSaysWhatChanged() throws Exception {
        String[][] rows = {{"update_mode_changed", "notify", "Update mode set to Tell me first"}, {"relay_changed", "", "Relay address changed"}};
        for (String[] r : rows) {
            JSONObject e = new JSONObject().put("kind", r[0]).put("detail", r[1]).put("by", "Claude").put("count", 1);
            ActivityLog.Entry entry = ActivityLog.parse(new JSONObject().put("entries", new JSONArray(Collections.singletonList(e)))).get(0);
            assertEquals(r[2], ActivityLog.title(TestApp.app(), entry));
            assertTrue(ActivityLog.meta(TestApp.app(), entry, "now").contains("by Claude"));
        }
    }
}
