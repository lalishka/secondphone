package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;
import static org.robolectric.Shadows.shadowOf;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Bitmap;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import java.nio.ByteBuffer;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;

/** Legacy (SDK &lt; 30) MediaProjection screenshot facade, with a fake frame source. */
@RunWith(RobolectricTestRunner.class)
public class LegacyScreenCaptureTest {
    private int guardChecks;
    private boolean guardFails;

    private final LegacyScreenCapture.Guards guards = () -> {
        guardChecks++;
        if (guardFails) throw BridgeException.guarded("protected_ui", "blocked");
    };

    @Before
    public void setUp() {
        TestApp.reset();
        guardChecks = 0;
        guardFails = false;
    }

    @After
    public void tearDown() {
        LegacyScreenCapture.setBackendForTest(null);
        LegacyScreenCapture.release(TestApp.app());
        LegacyScreenCapture.cancelConsent(0);
    }

    @Test
    @Config(sdk = 29)
    public void postCaptureGuardFailureRecyclesAndRefuses() throws Exception {
        Bitmap[] made = new Bitmap[1];
        LegacyScreenCapture.setBackendForTest(ctx -> {
            made[0] = Bitmap.createBitmap(4, 3, Bitmap.Config.ARGB_8888);
            // The screen turns protected while the frame is being taken:
            // the pre-capture check passed, the post-capture one must not.
            guardFails = true;
            return made[0];
        });
        try {
            LegacyScreenCapture.capture(TestApp.app(), guards);
            fail("expected protected_ui");
        } catch (BridgeException e) {
            assertEquals("protected_ui", e.code);
        }
        assertEquals(2, guardChecks);
        assertNotNull(made[0]);
        assertTrue(made[0].isRecycled());
    }

    @Test
    @Config(sdk = 29)
    public void releaseDuringCaptureRecyclesAndRefuses() throws Exception {
        Bitmap[] made = new Bitmap[1];
        LegacyScreenCapture.setBackendForTest(ctx -> {
            made[0] = Bitmap.createBitmap(4, 3, Bitmap.Config.ARGB_8888);
            // Pause/revoke lands mid-capture: the generation moves on.
            LegacyScreenCapture.release(TestApp.app());
            return made[0];
        });
        try {
            LegacyScreenCapture.capture(TestApp.app(), guards);
            fail("expected refusal after release");
        } catch (BridgeException e) {
            assertEquals("protected_ui", e.code);
        }
        assertTrue(made[0].isRecycled());
    }

    @Test
    @Config(sdk = 29)
    public void consentPendingSurvivesReleaseAndBlocksRemoteActions() throws Exception {
        long gen = LegacyScreenCapture.beginConsent();
        assertTrue(LegacyScreenCapture.consentPending());
        // onInterrupt/release must not clear a dialog still on screen.
        LegacyScreenCapture.release(TestApp.app());
        assertTrue(LegacyScreenCapture.consentPending());
        assertFalse(LegacyScreenCapture.ready());

        Bridge bridge = new Bridge(new Transcript());
        for (String[] call : new String[][] {
                {"open_app", "{\"package\":\"com.example\"}"},
                {"open_url", "{\"url\":\"https://example.com\"}"},
                {"list_apps", "{}"},
                {"get_tree", "{}"},
                {"find", "{\"text\":\"Allow\"}"},
                {"read_list", "{}"},
                {"click", "{\"x\":1,\"y\":1}"},
                {"global_action", "{\"action\":\"back\"}"},
        }) {
            JSONObject out = bridge.dispatch(call[0], call[1]);
            assertEquals(call[0], "protected_ui", out.optString("error_code"));
        }
        // Status still answers, and reports consent not granted.
        JSONObject status = bridge.dispatch("status", "{}");
        assertEquals("not_granted", status.optString("screenshot_consent"));

        LegacyScreenCapture.cancelConsent(gen);
        assertFalse(LegacyScreenCapture.consentPending());
    }

    @Test
    @Config(sdk = 29)
    public void grantingConsentWhilePausedStartsNothing() {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        LegacyScreenCapture.beginConsent();
        boolean ok = LegacyScreenCapture.onConsentResult(
                TestApp.app(), Activity.RESULT_OK, new Intent());
        assertFalse(ok);
        assertFalse(LegacyScreenCapture.ready());
        assertFalse(LegacyScreenCapture.consentPending());
        assertNull(shadowOf(TestApp.app()).getNextStartedService());
    }

