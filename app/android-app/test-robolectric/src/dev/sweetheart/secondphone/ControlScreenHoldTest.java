package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import java.time.Duration;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowPowerManager;

@RunWith(RobolectricTestRunner.class)
public class ControlScreenHoldTest {
    // Exercise the leased control dispatcher with synthetic inputs and windows.
    public static class TestService extends PhoneAccessibilityService {
        Runnable duringControl = () -> {};
        String failure;

        @Override
        public JSONObject performGlobal(JSONObject params) throws Exception {
            duringControl.run();
            if (failure != null) throw BridgeException.notSent(failure, "Input rejected.");
            return new JSONObject().put("outcome", BridgeException.SENT);
        }

        @Override
        public JSONObject getTree(JSONObject params) {
            return new JSONObject();
        }
    }

    private TestService service;
    private RpcDispatcher rpc;

    @Before
    public void connect() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        ShadowPowerManager.clearWakeLocks();
        service = Robolectric.buildService(TestService.class).create().get();
        PhoneAccessibilityService.instance = service;
        BridgeState.update(e -> e.serviceRunning = true);
        shadowOf(service.getSystemService(PowerManager.class)).setIsInteractive(true);
        Prefs.setShowOverlay(service, false);
        rpc = new RpcDispatcher(service);
    }

    @After
    public void disconnect() {
        service.onDestroy();
        ShadowPowerManager.clearWakeLocks();
    }

    private JSONObject release(String callerId) throws Exception {
        return rpc.dispatch("release", new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, callerId),
                SystemClock.uptimeMillis() + 3_000, "client", 0);
    }

    private void call(String action, long leaseMs) throws Exception {
        JSONObject params = new JSONObject().put("action", "home").put(RpcDispatcher.PARAM_CALLER_ID, "client_a");
        JSONObject result = rpc.dispatch(action, params, SystemClock.uptimeMillis() + 5_000, "client", leaseMs);
        if ("global_action".equals(action)) assertEquals(BridgeException.SENT, result.optString("outcome"));
    }

    private static boolean held() {
        PowerManager.WakeLock lock = ShadowPowerManager.getLatestWakeLock();
        return lock != null && lock.isHeld();
    }

    @Test
    public void onlyControlsRenewAndTheLeaseHasAHardLimit() throws Exception {
        call("get_tree", 30_000);
        call("global_action", 0);
        assertFalse(held());
        call("global_action", 30_000);
        assertTrue(held());
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(20));
        call("global_action", Long.MAX_VALUE);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(15));
        assertTrue(held());
        call("get_tree", 30_000);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(16));
        assertFalse(held());
    }

    @Test
    public void pauseReleasesAnActiveControl() throws Exception {
        try (FakeTsfunnel server = new FakeTsfunnel()) {
            server.status("{\"paused\":true,\"client_count\":0}");
            call("global_action", 30_000);
            assertTrue(held());
            BridgeService.setPaused(service, true);
            assertFalse(held());
            TestApp.settle();
        }
    }

    @Test
    public void revokingOneOrAllClientsReleasesTheHold() throws Exception {
        try (FakeTsfunnel server = new FakeTsfunnel()) {
            server.answer("/control/revoke", 200, "{\"ok\":true}");
            server.answer("/control/revoke_all", 200, "{\"ok\":true,\"revoked_clients\":1}");
            call("global_action", 30_000);
            assertTrue(held());
            assertTrue(ControlClient.revokeClient(TestApp.app(), "client"));
            assertFalse(held());
            call("global_action", 30_000);
            assertTrue(held());
            assertEquals(1, ControlClient.revokeAll(TestApp.app()));
            assertFalse(held());
        }
    }
}
