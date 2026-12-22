package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Paint;
import android.os.SystemClock;
import java.time.Duration;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicInteger;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.Shadows;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;
import org.robolectric.shadows.ShadowSystemClock;

/** Waiting for the picture itself: wait_still in phone_screenshot and waitStill() in scripts. */
@RunWith(RobolectricTestRunner.class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = 33)
public class WaitStillTest {
    private static final String BANK = "com.x8bit.bitwarden";
    private Thread ticker;
    private volatile boolean ticking;
    private MovingService svc;

    /** What the screen shows at a time, and how often it was captured. */
    interface Picture { void draw(Bitmap b, long ms); }

    public static final class MovingService extends PhoneAccessibilityService {
        volatile Picture picture = (b, ms) -> { };
        volatile Runnable onCapture;
        volatile long begun;
        volatile int refusals;
        final AtomicInteger captures = new AtomicInteger();

        void show(String pkg) {
            A11y a = new A11y();
            a.app("App", Node.of(pkg, "View", 0, 0, 320, 470));
            Shadows.shadowOf(this).setWindows(a.service.getWindows());
            Shadows.shadowOf(this).setRootInActiveWindow(a.service.getRootInActiveWindow());
        }

        Bitmap frame() {
            Bitmap b = Bitmap.createBitmap(320, 470, Bitmap.Config.ARGB_8888);
            b.eraseColor(Color.WHITE);
            picture.draw(b, SystemClock.uptimeMillis() - begun);
            return b;
        }

        @Override Bitmap screenshotBitmap(ScreenshotResult screenshot, Screenshot shot) {
            android.hardware.HardwareBuffer hb = screenshot.getHardwareBuffer();
            if (hb != null) hb.close();
            return frame();
        }

        @Override public void takeScreenshot(int display, Executor executor, TakeScreenshotCallback callback) {
            captures.incrementAndGet();
            if (onCapture != null) onCapture.run();
            if (refusals > 0) {
                refusals--;
                executor.execute(() -> callback.onFailure(ERROR_TAKE_SCREENSHOT_INTERVAL_TIME_SHORT));
                return;
            }
            super.takeScreenshot(display, executor, callback);
        }
    }