    @Test
    @Config(sdk = {26, 27, 29})
    public void mainActivityShowsLegacyScreenshotButton() {
        MainActivity activity = Robolectric.buildActivity(MainActivity.class).create().get();
        assertNotNull(findButton(activity.getWindow().getDecorView(),
                activity.getString(R.string.legacy_screenshot_enable)));
    }

    @Test
    @Config(sdk = {26, 27, 29})
    public void legacyScreenshotSucceedsAndIdsArePerCaller() throws Exception {
        TestApp.reset();
        A11y.reset();
        A11y a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        a.app("Canvas", Node.of("example.canvas", "View", 0, 0, 320, 470));
        LegacyScreenCapture.setBackendForTest(ctx ->
                Bitmap.createBitmap(320, 470, Bitmap.Config.ARGB_8888));
        JSONObject first = a.service.takeLegacyScreenshotBase64(
                new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "caller-a"));
        JSONObject second = a.service.takeLegacyScreenshotBase64(
                new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "caller-b"));
        assertTrue(first.has("base64"));
        assertTrue(second.has("base64"));
        assertFalse(first.getString("screenshot_id")
                .equals(second.getString("screenshot_id")));
    }

    @Test
    @Config(sdk = {26, 27, 29})
    public void legacyScreenshotGuardRefusal() throws Exception {
        TestApp.reset();
        A11y.reset();
        A11y a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        a.app("SecondPhone", Node.of(BridgeService.PACKAGE, "View", 0, 0, 320, 470));
        LegacyScreenCapture.setBackendForTest(ctx ->
                Bitmap.createBitmap(320, 470, Bitmap.Config.ARGB_8888));
        try {
            a.service.takeLegacyScreenshotBase64(new JSONObject());
            fail("expected protected_ui");
        } catch (BridgeException e) {
            assertEquals("protected_ui", e.code);
        }
    }

    @Test
    @Config(sdk = 29)
    public void releaseWhileConsentCompletingLeavesReadyFalse() throws Exception {
        LegacyScreenCapture.beginConsent();
        boolean[] ok = {true};
        Thread t = new Thread(() -> ok[0] = LegacyScreenCapture.onConsentResult(
                TestApp.app(), Activity.RESULT_OK, new Intent()));
        t.start();
        // Wait until the capture service start is recorded; the consent
        // thread is then parked on the foreground latch.
        long deadline = System.currentTimeMillis() + 5000;
        while (shadowOf(TestApp.app()).getNextStartedService() == null) {
            assertTrue(System.currentTimeMillis() < deadline);
            Thread.sleep(10);
        }
        LegacyScreenCapture.release(TestApp.app());
        // Creating the service counts the foreground latch down.
        Robolectric.buildService(LegacyCaptureService.class).create();
        t.join(5000);
        assertFalse(t.isAlive());
        assertFalse(ok[0]);
        assertFalse(BridgeState.get().legacyScreenshotReady);
        assertFalse(LegacyScreenCapture.ready());
    }

    private static Button findButton(View root, String text) {
        if (root instanceof Button && text.contentEquals(((Button) root).getText())) {
            return (Button) root;
        }
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                Button found = findButton(group.getChildAt(i), text);
                if (found != null) return found;
            }
        }
        return null;
    }

    // ---- bitmapFrom stride/padding validation ----
    // Image/Plane have package-private constructors, so tests drive the
    // plane-data core bitmapFrom delegates to.

    @Test
    @Config(sdk = 29)
    public void bitmapFromCropsRowPadding() throws Exception {
        // 2x2 RGBA with one padding pixel per row: rowStride 12, pixelStride 4.
        Bitmap out = LegacyScreenCapture.bitmapFromPlane(
                ByteBuffer.allocate(12 * 2), 4, 12, 2, 2);
        assertEquals(2, out.getWidth());
        assertEquals(2, out.getHeight());
        out.recycle();
        // No padding: rowStride == pixelStride * width.
        // Padding on every row but the last: buffer is rowStride*(h-1)+tight row.
        Bitmap lastRowTight = LegacyScreenCapture.bitmapFromPlane(
                ByteBuffer.allocate(12 + 8), 4, 12, 2, 2);
        assertEquals(2, lastRowTight.getWidth());
        lastRowTight.recycle();
        Bitmap tight = LegacyScreenCapture.bitmapFromPlane(
                ByteBuffer.allocate(8 * 2), 4, 8, 2, 2);
        assertEquals(2, tight.getWidth());
        tight.recycle();
    }
}
