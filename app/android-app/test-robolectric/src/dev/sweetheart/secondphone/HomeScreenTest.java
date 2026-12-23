package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import android.app.AlertDialog;
import android.os.SystemClock;
import java.util.Arrays;
import java.util.Collections;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;

/** The Home tab once setup is done: every connection state, the warnings, the clients and the buttons. */
@RunWith(RobolectricTestRunner.class)
public class HomeScreenTest {
    private static final String MCP = "https://k7x2m.sp.log8.kr/mcp";
    private static final String STATUS_NO_CLIENTS = "{\"paused\":false,\"client_count\":0,\"clients\":[]}";

    @Before
    public void installedAndSetUp() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
    }

    private static void live() {
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.mcpUrl = MCP;
            e.lastStatus = "Serving MCP through the relay.";
            e.clientCount = 0;
        });
    }

    @Test
    public void pauseAndResume() throws Exception {
        live();
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status(STATUS_NO_CLIENTS)
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.showAll("live");
            s.tap("Pause").show("paused");
            s.state("still connecting", e -> {
                e.certProvisioning = false;
                e.certProvisioningSince = 0L;
                e.mcpUrl = "";
                e.lastStatus = "Starting…";
            }).show("connecting while paused");
            s.state("live again", e -> {
                e.funnelReady = true;
                e.mcpUrl = MCP;
            }).show("paused and live");
            s.tap("Resume").show("resumed");
            Golden.check("screen-home-pause", log.text());
        }
    }

    @Test
    public void warnings() {
        live();
        Transcript log = new Transcript();
        Screen s = Screen.launch(log);
        s.showAll("live, nothing to warn about");

        s.allow(true, true, true, false).show("battery optimization is back on");
        s.allow(false, true, true, false).show("notifications are off too");
        s.allow(false, true, false, false).show("notification access is off too");
        s.allow(false, false, false, false).show("everything is off");
        s.tap("Accessibility service");
        s.tap("Notification access");
        s.allow(true, true, true, true).show("all restored");
        s.listenerNotConnected().show("notification access is on but not connected");
        s.tap("Notification access not connected");
        s.allow(true, true, true, true).show("connected again");

        s.state("Android stopped the app earlier", e -> e.recentBackgroundKillNotice =
                "Android stopped SecondPhone in the background 2 hours ago.").show("the stop notice shows");
        s.tap("Dismiss").show("dismissed");

        // A phone that only updated: setup never lifted these over the cable, and the app cannot.
        TestApp.backgroundLimits(false, true);
        s.refresh().show("Android may pause the app when nobody opens it");
        s.tap("Open");
        TestApp.backgroundLimits(true, false);
        s.refresh().show("restricted in the battery settings");
        TestApp.backgroundLimits(false, false);
        s.refresh().show("both lifted");

        Golden.check("screen-home-warnings", log.text());
    }

    @Test
    public void clientsAndPairing() throws Exception {
        live();
        BridgeState.ConnectedClient claude = new BridgeState.ConnectedClient("client-claude-0123456789", "Claude", 1765500000L);
        BridgeState.ConnectedClient cursor = new BridgeState.ConnectedClient("c2", "Cursor", 0L);
        BridgeState.update(e -> {
            e.clientCount = 2;
            e.clientNames = "Claude, Cursor";
            e.connectedClients = Collections.unmodifiableList(Arrays.asList(claude, cursor));
        });
        String oneLeft = "{\"paused\":false,\"client_count\":1,\"clients\":["
                + "{\"client_id\":\"c2\",\"client_name\":\"Cursor\",\"created_at\":0}]}";
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status(oneLeft)) {
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.showAll("live with two clients");

            TestApp.openPairingFixture();
            s.refresh();
            s.tap("Copy", 0);
            s.tap("Copy", 1);
            s.tap("Copy setup prompt");
            s.tap("Copy first prompt");
            s.tap("Share");

            s.tap("Revoke Claude");
            s.dismissDialog();
            s.tap("Revoke Claude");
            tsfunnel.answer("/control/revoke", 200, "{\"ok\":true}").hold("/control/revoke");
            s.confirmDialog().show("while the revoke is on its way");
            tsfunnel.release();
            s.then("tsfunnel answers").show("Claude is gone");
            s.refresh().show("after the next refresh");

            tsfunnel.answer("/control/revoke", 404, "{\"ok\":false,\"error\":\"unknown_client\"}");
            s.tap("Revoke Cursor");
            s.confirmDialog().refresh().show("a client that was already gone");

            s.state("two clients again", e -> {
                e.clientCount = 2;
                e.clientNames = "Claude, Cursor";
                e.connectedClients = Collections.unmodifiableList(Arrays.asList(claude, cursor));
            });
            tsfunnel.answer("/control/revoke", 500, "{\"ok\":false,\"error\":\"store_failed\"}");
            s.tap("Revoke Cursor");
            s.confirmDialog().refresh().show("a revoke the server refuses");

            s.state("two clients again", e -> {
                e.clientCount = 2;
                e.clientNames = "Claude, Cursor";
                e.connectedClients = Collections.unmodifiableList(Arrays.asList(claude, cursor));
            });
            tsfunnel.status(STATUS_NO_CLIENTS).answer("/control/revoke_all", 200, "{\"ok\":true,\"revoked_clients\":2}");
            s.tap("Revoke All");
            s.confirmDialog().refresh().show("everyone revoked");

            s.state("pairing locked for 30 seconds", e -> {
                e.pairingFailures = 5;
                e.pairingLockedUntilElapsed = SystemClock.elapsedRealtime() + 30_000L;
            }).show("locked, under a minute");
            s.state("pairing locked for a minute", e -> e.pairingLockedUntilElapsed = SystemClock.elapsedRealtime() + 60_000L)
                    .show("locked, 1 minute");
            s.state("pairing locked for a little over five minutes",
                    e -> e.pairingLockedUntilElapsed = SystemClock.elapsedRealtime() + 300_001L).show("locked, 6 minutes");
            tsfunnel.answer("/control/pairing_unlock", 200, "{\"ok\":true}");
            s.tap("Unlock").refresh().show("unlocked");

            s.tap("Protect sensitive apps").show("guard off");
            s.tap("Protect sensitive apps").show("guard on");
            s.tap("Control indicator").show("indicator off");
            s.tap("Control indicator").show("indicator on");

            Golden.check("screen-home-clients", log.text());
        }
    }

    private static final String ACTIVITY = "{\"ok\":true,\"entries\":["
            + "{\"id\":8,\"kind\":\"script_deleted\",\"script\":\"old-job\",\"at\":1765500660000,\"last_at\":1765500660000,\"count\":1},"
            + "{\"id\":7,\"kind\":\"call\",\"tool\":\"phone_script\",\"client_id\":\"client_0123456\",\"client_name\":\"Claude\",\"steps\":2,"
            + "\"result\":\"sent_failed\",\"error_code\":\"script_error\",\"at\":1765500630000,\"last_at\":1765500630000,\"count\":1},"
            + "{\"id\":6,\"kind\":\"script_policy_changed\",\"detail\":\"saved_only\",\"at\":1765500600000,\"last_at\":1765500600000,\"count\":1},"
            + "{\"id\":5,\"kind\":\"call\",\"tool\":\"phone_status\",\"client_id\":\"client_0123456\",\"client_name\":\"Claude\","
            + "\"result\":\"ok\",\"at\":1765500000000,\"last_at\":1765500540000,\"count\":12},"
            + "{\"id\":4,\"kind\":\"call\",\"tool\":\"phone_run_script\",\"script\":\"daily-total\",\"steps\":3,"
            + "\"client_id\":\"client_0123456\",\"client_name\":\"Claude\",\"result\":\"sent\",\"at\":1765499940000,\"last_at\":1765499940000,\"count\":1},"
            + "{\"id\":3,\"kind\":\"call\",\"tool\":\"phone_click\",\"client_id\":\"client_9999999\","
            + "\"result\":\"not_sent\",\"error_code\":\"blocked_app\",\"at\":1765499880000,\"last_at\":1765499880000,\"count\":1},"
            + "{\"id\":2,\"kind\":\"pairing_failed\",\"at\":1765499820000,\"last_at\":1765499820000,\"count\":2},"
            + "{\"id\":1,\"kind\":\"paired\",\"detail\":\"read\",\"client_id\":\"client_0123456\",\"client_name\":\"Claude\","
            + "\"at\":1765499760000,\"last_at\":1765499760000,\"count\":1}]}";

    @Test
    public void recentActivity() throws Exception {
        java.util.TimeZone.setDefault(java.util.TimeZone.getTimeZone("UTC"));
        live();
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().answer("/control/pause", 200, "{\"ok\":true}")) {
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.refresh();
            tsfunnel.status("{\"paused\":false,\"client_count\":0,\"clients\":[],"
                    + "\"activity\":{\"last_at\":1765500540000,\"last_client\":\"Claude\"}}");
            s.showAll("live");
            ControlClient.pollControl(TestApp.app());
            s.then("tsfunnel reports a call").refresh().show("the latest call");

            s.tap("View").then("tsfunnel cannot be asked");
            writeActivity(log, "it says so, and there is nothing to clear");
            log.dialog().dismiss();

            tsfunnel.answer("/control/activity", 200, "{\"ok\":true,\"entries\":[]}");
            s.tap("View").then("the log is empty");
            writeActivity(log, "an empty log");
            log.dialog().dismiss();

            tsfunnel.answer("/control/activity", 200, ACTIVITY);
            s.tap("View").then("the log arrives");
            writeActivity(log, "the log");
            s.dismissDialog().show("clearing asks first");
            tsfunnel.answer("/control/activity-clear", 500, "{\"ok\":false,\"error\":\"persist_failed\"}");
            s.confirmDialog().then("tsfunnel cannot clear it").refresh().show("nothing changed");

            tsfunnel.answer("/control/activity-clear", 200, "{\"ok\":true}");
            s.tap("View").then("the log arrives").dismissDialog();
            s.confirmDialog().then("tsfunnel clears it").refresh().show("cleared");
            Golden.check("screen-home-activity", log.text());
        }
    }

    /** Closing the activity takes its dialogs along, and an answer that comes after that has nothing to change. */
    @Test
    public void recentActivityEndsWithTheScreen() throws Exception {
        live();
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().answer("/control/activity", 200, ACTIVITY)
                .answer("/control/activity-clear", 200, "{\"ok\":true}")) {
            ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).create();
            ReflectionHelpers.callInstanceMethod(c.get(), "showActivity");
            AlertDialog open = ShadowAlertDialog.getLatestAlertDialog();
            ReflectionHelpers.callInstanceMethod(c.get(), "clearActivity");
            assertTrue(open.isShowing());
            c.destroy();
            assertFalse(open.isShowing());
            TestApp.settle();
            assertFalse(open.isShowing());
        }
    }

    /** Android 11 and 12 (30 to 32) can capture the screen for a client but cannot keep one activity out of recents. */
    @Test
    @Config(sdk = {32, 33})
    public void theRecentsScreenShowsNoPictureOfTheApp() throws Exception {
        live();
        MainActivity a = Robolectric.buildActivity(MainActivity.class).create().get();
        int flags = a.getWindow().getAttributes().flags & android.view.WindowManager.LayoutParams.FLAG_SECURE;
        assertEquals(android.os.Build.VERSION.SDK_INT < 33, flags != 0);
    }

    /** Writes the rows of the open activity dialog, and checks that all of it is under the id remote readers skip. */
    private static void writeActivity(Transcript log, String title) {
        android.app.AlertDialog d = log.dialog();
        android.view.ViewGroup box = d.findViewById(R.id.activity_log);
        log.title(title);
        for (int i = 0; i < box.getChildCount(); i++) {
            android.view.View v = box.getChildAt(i);
            if (v.getVisibility() != android.view.View.VISIBLE) continue;
            if (v instanceof android.widget.TextView) {
                log.text("  " + ScreenDump.quote(((android.widget.TextView) v).getText()) + "\n");
                continue;
            }
            android.widget.ListAdapter rows = ((android.widget.ListView) v).getAdapter();
            for (int r = 0; r < rows.getCount(); r++) {
                android.view.ViewGroup row = (android.view.ViewGroup) rows.getView(r, null, box);
                android.widget.TextView what = (android.widget.TextView) row.getChildAt(0);
                android.widget.TextView meta = (android.widget.TextView) row.getChildAt(1);
                log.text("  " + ScreenDump.quote(what.getText()) + "\n    " + ScreenDump.quote(meta.getText()) + "\n");
            }
        }
        log.text("  Clear is " + (d.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).isEnabled() ? "on" : "off") + "\n");
    }
}