    @Before public void start() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, BANK).commit();
        A11y.reset();
        svc = Robolectric.buildService(MovingService.class).create().get();
        PhoneAccessibilityService.instance = svc;
        svc.show("com.example.game");
        svc.begun = SystemClock.uptimeMillis();
        // Thread.sleep and uptimeMillis agree, as on a phone.
        ticking = true;
        ticker = new Thread(() -> {
            long last = System.nanoTime();
            while (ticking) {
                try {
                    Thread.sleep(5);
                } catch (InterruptedException e) {
                    return;
                }
                long ms = (System.nanoTime() - last) / 1_000_000L;
                last += ms * 1_000_000L;
                if (ms > 0) ShadowSystemClock.advanceBy(Duration.ofMillis(ms));
            }
        });
        ticker.setDaemon(true);
        ticker.start();
    }

    @After public void stop() throws Exception {
        ticking = false;
        ticker.join(1000);
        LegacyScreenCapture.setBackendForTest(null);
    }

    private JSONObject call(String action, JSONObject p) {
        return new RpcDispatcher(svc).dispatch(action, p, SystemClock.uptimeMillis() + 15000, "test", 0);
    }

    private JSONObject shot(String waitStill) throws Exception {
        return call("screenshot", new JSONObject().put("wait_still", new JSONObject(waitStill)));
    }

    private static void box(Bitmap b, int x, int y, int size, int color) {
        Paint p = new Paint();
        p.setColor(color);
        new android.graphics.Canvas(b).drawRect(x, y, x + size, y + size, p);
    }

    /** A card that moves for the given time and then lies still. */
    private static Picture movesFor(long until) {
        return (b, ms) -> box(b, (int) (Math.min(ms, until) / 10) % 250, 200, 60, Color.BLACK);
    }

    @Test public void withoutTheOptionOneCaptureIsTakenAtOnce() throws Exception {
        svc.picture = movesFor(60_000);
        JSONObject out = call("screenshot", new JSONObject());
        assertTrue(out.toString(), out.has("base64"));
        assertEquals(1, svc.captures.get());
        assertFalse(out.has("settled") || out.has("waited_ms"));
    }

    @Test public void aScreenshotRefusedForComingTooSoonIsTakenOnceMore() throws Exception {
        svc.refusals = 1;
        long start = SystemClock.uptimeMillis();
        JSONObject out = call("screenshot", new JSONObject());
        assertTrue(out.toString(), out.has("base64"));
        assertEquals(2, svc.captures.get());
        assertTrue("waits out Android's 333 ms", SystemClock.uptimeMillis() - start >= 340);

        // Once, not for as long as it takes.
        svc.captures.set(0);
        svc.refusals = 5;
        out = call("screenshot", new JSONObject());
        assertEquals(out.toString(), "screenshot_failed", out.optString("error_code"));
        assertEquals(2, svc.captures.get());
    }

    @Test public void aProtectedAppThatComesUpBeforeTheSecondTryStopsTheScreenshot() throws Exception {
        svc.refusals = 1;
        svc.onCapture = () -> svc.show(BANK);
        JSONObject out = call("screenshot", new JSONObject());
        assertEquals(out.toString(), "blocked_app", out.optString("error_code"));
        assertFalse(out.has("base64"));
        assertEquals(1, svc.captures.get());
    }

    @Test public void waitsForTheMotionToEndAndReturnsThatPicture() throws Exception {
        svc.picture = movesFor(1200);
        JSONObject out = shot("{}");
        assertTrue(out.toString(), out.has("base64"));
        assertTrue(out.getBoolean("settled"));
        long waited = out.getLong("waited_ms");
        assertTrue("waited " + waited, waited >= 1900 && waited < 4500);
    }

    @Test public void timeUpIsAnAnswerWithThePicture() throws Exception {
        svc.picture = movesFor(60_000);
        JSONObject out = shot("{\"timeout_ms\":1300}");
        assertTrue(out.toString(), out.has("base64"));
        assertFalse(out.getBoolean("settled"));
        assertFalse(out.has("error_code"));
        assertTrue(out.getDouble("changed_percent") > 0.2);
        assertTrue(out.getLong("waited_ms") < 3000);
    }

    @Test public void aRegionOrAToleranceLeavesAMovingBackgroundOut() throws Exception {
        svc.picture = movesFor(60_000); // Moves at y 200 to 260 of 470.
        JSONObject region = shot("{\"timeout_ms\":3000,\"region\":{\"x\":0,\"y\":0.7,\"width\":1,\"height\":0.3}}");
        assertTrue(region.toString(), region.getBoolean("settled"));
        JSONObject loose = shot("{\"timeout_ms\":3000,\"tolerance\":20}");
        assertTrue(loose.toString(), loose.getBoolean("settled"));
    }

    @Test public void theScriptWaitTakesNoPictureHome() throws Exception {
        // Less than the time between two captures, so the second one settles it.
        JSONObject out = call("wait_still", new JSONObject().put("quiet_ms", 300));
        assertTrue(out.toString(), out.getBoolean("settled"));
        assertFalse(out.has("base64"));
        assertEquals(2, out.getInt("frames"));
        assertEquals(2, svc.captures.get());
    }

    @Test public void aCaptureRefusedForComingTooSoonIsTriedAgain() throws Exception {
        svc.refusals = 2;
        JSONObject out = call("wait_still", new JSONObject());
        assertTrue(out.toString(), out.getBoolean("settled"));
    }

    @Test public void aProtectedAppOrAPauseEndsTheWait() throws Exception {
        svc.picture = movesFor(60_000);
        svc.onCapture = () -> { if (svc.captures.get() == 2) svc.show(BANK); };
        JSONObject out = shot("{}");
        assertEquals(out.toString(), "blocked_app", out.optString("error_code"));
        assertFalse(out.has("base64") || out.has("settled"));
        assertEquals(2, svc.captures.get());

        svc.show("com.example.game");
        svc.captures.set(0);
        svc.onCapture = () -> { if (svc.captures.get() == 2) TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit(); };
        out = call("wait_still", new JSONObject());
        assertEquals(out.toString(), "paused", out.optString("error_code"));
        assertEquals(2, svc.captures.get());
    }

    @Test public void badRequestsAreRefusedBeforeAnyCapture() throws Exception {
        for (String bad : new String[] {"{\"tolerance\":101}", "{\"tolerance\":\"1\"}", "{\"quiet_ms\":1.5}",
                "{\"timeout\":1}", "{\"region\":[0,0,1,1]}", "{\"region\":{\"x\":0,\"y\":0,\"width\":1}}",
                "{\"region\":{\"x\":0.5,\"y\":0,\"width\":0.6,\"height\":1}}",
                "{\"region\":{\"x\":0,\"y\":0,\"width\":0,\"height\":1}}",
                "{\"region\":{\"x\":10,\"y\":0,\"width\":100,\"height\":100}}"}) {
            assertEquals(bad, "invalid_args", shot(bad).optString("error_code"));
            assertEquals(bad, "invalid_args", call("wait_still", new JSONObject(bad)).optString("error_code"));
        }
        assertEquals("invalid_args", call("screenshot", new JSONObject().put("wait_still", true)).optString("error_code"));
        assertEquals("no_screenshot", call("screenshot", new JSONObject().put("wait_still", new JSONObject())
                .put("center_x", 1).put("center_y", 1).put("zoom", 2).put("coord_space", "screenshot")).optString("error_code"));
        assertEquals(0, svc.captures.get());
    }

    @Test @Config(sdk = 29) public void oldAndroidWaitsToo() throws Exception {
        LegacyScreenCapture.setBackendForTest(ctx -> svc.frame());
        svc.picture = movesFor(900);
        JSONObject out = shot("{\"timeout_ms\":8000}");
        assertTrue(out.toString(), out.has("base64"));
        assertTrue(out.getBoolean("settled"));
        assertTrue(call("wait_still", new JSONObject()).getBoolean("settled"));
    }
}
