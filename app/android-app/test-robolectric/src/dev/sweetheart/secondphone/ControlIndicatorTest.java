package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.os.Looper;
import android.os.SystemClock;
import android.view.SurfaceControl;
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
import org.robolectric.annotation.Implementation;
import org.robolectric.annotation.Implements;
import org.robolectric.annotation.RealObject;
import org.robolectric.annotation.GraphicsMode;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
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

    @Test public void remoteResumeIsAttributedAndIdempotent() throws Exception {
        BridgeService.setPaused(service, true);
        JSONObject params = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "owner-id");
        assertEquals("invalid_args", rpc.dispatch("resume", new JSONObject(params.toString()).put("caller_name", "fake"),
                SystemClock.uptimeMillis() + 3000, "Muse", 0).optString("error_code"));
        assertTrue(Prefs.isPaused(service));
        JSONObject result = rpc.dispatch("resume", params, SystemClock.uptimeMillis() + 3000, "Muse", 0);
        assertTrue(result.getBoolean("ok"));
        assertFalse(Prefs.isPaused(service));
        NotificationManager nm = service.getSystemService(NotificationManager.class);
        Notification notice = shadowOf(nm).getNotification(5);
        assertTrue(notice.extras.getString(Notification.EXTRA_TEXT).contains("Muse"));
        nm.cancel(5);
        assertTrue(rpc.dispatch("resume", params, SystemClock.uptimeMillis() + 3000, "Muse", 0).getBoolean("ok"));
        assertNull(shadowOf(nm).getNotification(5));
    }

    @Test public void onlyShellCanResumeThroughContentProvider() {
        BridgeService.setPaused(service, true);
        android.net.Uri uri = android.net.Uri.parse("content://dev.sweetheart.secondphone.resume");
        android.content.ContentResolver resolver = service.getContentResolver();
        try {
            org.robolectric.shadows.ShadowBinder.setCallingUid(10123);
            assertThrows(SecurityException.class, () -> resolver.call(uri, "resume", null, null));
            assertTrue(Prefs.isPaused(service));
            org.robolectric.shadows.ShadowBinder.setCallingUid(2000);
            assertThrows(IllegalArgumentException.class, () -> resolver.call(uri, "revoke", null, null));
            assertTrue(Prefs.isPaused(service));
            assertTrue(resolver.call(uri, "resume", null, null).getBoolean("ok"));
            assertFalse(Prefs.isPaused(service));
            assertTrue(resolver.call(uri, "resume", null, null).getBoolean("ok"));
        } finally {
            org.robolectric.shadows.ShadowBinder.setCallingUid(android.os.Process.myUid());
        }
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

    private TextView showLabel() throws Exception {
        Prefs.setShowOverlay(service, true);
        dispatch("get_tree", "owner-id", "Muse", 10000);
        drawAfter(400);
        return ReflectionHelpers.getField(overlay, "pauseLabel");
    }

    private void drawAfter(int ms) {
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(ms));
        View glow = ReflectionHelpers.getField(overlay, "view");
        glow.draw(new Canvas());
        shadowOf(Looper.getMainLooper()).idle();
    }

    @Test @Config(qualifiers = "ko-rKR")
    public void localizedPillSitsJustBelowTopInsetAndLeavesTheKeypadClear() throws Exception {
        TextView label = showLabel();
        View glow = ReflectionHelpers.getField(overlay, "view");
        WindowManager.LayoutParams hit = (WindowManager.LayoutParams) label.getLayoutParams();
        float density = label.getResources().getDisplayMetrics().density;
        float top = ReflectionHelpers.getField(glow, "insetTop");
        assertEquals(glow.getWidth(), hit.x * 2 + hit.width, 1);
        assertTrue(hit.y >= top && hit.y <= top + 6 * density);
        assertEquals(12 * density, label.getTextSize(), 0.5f);
        assertEquals("Muse 제어 중", label.getText().toString());
        assertTrue(label.getContentDescription().toString().contains("멈추기"));
        int y = hit.y;
        overlay.moveTo(glow.getWidth() / 2, glow.getHeight() - hit.height);
        drawAfter(400);
        assertEquals(y, hit.y);
        assertEquals(View.VISIBLE, label.getVisibility());
    }

    @Test public void glassKeepsWhiteTextReadableOnLightAndDarkApps() throws Exception {
        TextView label = showLabel();
        GradientDrawable glass = (GradientDrawable) ((RippleDrawable) label.getBackground()).getDrawable(0);
        int fill = glass.getColor().getDefaultColor();
        assertEquals(Color.BLACK, fill | 0xff000000);
        assertTrue(Color.alpha(fill) >= 0.55 * 255 && Color.alpha(fill) <= 0.65 * 255);
        assertEquals(Color.WHITE, label.getCurrentTextColor());
        assertEquals(1f, label.getAlpha(), 0f);
        for (int base : new int[] {Color.WHITE, Color.BLACK, 0xff1c2330}) {
            float transmission = 1f - Color.alpha(fill) / 255f;
            int bg = Color.rgb(Math.round(Color.red(base) * transmission),
                    Math.round(Color.green(base) * transmission), Math.round(Color.blue(base) * transmission));
            double contrast = (Color.luminance(label.getCurrentTextColor()) + .05) / (Color.luminance(bg) + .05);
            assertTrue("Text contrast " + contrast, contrast >= 4.5);
        }
    }

    @Test public void compactWindowKeepsPauseAndExpandsOnEveryNewAction() throws Exception {
        TextView label = showLabel();
        WindowManager.LayoutParams hit = (WindowManager.LayoutParams) label.getLayoutParams();
        int expanded = hit.width;
        int top = hit.y;
        drawAfter(2500);
        assertEquals(expanded, hit.width);
        long restart = SystemClock.uptimeMillis();
        dispatch("get_tree", "owner-id", "Muse", 10000);
        // Dispatch and drawing also advance Robolectric's clock.
        drawAfter((int) (restart + 2900 - SystemClock.uptimeMillis()));
        assertEquals(expanded, hit.width);
        drawAfter((int) (restart + 3000 - SystemClock.uptimeMillis()));
        assertEquals("", label.getText().toString());
        assertTrue(hit.width > 0 && hit.width < expanded);
        assertEquals(top, hit.y);
        assertEquals(View.VISIBLE, label.getVisibility());
        assertNotNull(label.getCompoundDrawables()[0]);
        assertNotNull(label.getCompoundDrawables()[2]);
        assertTrue(label.getContentDescription().toString().contains("Muse is controlling"));
        assertTrue(label.getContentDescription().toString().contains("Pause"));
        assertEquals("Muse is controlling", title());
        dispatch("get_tree", "owner-id", "Muse", 10000);
        drawAfter(16);
        assertEquals("Muse is controlling", label.getText().toString());
        assertEquals(expanded, hit.width);
        drawAfter(3000);
        assertTrue(hit.width < expanded);
        label.performClick();
        assertFalse(Prefs.isPaused(service));
        assertTrue(label.performLongClick());
        assertTrue(Prefs.isPaused(service));
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse(label.isAttachedToWindow());
        BridgeService.setPaused(service, false);
        assertFalse(Prefs.isPaused(service));
        dispatch("get_tree", "another-id", "Pickle", 10000);
        drawAfter(400);
        assertEquals("Pickle is controlling", label.getText().toString());
    }

    @Test public void whileFramesAreComparedNothingMovesButPauseStaysUsable() throws Exception {
        // Also when the wait is the first thing the agent does: the button still comes up.
        Prefs.setShowOverlay(service, true);
        overlay.onActionStart("Muse", "wait_still");
        overlay.setCalm(true);
        drawAfter(100);
        TextView label = ReflectionHelpers.getField(overlay, "pauseLabel");
        assertEquals(View.VISIBLE, label.getVisibility());
        overlay.moveTo(100, 200);
        View glow = ReflectionHelpers.getField(overlay, "view");
        Bitmap pixels = Bitmap.createBitmap(glow.getWidth(), glow.getHeight(), Bitmap.Config.ARGB_8888);
        Bitmap empty = Bitmap.createBitmap(glow.getWidth(), glow.getHeight(), Bitmap.Config.ARGB_8888);
        for (int i = 0; i < 3; i++) drawAfter(200);
        glow.draw(new Canvas(pixels));
        assertTrue("neither glow nor cursor", pixels.sameAs(empty));
        overlay.setCalm(false);
        drawAfter(400);
        glow.draw(new Canvas(pixels));
        assertFalse(pixels.sameAs(empty));
        overlay.setCalm(true);
        drawAfter(100);
        assertTrue(label.performLongClick());
        assertTrue(Prefs.isPaused(service));
    }

    private static void assertBlank(View glow) {
        Bitmap pixels = Bitmap.createBitmap(glow.getWidth(), glow.getHeight(), Bitmap.Config.ARGB_8888);
        Bitmap empty = Bitmap.createBitmap(glow.getWidth(), glow.getHeight(), Bitmap.Config.ARGB_8888);
        glow.draw(new Canvas(pixels));
        assertTrue("neither glow nor cursor", pixels.sameAs(empty));
    }

    /** The transactions a window has handed over and what waits until the display shows them, in order. */
    @Implements(SurfaceControl.Transaction.class)
    public static class DisplayReports {
        static final List<Runnable> waiting = new java.util.concurrent.CopyOnWriteArrayList<>();

        @Implementation(minSdk = 31)
        protected SurfaceControl.Transaction addTransactionCommittedListener(
                java.util.concurrent.Executor executor, SurfaceControl.TransactionCommittedListener listener) {
            waiting.add(() -> executor.execute(listener::onTransactionCommitted));
            return realTransaction;
        }

        @RealObject private SurfaceControl.Transaction realTransaction;
    }

    /** Runs what waits for the next frame of this window, as the renderer does once it has handed that frame over. */
    private static void frameIsHandedOver(View window) {
        List<Runnable> waiting = ReflectionHelpers.callInstanceMethod(window.getViewTreeObserver(), "captureFrameCommitCallbacks");
        if (waiting != null) waiting.forEach(Runnable::run);
    }

    /** The main thread keeps running and frames keep coming, for as long as the capture may take to go on. */
    private static void framesPass(Thread capture, int frames) throws Exception {
        for (int i = 0; i < frames && capture.isAlive(); i++) {
            shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(16));
            capture.join(10);
        }
    }

    @Test @Config(shadows = DisplayReports.class)
    public void theCaptureWaitsUntilTheDisplayShowsBothEmptyFrames() throws Exception {
        DisplayReports.waiting.clear();
        TextView label = showLabel();
        View glow = ReflectionHelpers.getField(overlay, "view");
        AgentOverlay.Hidden[] hidden = new AgentOverlay.Hidden[1];
        Thread capture = new Thread(() -> hidden[0] = overlay.suppressForScreenshot(true));
        capture.start();
        framesPass(capture, 5);
        assertBlank(glow);
        assertEquals(0f, label.getAlpha(), 0f);
        // Handed over is not shown: on a Galaxy S20 the old glow was still in captures taken two frames later.
        frameIsHandedOver(glow);
        frameIsHandedOver(label);
        framesPass(capture, 10);
        assertTrue("waits for the display, not for a number of frames", capture.isAlive());
        assertEquals("both windows", 2, DisplayReports.waiting.size());
        DisplayReports.waiting.get(0).run();
        framesPass(capture, 5);
        assertTrue("one window is still up", capture.isAlive());
        DisplayReports.waiting.get(1).run();
        framesPass(capture, 10);
        assertFalse("goes on once both are gone", capture.isAlive());
        assertEquals("displayed", hidden[0].how);
    }

    @Test @Config(sdk = 29)
    public void beforeAndroid12TheCaptureWaitsForTheFramesToBeHandedOver() throws Exception {
        TextView label = showLabel();
        View glow = ReflectionHelpers.getField(overlay, "view");
        AgentOverlay.Hidden[] hidden = new AgentOverlay.Hidden[1];
        Thread capture = new Thread(() -> hidden[0] = overlay.suppressForScreenshot(true));
        capture.start();
        framesPass(capture, 5);
        assertBlank(glow);
        frameIsHandedOver(glow);
        framesPass(capture, 5);
        assertTrue("the button is still up", capture.isAlive());
        frameIsHandedOver(label);
        framesPass(capture, 10);
        assertFalse("goes on once both are gone", capture.isAlive());
        assertEquals("drawn", hidden[0].how);
    }

    @Test @Config(shadows = DisplayReports.class)
    public void aDisplayThatShowsNoFramesHoldsTheCaptureUpOnlyBriefly() throws Exception {
        showLabel();
        AgentOverlay.Hidden[] hidden = new AgentOverlay.Hidden[1];
        Thread capture = new Thread(() -> hidden[0] = overlay.suppressForScreenshot(true));
        capture.start();
        long end = System.nanoTime() + 3_000_000_000L;
        while (capture.isAlive() && System.nanoTime() < end) {
            shadowOf(Looper.getMainLooper()).idle();
            capture.join(10);
        }
        assertFalse(capture.isAlive());
        assertEquals("timeout", hidden[0].how);
        assertTrue(hidden[0].waitedMs >= 0);
    }

    @Test public void coralDotPulsesWithoutDimmingTheText() throws Exception {
        TextView label = showLabel();
        android.graphics.drawable.Drawable dot = label.getCompoundDrawables()[2];
        assertTrue(dot instanceof GradientDrawable);
        assertEquals(0xffff6b57, ((GradientDrawable) dot).getColor().getDefaultColor());
        int alpha = dot.getAlpha();
        drawAfter(600);
        assertNotEquals(alpha, dot.getAlpha());
        assertTrue(dot.getAlpha() > 128 && label.getAlpha() == 1f);
    }

    @Test public void expandedButtonCannotInterceptAGestureStartingInItsNewBounds() throws Exception {
        TextView label = showLabel();
        WindowManager.LayoutParams hit = (WindowManager.LayoutParams) label.getLayoutParams();
        int x = hit.x + 2;
        int y = hit.y + hit.height / 2;
        drawAfter(3000);
        assertTrue(hit.x > x);
        overlay.onActionStart("Muse", "tap");
        shadowOf(Looper.getMainLooper()).idle();
        overlay.moveTo(x, y);
        drawAfter(30);
        assertEquals(View.INVISIBLE, label.getVisibility());
        overlay.onActionEnd(10000);
        drawAfter(350);
        assertEquals(View.VISIBLE, label.getVisibility());
        assertFalse(Prefs.isPaused(service));
    }

    @Test
    public void coralFadesWithinTwoDpAndLeavesTheInteriorTransparent() throws Exception {
        showLabel();
        View glow = ReflectionHelpers.getField(overlay, "view");
        Bitmap pixels = Bitmap.createBitmap(glow.getWidth(), glow.getHeight(), Bitmap.Config.ARGB_8888);
        for (int i = 0; i < 3; i++) drawAfter(100);
        glow.draw(new Canvas(pixels));
        int mid = glow.getHeight() / 2;
        int outer = pixels.getPixel(0, mid);
        int dp = Math.round(glow.getResources().getDisplayMetrics().density);
        assertTrue(Color.red(outer) > Color.green(outer));
        assertTrue(Color.alpha(outer) > Color.alpha(pixels.getPixel(dp, mid)));
        assertTrue(Color.alpha(pixels.getPixel(dp, mid)) > 0);
        assertEquals(0, Color.alpha(pixels.getPixel(dp * 2, mid)));
        assertEquals(0, Color.alpha(pixels.getPixel(glow.getWidth() / 2, mid)));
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
        assertEquals(Math.round(28 * label.getResources().getDisplayMetrics().density), hit.height);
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
        assertEquals("nothing of the button is drawn", 0f, label.getAlpha(), 0f);
        assertBlank(glow);
        overlay.suppressForScreenshot(false);
        assertEquals(1f, label.getAlpha(), 0f);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(60));
        glow.draw(new Canvas());
        assertEquals(View.VISIBLE, label.getVisibility());
        label.performClick();
        assertFalse(Prefs.isPaused(service));
        assertTrue(label.performLongClick());
        assertTrue(Prefs.isPaused(service));
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse(glow.isAttachedToWindow());
        assertFalse(label.isAttachedToWindow());
        assertEquals("SecondPhone", title());
    }
}
