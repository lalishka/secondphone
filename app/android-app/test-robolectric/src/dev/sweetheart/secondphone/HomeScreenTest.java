package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;

import android.os.SystemClock;
import java.util.Arrays;
import java.util.Collections;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;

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

    /** Android 11 and 12 (30 to 32) can capture the screen for a client but cannot keep one activity out of recents. */
    @Test
    @Config(sdk = {32, 33})
    public void theRecentsScreenShowsNoPictureOfTheApp() throws Exception {
        live();
        MainActivity a = Robolectric.buildActivity(MainActivity.class).create().get();
        int flags = a.getWindow().getAttributes().flags & android.view.WindowManager.LayoutParams.FLAG_SECURE;
        assertEquals(android.os.Build.VERSION.SDK_INT < 33, flags != 0);
    }
}
