package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;
import static org.robolectric.Shadows.shadowOf;

import android.content.ComponentName;
import android.content.Intent;
import android.content.IntentFilter;
import android.graphics.Rect;
import android.os.SystemClock;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityWindowInfo;
import java.time.Duration;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowSystemClock;

/**
 * Settle latency, structural stability under continuous content churn, settle
 * mode controls (normal / fast / none), open_url return_tree:false, and cursor
 * glide / recheckScreen invariants.
 */
@RunWith(RobolectricTestRunner.class)
public class SettleLatencyTest {
    private static final String APP = "com.example.live";
    private Thread ticker;
    private volatile boolean ticking;
    private volatile Runnable onTick;

    @Before
    public void freshInstall() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        A11y.reset();
        ShadowSystemClock.advanceBy(Duration.ofSeconds(5));
        onTick = null;
        // Keep ShadowSystemClock advancing 1:1 with wall time (matching a real
        // device) so Thread.sleep(ms) and SystemClock.uptimeMillis() agree.
        ticking = true;
        ticker = new Thread(() -> {
            long lastNs = System.nanoTime();
            while (ticking) {
                try {
                    Thread.sleep(10);
                } catch (InterruptedException e) {
                    return;
                }
                long nowNs = System.nanoTime();
                long deltaMs = (nowNs - lastNs) / 1_000_000L;
                if (deltaMs > 0) {
                    lastNs += deltaMs * 1_000_000L;
                    ShadowSystemClock.advanceBy(Duration.ofMillis(deltaMs));
                }
                Runnable hook = onTick;
                if (hook != null) hook.run();
            }
        });
        ticker.setDaemon(true);
        ticker.start();
    }

    @After
    public void stopTicker() throws Exception {
        onTick = null;
        ticking = false;
        ticker.join(1000);
    }

    private static Node buttonScreen(String label, int top) {
        Node btn = Node.of(APP, "android.widget.Button", 20, top, 200, top + 60).click().text(label);
        return Node.of(APP, "android.widget.FrameLayout", 0, 0, 320, 470).add(btn);
    }

    private static AccessibilityEvent contentEvent() {
        AccessibilityEvent ev = AccessibilityEvent.obtain(AccessibilityEvent.TYPE_WINDOW_CONTENT_CHANGED);
        ev.setPackageName(APP);
        ev.setContentChangeTypes(AccessibilityEvent.CONTENT_CHANGE_TYPE_TEXT);
        return ev;
    }

    private static AccessibilityEvent paneAppearedEvent() {
        AccessibilityEvent ev = AccessibilityEvent.obtain(AccessibilityEvent.TYPE_WINDOW_CONTENT_CHANGED);
        ev.setPackageName(APP);
        ev.setContentChangeTypes(AccessibilityEvent.CONTENT_CHANGE_TYPE_PANE_APPEARED);
        return ev;
    }

    @Test
    public void continuousContentChurnExitsAtStructuralStabilityInsteadOfFullBudget() throws Exception {
        A11y a = new A11y();
        a.app("Live", buttonScreen("Start", 100));
        // Emit content-only updates every 25ms (like a timer/spinner/live feed).
        onTick = () -> a.service.onAccessibilityEvent(contentEvent());

        long t0 = SystemClock.uptimeMillis();
        JSONObject out = new JSONObject();
        a.service.finishAction(out, a.service.snapshot(), t0, new JSONObject());
        long normalElapsed = SystemClock.uptimeMillis() - t0;
        assertTrue("normal mode returns screen", out.has("screen"));
        assertTrue("normal mode under churn should exit well below 1.4s (was " + normalElapsed + "ms)",
                normalElapsed < 900);

        long t1 = SystemClock.uptimeMillis();
        JSONObject fastOut = new JSONObject();
        a.service.finishAction(fastOut, a.service.snapshot(), t1, new JSONObject("{\"settle\":\"fast\"}"));
        long fastElapsed = SystemClock.uptimeMillis() - t1;
        assertTrue("fast mode returns screen", fastOut.has("screen"));
        assertTrue("fast mode under churn should exit quickly (was " + fastElapsed + "ms)",
                fastElapsed < 500);
        assertTrue("fast mode (" + fastElapsed + "ms) should be faster than normal (" + normalElapsed + "ms)",
                fastElapsed < normalElapsed);

        long t2 = SystemClock.uptimeMillis();
        JSONObject noneOut = new JSONObject();
        a.service.finishAction(noneOut, a.service.snapshot(), t2, new JSONObject("{\"settle\":\"none\"}"));
        long noneElapsed = SystemClock.uptimeMillis() - t2;
        assertTrue("none mode returns screen", noneOut.has("screen"));
        assertTrue("none mode should not wait (was " + noneElapsed + "ms)", noneElapsed < 100);
    }

    @Test
    public void movingWindowAndPaneTransitionStillWaitUntilSettled() throws Exception {
        A11y a = new A11y();
        Node root = buttonScreen("Sheet", 100);
        // Start with the active window sliding in from off-screen (left = -40).
        AccessibilityWindowInfo win = a.window(
                AccessibilityWindowInfo.TYPE_APPLICATION, "Live", new Rect(-40, 0, 280, 470), root);
        shadowOf(win).setActive(true);
        shadowOf(win).setFocused(true);
        shadowOf(a.service).setRootInActiveWindow(root.info);

        long startAt = SystemClock.uptimeMillis();
        AtomicBoolean settled = new AtomicBoolean(false);
        onTick = () -> {
            if (!settled.get() && SystemClock.uptimeMillis() - startAt >= 300) {
                shadowOf(win).setBoundsInScreen(new Rect(0, 0, 320, 470));
                a.service.onAccessibilityEvent(paneAppearedEvent());
                settled.set(true);
            }
        };

        JSONObject out = new JSONObject();
        a.service.finishAction(out, a.service.snapshot(), startAt, new JSONObject());
        long elapsed = SystemClock.uptimeMillis() - startAt;
        assertTrue("must wait until window finishes sliding in", settled.get());
        assertTrue("must wait past pane appearance quiet window (was " + elapsed + "ms)", elapsed >= 450);
        assertTrue(out.has("screen"));
    }

    private static final String BROWSER = "com.example.browser";
    private static final String CHAT = "com.example.chat";

    /** A phone whose https links open in a browser, with a chat app next to it that opens chat: links. */
    private RpcDispatcher linkPhone(A11y a) throws Exception {
        ComponentName browser = new ComponentName(BROWSER, BROWSER + ".Main");
        shadowOf(TestApp.app().getPackageManager()).addActivityIfNotPresent(browser);
        IntentFilter view = new IntentFilter(Intent.ACTION_VIEW);
        view.addCategory(Intent.CATEGORY_DEFAULT);
        view.addCategory(Intent.CATEGORY_BROWSABLE);
        view.addDataScheme("https");
        shadowOf(TestApp.app().getPackageManager()).addIntentFilterForActivity(browser, view);
        ComponentName chat = new ComponentName(CHAT, CHAT + ".Main");
        shadowOf(TestApp.app().getPackageManager()).addActivityIfNotPresent(chat);
        IntentFilter main = new IntentFilter(Intent.ACTION_MAIN);
        main.addCategory(Intent.CATEGORY_LAUNCHER);
        shadowOf(TestApp.app().getPackageManager()).addIntentFilterForActivity(chat, main);
        IntentFilter own = new IntentFilter(Intent.ACTION_VIEW);
        own.addCategory(Intent.CATEGORY_DEFAULT);
        own.addCategory(Intent.CATEGORY_BROWSABLE);
        own.addDataScheme("chat");
        shadowOf(TestApp.app().getPackageManager()).addIntentFilterForActivity(chat, own);
        PhoneAccessibilityService.instance = a.service;
        return new RpcDispatcher(TestApp.app());
    }

    /** Puts pkg in a window of its own on the screen, or nothing at all, as between two apps. */
    private static void show(A11y a, String pkg) {
        a.clear();
        if (pkg == null) return;
        a.app(pkg, Node.of(pkg, "android.widget.FrameLayout", 0, 0, 320, 470));
    }

    private static JSONObject send(RpcDispatcher rpc, String action, String params, long budgetMs) throws Exception {
        return rpc.dispatch(action, new JSONObject(params), SystemClock.uptimeMillis() + budgetMs, "test", 0);
    }

    @Test
    public void openUrlRefusesAWaitItCannotKeepBeforeOpeningTheLink() throws Exception {
        A11y a = new A11y();
        RpcDispatcher rpc = linkPhone(a);
        show(a, APP);
        String[][] refused = {
            {"\"wait_package\":\"  \"", "invalid_args"},
            {"\"timeout_ms\":500", "invalid_args"},
            {"\"wait_package\":\"" + CHAT + "\",\"timeout_ms\":\"soon\"", "invalid_args"},
            {"\"wait_package\":\"com.example.missing\"", "app_not_found"},
            // Installed, but nothing phone_list_apps would show: the answer must not tell them apart.
            {"\"wait_package\":\"" + BROWSER + "\"", "app_not_found"},
            {"\"wait_package\":\"com.x8bit.bitwarden\"", "blocked_app"},
        };
        for (String[] c : refused) {
            JSONObject r = send(rpc, "open_url", "{\"url\":\"https://chat.example.com/room\"," + c[0] + "}", 15_000);
            assertEquals(c[0] + ": " + r, c[1], r.optString("error_code"));
            assertEquals(c[0] + ": " + r, BridgeException.NOT_SENT, r.optString("outcome"));
        }
        assertEquals("nothing was opened", null, shadowOf(TestApp.app()).getNextStartedActivity());
    }

    @Test
    public void invalidSettleRejectedBeforeSideEffect() throws Exception {
        A11y a = new A11y();
        AtomicInteger clicks = new AtomicInteger();
        Node btn = Node.of(APP, "android.widget.Button", 20, 100, 200, 160).click().text("Go");
        shadowOf(btn.info).setOnPerformActionListener((action, args) -> {
            clicks.incrementAndGet();
            return true;
        });
        a.app("Live", Node.of(APP, "android.widget.FrameLayout", 0, 0, 320, 470).add(btn));
        PhoneAccessibilityService.instance = a.service;
        RpcDispatcher rpc = new RpcDispatcher(TestApp.app());

        for (String action : new String[] {"click", "type", "scroll", "global_action", "open_app", "open_url", "read_list"}) {
            JSONObject p = new JSONObject().put("settle", "turbo");
            if ("click".equals(action)) p.put("text", "Go");
            if ("type".equals(action)) p.put("text", "hi");
            if ("global_action".equals(action)) p.put("action", "back");
            if ("open_app".equals(action)) p.put("app", "Shop");
            if ("open_url".equals(action)) p.put("url", "https://example.com");
            JSONObject r = rpc.dispatch(action, p, SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(action + ": " + r, "invalid_args", r.optString("error_code"));
            assertEquals(action + ": " + r, BridgeException.NOT_SENT, r.optString("outcome"));
        }
        assertEquals("invalid settle must never send the click", 0, clicks.get());

        for (String action : new String[] {"get_tree", "find", "wait"}) {
            JSONObject p = new JSONObject().put("settle", 42);
            if ("find".equals(action) || "wait".equals(action)) p.put("text", "Go");
            JSONObject r = rpc.dispatch(action, p, SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(action + ": " + r, "invalid_args", r.optString("error_code"));
        }
    }

    @Test
    public void clickRechecksPauseAndGuardBeforeDispatchAcrossAllSettleModes() throws Exception {
        A11y a = new A11y();
        AtomicInteger clicks = new AtomicInteger();
        Node btn = Node.of(APP, "android.widget.Button", 20, 100, 200, 160).click().text("Pay");
        shadowOf(btn.info).setOnPerformActionListener((action, args) -> {
            clicks.incrementAndGet();
            return true;
        });
        a.app("Live", Node.of(APP, "android.widget.FrameLayout", 0, 0, 320, 470).add(btn));

        // Simulate SecondPhone being paused after initial RPC dispatch but before
        // input delivery: click() must refuse in normal, fast and none modes.
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        for (String mode : new String[] {"normal", "fast", "none"}) {
            try {
                a.service.click(new JSONObject().put("text", "Pay").put("settle", mode));
                fail("click(settle=" + mode + ") must refuse when paused before delivery");
            } catch (BridgeException e) {
                assertEquals(mode, "paused", e.code);
                assertEquals(mode, BridgeException.NOT_SENT, e.outcome);
            }
        }
        assertEquals("no click may be delivered while paused", 0, clicks.get());

        // Same when a protected app window appears before input delivery.
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, false)
                .putBoolean(Prefs.KEY_SENSITIVE_GUARD, true).commit();
        a.window(AccessibilityWindowInfo.TYPE_APPLICATION, "Vault", new Rect(0, 300, 320, 470),
                Node.of("com.x8bit.bitwarden", "android.widget.FrameLayout", 0, 300, 320, 470));
        for (String mode : new String[] {"normal", "fast", "none"}) {
            try {
                a.service.click(new JSONObject().put("text", "Pay").put("settle", mode));
                fail("click(settle=" + mode + ") must refuse when protected app is on screen");
            } catch (BridgeException e) {
                assertEquals(mode, "blocked_app", e.code);
                assertEquals(mode, BridgeException.NOT_SENT, e.outcome);
            }
        }
        assertEquals("no click may be delivered over a protected app", 0, clicks.get());
    }
}
