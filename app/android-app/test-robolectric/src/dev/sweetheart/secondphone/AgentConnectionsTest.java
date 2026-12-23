package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.ContentResolver;
import android.net.Uri;
import android.os.Process;
import android.os.SystemClock;
import android.widget.Switch;
import java.util.List;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowBinder;
import org.robolectric.util.ReflectionHelpers;

/**
 * The owner's switch that lets a connected AI approve and revoke connections
 * (phone_connections), and what the phone shows when one does.
 */
@RunWith(RobolectricTestRunner.class)
public class AgentConnectionsTest {
    private final Uri USB = Uri.parse("content://dev.sweetheart.secondphone.usbapproval");
    private final boolean scriptsKnown = BridgeState.get().scriptsKnown;
    private final List<BridgeState.SavedScript> savedScripts = BridgeState.get().savedScripts;

    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        notices().cancelAll();
    }

    @After public void forget() {
        ShadowBinder.setCallingUid(Process.myUid());
        TestApp.settle();
        BridgeState.update(e -> {
            e.scriptsKnown = scriptsKnown;
            e.savedScripts = savedScripts;
        });
    }

    private static NotificationManager notices() {
        return TestApp.app().getSystemService(NotificationManager.class);
    }

    private static String switchRequests(FakeTsfunnel tsfunnel) throws Exception {
        ControlClient.controlPool.submit(() -> { }).get();
        StringBuilder out = new StringBuilder();
        for (String line : tsfunnel.takeRequests().split("\n")) {
            if (line.contains("/control/agent-connections")) out.append(line.trim()).append('\n');
        }
        return out.toString();
    }

    private static final String SENT = "sent to tsfunnel: POST /control/agent-connections ";

    @Test public void offByDefaultAndTheSwitchReachesTsfunnel() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status("{\"ok\":true}").answer("/control/agent-connections", 200, "{\"ok\":true}");
            assertFalse(Prefs.agentConnectionsEnabled(TestApp.app()));
            Screen s = Screen.launch(new Transcript(tsfunnel));
            assertEquals("off here and there: nothing to send", "", switchRequests(tsfunnel));
            Switch toggle = ReflectionHelpers.getField(s.activity, "agentConnectionsSwitch");
            assertFalse(toggle.isChecked());
            toggle.performClick();
            assertTrue(Prefs.agentConnectionsEnabled(TestApp.app()));
            assertEquals(SENT + "{\"allow\":true}\n", switchRequests(tsfunnel));
            tsfunnel.status("{\"ok\":true,\"agent_connections\":true}");
            toggle.performClick();
            assertFalse(Prefs.agentConnectionsEnabled(TestApp.app()));
            assertEquals(SENT + "{\"allow\":false}\n", switchRequests(tsfunnel));
        }
    }

    /** One line over the cable: no tap on the phone, and nobody but the adb shell. */
    @Test public void theCableTurnsItOnAndNobodyElse() throws Exception {
        ContentResolver resolver = TestApp.app().getContentResolver();
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status("{\"ok\":true}").answer("/control/agent-connections", 200, "{\"ok\":true}");
            for (int uid : new int[] {Process.myUid(), 10123, 0}) {
                ShadowBinder.setCallingUid(uid);
                assertThrows(SecurityException.class, () -> resolver.call(USB, "by_ai", "on", null));
            }
            ShadowBinder.setCallingUid(2000);
            for (String arg : new String[] {"", "yes", "ON", "{\"on\":true}"}) {
                assertThrows(arg, IllegalArgumentException.class, () -> resolver.call(USB, "by_ai", arg, null));
            }
            assertFalse(Prefs.agentConnectionsEnabled(TestApp.app()));
            assertEquals("{\"ok\":true,\"by_ai\":false}", resolver.call(USB, "by_ai", null, null).getString("json"));
            assertEquals("asking changes nothing", "", switchRequests(tsfunnel));
            assertEquals("{\"ok\":true,\"by_ai\":true}", resolver.call(USB, "by_ai", "on", null).getString("json"));
            assertTrue(Prefs.agentConnectionsEnabled(TestApp.app()));
            assertEquals(SENT + "{\"allow\":true}\n", switchRequests(tsfunnel));
            TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
            assertEquals("off works while paused", "{\"ok\":true,\"by_ai\":false}",
                    resolver.call(USB, "by_ai", "off", null).getString("json"));
        }
    }

    private static JSONObject notice(String kind, String id, String name) throws Exception {
        JSONObject p = new JSONObject().put("kind", kind).put("client_id", id).put("client_name", name)
                .put(RpcDispatcher.PARAM_CALLER_ID, "driver");
        return new RpcDispatcher(TestApp.app()).dispatch("connection_notice", p, SystemClock.uptimeMillis() + 3000, "Claude", 0);
    }

    private static String shown() {
        Notification n = shadowOf(notices()).getAllNotifications().stream()
                .filter(x -> String.valueOf(x.extras.getCharSequence(Notification.EXTRA_BIG_TEXT)).contains("Claude")).findFirst().orElse(null);
        return n == null ? "" : n.extras.getString(Notification.EXTRA_TITLE) + "\n" + n.extras.getCharSequence(Notification.EXTRA_BIG_TEXT);
    }

    private static final String DRIVER = "{\"client_id\":\"driver\",\"client_name\":\"Claude\",\"created_at\":2}";
    private static final String MUSE = "{\"client_id\":\"c1\",\"client_name\":\"Muse\",\"created_at\":1}";

    private static String clients() throws Exception {
        ControlClient.controlPool.submit(() -> { }).get();
        return BridgeState.get().clientNames;
    }

    @Test public void eachChangeIsOneLineOnThePhone() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status("{\"ok\":true,\"clients\":[" + MUSE + "," + DRIVER + "]}");
            assertTrue(notice("approved", "c1", "Mu\u202ese\n2").getBoolean("ok"));
            // Names nobody checked stay on lines of their own, out of the title.
            assertEquals("An AI connected another AI\nConnection: Muse 2\nAI that did it: Claude", shown());
            assertEquals("the new AI is on the list at once", "Muse, Claude", clients());
            notices().cancelAll();
            assertTrue(notice("revoke_not_saved", "c1", "Muse").getBoolean("ok"));
            assertTrue(shown(), shown().contains("could not save"));
            assertEquals("not called revoked before it is saved", "Muse, Claude", clients());
            notices().cancelAll();
            tsfunnel.status("{\"ok\":true,\"clients\":[" + DRIVER + "]}");
            assertTrue(notice("revoked", "c1", "Muse").getBoolean("ok"));
            assertEquals("An AI ended a connection\nConnection: Muse\nAI that did it: Claude", shown());
            assertEquals("Claude", clients());
            notices().cancelAll();
            assertTrue(notice("ended_with", "c1", "Muse").getBoolean("ok"));
            assertEquals("A connection ended\nConnection: Muse\nIt ended with the AI that had approved it: Claude", shown());
            notices().cancelAll();
            assertFalse(notice("other", "c1", "Muse").optBoolean("ok"));
            assertEquals("", shown());
        }
    }

    @Test public void aPauseRightAfterDoesNotHideTheNotice() throws Exception {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        assertTrue(notice("approved", "c2", "Muse").getBoolean("ok"));
        assertTrue(shown(), shown().startsWith("An AI connected another AI\nConnection: Muse"));
    }

    @Test public void twoOfTheSameNameAreTwoNotices() throws Exception {
        notice("approved", "c1", "Muse");
        notice("approved", "c2", "Muse");
        assertEquals(2, shadowOf(notices()).getAllNotifications().size());
    }

    /** One window lets one AI in, whoever answers: the owner's code goes too. */
    @Test public void anAIsApprovalClosesTheOwnersWindow() throws Exception {
        Prefs.rotatePairingCode(TestApp.app());
        assertFalse(((DroidPodApplication) TestApp.app()).pairingCode.isEmpty());
        notice("approved", "c1", "Muse");
        assertEquals("", ((DroidPodApplication) TestApp.app()).pairingCode);
    }

    @Test public void theListSaysWhichConnectionsAnAIApproved() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status("{\"ok\":true,\"clients\":[" + DRIVER + ",{\"client_id\":\"c1\",\"client_name\":\"Muse\",\"created_at\":3,"
                    + "\"approved_by\":\"Cla\u202eude\"}]}");
            ControlClient.pollControl(TestApp.app());
            assertEquals("Muse, Claude".length(), clients().length());
            List<BridgeState.ConnectedClient> list = BridgeState.get().connectedClients;
            Screen s = Screen.launch(new Transcript(tsfunnel));
            String owners = ReflectionHelpers.callInstanceMethod(s.activity, "formatClientMeta",
                    ReflectionHelpers.ClassParameter.from(BridgeState.ConnectedClient.class, list.get(0)));
            String ais = ReflectionHelpers.callInstanceMethod(s.activity, "formatClientMeta",
                    ReflectionHelpers.ClassParameter.from(BridgeState.ConnectedClient.class, list.get(1)));
            assertFalse(owners, owners.contains("Approved by an AI"));
            assertTrue(ais, ais.endsWith("\nApproved by an AI: Claude"));
        }
    }

    @Test public void theActivityLogSaysWhoDidIt() throws Exception {
        List<ActivityLog.Entry> log = ActivityLog.parse(new JSONObject("{\"entries\":["
                + "{\"kind\":\"client_revoked\",\"client_name\":\"Muse\",\"by\":\"Claude\"},"
                + "{\"kind\":\"client_revoked\",\"client_name\":\"Muse\"},"
                + "{\"kind\":\"call\",\"tool\":\"phone_connections\",\"client_name\":\"Claude\",\"result\":\"sent\"}]}"));
        assertEquals("Muse · 10:00 · by Claude", ActivityLog.meta(TestApp.app(), log.get(0), "10:00"));
        assertEquals("Muse · 10:00", ActivityLog.meta(TestApp.app(), log.get(1), "10:00"));
        assertEquals("Managed AI connections", ActivityLog.title(TestApp.app(), log.get(2)));
        log = ActivityLog.parse(new JSONObject("{\"entries\":["
                + "{\"kind\":\"paired\",\"client_name\":\"Muse\",\"detail\":\"control\",\"by\":\"Claude\"},"
                + "{\"kind\":\"client_revoked\",\"client_name\":\"Muse\",\"detail\":\"with_approver\"}]}"));
        assertEquals("Muse · 10:00 · Approved by an AI: Claude", ActivityLog.meta(TestApp.app(), log.get(0), "10:00"));
        assertEquals("Ended with the AI that had approved it", ActivityLog.title(TestApp.app(), log.get(1)));
    }
}
