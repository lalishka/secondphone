package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.graphics.Canvas;
import android.os.Looper;
import android.os.SystemClock;
import android.view.View;
import android.view.WindowManager;
import android.widget.TextView;
import java.time.Duration;
import java.util.List;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
public class ControlIndicatorTest {
    private PhoneAccessibilityService service;
    private BridgeService bridge;
    private RpcDispatcher rpc;
    private AgentOverlay overlay;

    @Before public void connect() {
        TestApp.reset();
        service = Robolectric.buildService(ControlScreenHoldTest.TestService.class).create().get();
        PhoneAccessibilityService.instance = service;
        overlay = new AgentOverlay(service);
        ReflectionHelpers.setField(service, "overlay", overlay);
        bridge = TestApp.service();
        TestApp.running(bridge);
        BridgeState.update(e -> {
            e.serviceRunning = true;
            e.connectedClients = List.of(new BridgeState.ConnectedClient("owner-id", "Muse", 1),
                    new BridgeState.ConnectedClient("another-id", "Pickle", 2));
        });
        bridge.updateStatus("Listening");
        rpc = new RpcDispatcher(service);
    }

    @After public void disconnect() {
        service.onDestroy();
        TestApp.settle();
        TestApp.running(null);
    }

    private Notification notification() {
        return shadowOf(service.getSystemService(NotificationManager.class)).getNotification(1);
    }

    private String title() {
        return notification().extras.getString(Notification.EXTRA_TITLE);
    }

    private void dispatch(String action, String id, String name, long ttl) throws Exception {
        JSONObject params = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, id);
        rpc.dispatch(action, params, SystemClock.uptimeMillis() + 3000, name, ttl);
        shadowOf(Looper.getMainLooper()).idle();
    }

    @Test public void statusFollowsAuthenticatedCallerEvenWithVisualsOff() throws Exception {
        Prefs.setShowOverlay(service, false);
        dispatch("get_tree", "owner-id", "owner-id", 2000);
        assertEquals("Muse is controlling", title());
        assertEquals("Listening", notification().extras.getString(Notification.EXTRA_TEXT));
        Notification first = notification();
        dispatch("get_tree", "owner-id", "", 2000);
        assertSame(first, notification());
        dispatch("release", "another-id", "", 0);
        assertEquals("Muse is controlling", title());
        dispatch("release", "owner-id", "", 0);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(4));
        assertEquals("SecondPhone", title());
        dispatch("get_tree", "unknown-id", "unknown-id", 500);
        assertEquals("Agent is controlling", title());
        dispatch("get_tree", "another-id", "  Pickle\n\u202e  ", 500);
        assertEquals("Pickle is controlling", title());
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(550));
        assertEquals("SecondPhone", title());
    }

    @Test public void interruptionClearsTheActiveOwner() throws Exception {
        dispatch("get_tree", "owner-id", "Muse", 30000);
        assertEquals("Muse is controlling", title());
        service.onInterrupt();
        shadowOf(Looper.getMainLooper()).idle();
        assertEquals("SecondPhone", title());
    }

    @Test @Config(qualifiers = "ko-rKR")
    public void privateNotificationActionOnlyPauses() throws Exception {
        dispatch("get_tree", "owner-id", "Muse", 2000);
        Notification n = notification();
        assertEquals("Muse 제어 중", title());
        assertEquals(1, n.actions.length);
        assertEquals("멈추기", n.actions[0].title.toString());
        PendingIntent pi = n.actions[0].actionIntent;
        Intent intent = shadowOf(pi).getSavedIntent();
        assertTrue(pi.isImmutable());
        assertEquals(BridgeService.class.getName(), intent.getComponent().getClassName());
        bridge.onStartCommand(intent, 0, 1);
        assertTrue(Prefs.isPaused(service));
        bridge.onStartCommand(intent, 0, 2);
        assertTrue(Prefs.isPaused(service));
        assertFalse(title().contains("Muse"));
        assertTrue(notification().actions == null || notification().actions.length == 0);
    }

    @Test public void onlyTheLabelTakesTouchesAndItUsesTheExistingPausePath() throws Exception {
        Prefs.setShowOverlay(service, true);
        dispatch("get_tree", "owner-id", "Muse", 10000);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(400));
        View glow = ReflectionHelpers.getField(overlay, "view");
        TextView label = ReflectionHelpers.getField(overlay, "pauseLabel");
        // Robolectric lays out service windows but doesn't schedule display frames.
        glow.draw(new Canvas());
        shadowOf(Looper.getMainLooper()).idle();
        WindowManager.LayoutParams full = (WindowManager.LayoutParams) glow.getLayoutParams();
        WindowManager.LayoutParams hit = (WindowManager.LayoutParams) label.getLayoutParams();
        assertTrue((full.flags & WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0);
        assertTrue((hit.flags & WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL) != 0);
        assertTrue((hit.flags & WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE) != 0);
        assertEquals(0, hit.flags & WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE);
        assertTrue(hit.width > 0 && hit.width < glow.getWidth());
        assertEquals(Math.round(48 * label.getResources().getDisplayMetrics().density), hit.height);
        assertEquals(View.VISIBLE, label.getVisibility());
        assertEquals(0, label.getScrollX());
        assertEquals(AgentOverlay.WINDOW_TITLE, hit.getTitle());
        assertTrue(label.getText().toString().contains("Muse"));
        assertNotNull(label.getCompoundDrawables()[0]);
        assertTrue(label.getContentDescription().toString().contains("Pause"));
        overlay.moveTo(hit.x + hit.width / 2, hit.y + hit.height / 2);
        assertEquals(View.INVISIBLE, label.getVisibility());
        assertFalse(Prefs.isPaused(service));
        glow.draw(new Canvas());
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(350));
        glow.draw(new Canvas());
        assertEquals(View.VISIBLE, label.getVisibility());
        overlay.suppressForScreenshot(true);
        assertEquals(View.INVISIBLE, label.getVisibility());
        assertEquals(View.INVISIBLE, glow.getVisibility());
        overlay.suppressForScreenshot(false);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(60));
        glow.draw(new Canvas());
        assertEquals(View.VISIBLE, label.getVisibility());
        assertTrue(label.performClick());
        assertTrue(Prefs.isPaused(service));
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse(glow.isAttachedToWindow());
        assertFalse(label.isAttachedToWindow());
        assertEquals("SecondPhone", title());
    }
}
