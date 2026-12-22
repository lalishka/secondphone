package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.Rect;
import android.os.SystemClock;
import android.util.Base64;
import android.view.accessibility.AccessibilityWindowInfo;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;

@RunWith(RobolectricTestRunner.class)
public class ScreenshotTest {
    @Test public void geometryUsesFinalImagePixels() throws Exception {
        int[] size = {1080, 2401};
        for (int[] spec : new int[][] {{1,240,40}, {360,360,50}, {540,540,50},
                {720,720,80}, {1080,1080,100}, {1400,1080,100}}) {
            Screenshot shot = Screenshot.create(size[0], size[1], new JSONObject().put("grid", true).put("max_width", spec[0]), null);
            assertEquals(spec[1], shot.width);
            assertEquals(spec[2], shot.step);
            assertArrayEquals(new int[] {0, 0}, shot.map(0, 0));
            int[] last = shot.map(shot.width - 1, shot.height - 1);
            assertTrue(last[0] < size[0] && last[1] < size[1]);
            assertEquals("out_of_bounds", assertThrows(BridgeException.class,
                    () -> shot.map(shot.width, 0)).code);
            assertEquals("out_of_bounds", assertThrows(BridgeException.class,
                    () -> shot.map(0, -1)).code);
            assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                    () -> shot.checkSize(2401, 1080)).code);
        }
        Screenshot landscape = Screenshot.create(2401, 1080, new JSONObject(), null);
        assertEquals(720, landscape.width);
        assertEquals(324, landscape.height);
        assertArrayEquals(new int[] {500, 333}, landscape.map(150, 100));
        Screenshot portraitDefault = Screenshot.create(1080, 2400, new JSONObject().put("grid", true), null);
        assertEquals(720, portraitDefault.width);
        assertEquals(1600, portraitDefault.height);
        assertEquals(80, portraitDefault.step);
    }

    @Test @GraphicsMode(GraphicsMode.Mode.NATIVE)
    public void actualJpegHasContrastOnLightAndDarkBackgrounds() throws Exception {
        for (int color : new int[] {Color.BLACK, Color.WHITE}) {
            for (int width : new int[] {240, 540, 1080}) {
                Bitmap source = Bitmap.createBitmap(540, 960, Bitmap.Config.ARGB_8888);
                source.eraseColor(color);
                JSONObject args = new JSONObject().put("max_width", width);
                int quality = width == 240 ? 30 : width == 540 ? 75 : 95;
                JSONObject plain = Screenshot.create(540, 960, args, null).encode(source, quality);
                assertFalse(plain.has("grid") || plain.has("grid_step"));
                Screenshot shot = Screenshot.create(540, 960, args.put("grid", true), null);
                JSONObject marked = shot.encode(source, quality);
                assertTrue(marked.getBoolean("grid"));
                assertEquals(shot.step, marked.getInt("grid_step"));
                assertFalse(source.isRecycled());
                byte[] jpeg = Base64.decode(marked.getString("base64"), Base64.DEFAULT);
                Bitmap image = BitmapFactory.decodeByteArray(jpeg, 0, jpeg.length);
                assertEquals(shot.width, image.getWidth());
                assertEquals(shot.height, image.getHeight());
                int x = shot.step, y = shot.step * 2 + 20;
                int bg = Color.red(image.getPixel(x + 15, y));
                int contrast = 0;
                for (int dx = -1; dx <= 1; dx++) {
                    contrast = Math.max(contrast, Math.abs(Color.red(image.getPixel(x + dx, y)) - bg));
                }
                assertTrue("edge contrast " + contrast, contrast > 20);
                source.recycle();
                image.recycle();
            }
        }
    }

    private static JSONObject crop(int x, int y, int width, int height) throws Exception {
        return new JSONObject().put("x", x).put("y", y).put("width", width).put("height", height);
    }

    @Test public void zoomMapsNestedRegionsAndLastPixel() throws Exception {
        Screenshot full = Screenshot.create(1080, 2400, new JSONObject().put("max_width", 540), null);
        JSONObject args = new JSONObject().put("grid_step", 10).put("max_width", 600)
                .put("crop", crop(440, 1100, 100, 100).put("coord_space", "screenshot"));
        Screenshot zoom = Screenshot.create(1080, 2400, args, full);
        assertEquals(10, zoom.step);
        assertEquals(600, zoom.width);
        assertEquals(600, zoom.height);
        assertArrayEquals(new int[] {880, 2200}, zoom.map(0, 0));
        assertArrayEquals(new int[] {980, 2300}, zoom.map(300, 300));
        assertArrayEquals(new int[] {1079, 2399}, zoom.map(599, 599));
        assertEquals("out_of_bounds", assertThrows(BridgeException.class, () -> zoom.map(600, 0)).code);
        args.put("crop", crop(2, 2, 2, 2).put("coord_space", "screenshot"));
        Screenshot nested = Screenshot.create(1080, 2400, args, zoom);
        assertArrayEquals(new int[] {880, 2200}, nested.map(0, 0));
        assertArrayEquals(new int[] {881, 2201}, nested.map(599, 599));
        args.put("crop", crop(250, 235, 10, 20));
        Screenshot absolute = Screenshot.create(1080, 2400, args, nested);
        assertArrayEquals(new int[] {255, 245}, absolute.map(300, 600));
        assertEquals(1200, absolute.height);
        assertEquals(0, Screenshot.create(1080, 2400, new JSONObject(), absolute).step);
    }

    @Test public void boundsAndClientOwnership() throws Exception {
        JSONObject options = new JSONObject().put("crop", crop(1079, 0, 1, 2400)).put("max_width", 1080);
        Screenshot narrow = Screenshot.create(1080, 2400, options, null);
        assertEquals(2400, narrow.height);
        assertEquals(1, narrow.width);
        assertArrayEquals(new int[] {1079, 2399}, narrow.map(0, 2399));
        options.put("crop", crop(0, 0, 1, 1).put("coord_space", "screenshot"));
        assertEquals("no_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(1080, 2400, options, null)).code);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(2400, 1080, options, narrow)).code);
        options.put(RpcDispatcher.PARAM_CALLER_ID, "other");
        assertEquals("no_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(1080, 2400, options, narrow)).code);
    }

    @Test public void olderImageIsRejectedEvenWhenTheCoordinatesStillFit() throws Exception {
        JSONObject args = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "owner");
        Screenshot full = Screenshot.create(1080, 2400, args, null);
        JSONObject rect = crop(140, 660, 140, 140).put("coord_space", "screenshot")
                .put("screenshot_id", full.id);
        Screenshot zoom = Screenshot.create(1080, 2400, args.put("crop", rect), full);
        assertNotEquals(full.id, zoom.id);
        assertEquals(full.width, zoom.width);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(1080, 2400, args, zoom)).code);
        JSONObject point = new JSONObject().put("x", 450).put("y", 170)
                .put(RpcDispatcher.PARAM_CALLER_ID, "owner").put("screenshot_id", full.id);
        assertEquals("invalid_args", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(zoom, point, point, 1080, 2400)).code);
        point.put("coord_space", "screenshot");
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(zoom, point, point, 1080, 2400)).code);
        point.put("screenshot_id", zoom.id);
        assertSame(zoom, Screenshot.forCoordinates(zoom, point, point, 1080, 2400));
        point.put(RpcDispatcher.PARAM_CALLER_ID, "other");
        assertEquals("no_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(zoom, point, point, 1080, 2400)).code);
    }

    @Test public void swipeAndClickRejectMissingOrInvalidImageReferences() throws Exception {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        A11y.reset();
        A11y a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        a.app("Canvas", Node.of("example.canvas", "View", 0, 0, 320, 470));
        RpcDispatcher rpc = new RpcDispatcher(a.service);
        JSONObject args = new JSONObject().put("coord_space", "screenshot").put("return_tree", false);
        JSONObject swipe = new JSONObject(args.toString()).put("x1", 5).put("y1", 6).put("x2", 50).put("y2", 60);
        JSONObject click = new JSONObject(args.toString()).put("x", 5).put("y", 6);
        for (String action : new String[]{"click", "scroll"}) {
            JSONObject request = action.equals("click") ? click : swipe;
            for (String space : new String[]{"screenshot", "typo", "screen"}) {
                request.put("coord_space", space).put("screenshot_id", "missing");
                JSONObject out = rpc.dispatch(action, request, SystemClock.uptimeMillis() + 5000, "test", 0);
                assertEquals(out.toString(), "not_sent", out.optString("outcome"));
                assertEquals("screenshot".equals(space) ? "no_screenshot" : "invalid_args", out.getString("error_code"));
            }
        }
        assertTrue(org.robolectric.Shadows.shadowOf(a.service).getGesturesDispatched().isEmpty());
    }

    @Test public void optionalNullValuesBehaveLikeOmittedFields() throws Exception {
        JSONObject options = new JSONObject().put("grid", JSONObject.NULL)
                .put("crop", JSONObject.NULL).put("grid_step", JSONObject.NULL);
        Screenshot plain = Screenshot.create(1080, 2400, options, null);
        assertEquals(0, plain.step);
        assertEquals(720, plain.width);
        assertEquals(1600, plain.height);
        assertEquals(20, Screenshot.create(1080, 2400, options.put("grid_step", 20), null).step);
    }

    @Test public void rejectsMalformedRequestsBeforeCapture() throws Exception {
        for (JSONObject bad : new JSONObject[] {
                new JSONObject().put("grid_step", 9), new JSONObject().put("grid_step", 201),
                new JSONObject().put("grid_step", 10.5), new JSONObject().put("grid_step", "20"),
                new JSONObject().put("grid_step", 20).put("grid", false),
                new JSONObject().put("crop", "bad"), new JSONObject().put("crop", new JSONObject()),
                new JSONObject().put("crop", crop(-1, 0, 1, 1)),
                new JSONObject().put("crop", crop(0, 0, 0, 1)),
                new JSONObject().put("crop", crop(900, 0, Integer.MAX_VALUE, 55)),
                new JSONObject().put("crop", crop(0, 2399, 10, 2)),
                new JSONObject().put("crop", crop(0, 0, 1, 1).put("coord_space", "bogus"))}) {
            assertEquals("invalid_args", assertThrows(BridgeException.class,
                    () -> Screenshot.create(1080, 2400, bad, null)).code);
        }
    }

    @Test @GraphicsMode(GraphicsMode.Mode.NATIVE)
    public void croppedJpegContainsOnlyTheRegionAndLabelsUseImagePixels() throws Exception {
        Bitmap source = Bitmap.createBitmap(320, 480, Bitmap.Config.ARGB_8888);
        source.eraseColor(Color.RED);
        android.graphics.Paint paint = new android.graphics.Paint();
        paint.setColor(Color.BLUE);
        new android.graphics.Canvas(source).drawRect(120, 300, 200, 340, paint);
        JSONObject args = new JSONObject().put("crop", crop(120, 300, 80, 40)).put("max_width", 480);
        for (int step : new int[] {0, 10, 20, 50, 100}) {
            if (step > 0) args.put("grid_step", step);
            Screenshot zoom = Screenshot.create(320, 480, args, null);
            JSONObject result = zoom.encode(source, 95);
            assertEquals(zoom.id, result.getString("screenshot_id"));
            assertEquals(120, result.getJSONObject("crop").getInt("x"));
            assertEquals("screen", result.getJSONObject("crop").getString("coord_space"));
            assertEquals(step, result.optInt("grid_step", 0));
            byte[] data = Base64.decode(result.getString("base64"), Base64.DEFAULT);
            Bitmap image = BitmapFactory.decodeByteArray(data, 0, data.length);
            assertEquals(480, image.getWidth());
            assertEquals(240, image.getHeight());
            assertTrue(Color.blue(image.getPixel(235, 115)) > 200);
            if (step > 0) assertTrue(Color.red(image.getPixel(step, 115)) > 40);
            assertEquals(Color.BLUE, source.getPixel(125, 310));
            image.recycle();
        }
        source.recycle();
    }

    @Test public void gridCannotBypassScreenGuards() throws Exception {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        A11y.reset();
        A11y a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        for (String pkg : new String[] {BridgeService.PACKAGE, "com.x8bit.bitwarden"}) {
            a.clear().app("Protected", Node.of(pkg, "View", 0, 0, 320, 400));
            JSONObject result = new RpcDispatcher(a.service).dispatch("screenshot", new JSONObject().put("grid_step", 10)
                    .put("crop", crop(15, 30, 40, 40)), SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(pkg.equals(BridgeService.PACKAGE) ? "protected_ui" : "blocked_app", result.getString("error_code"));
            assertFalse(result.has("base64"));
        }
    }

    private static final String WALLET = "com.x8bit.bitwarden";

    /** A home screen with a protected app's small handle on it, at the given height. */
    private static A11y homeWithHandle(int top) {
        A11y a = new A11y();
        a.window(-1, "Card 1234", new Rect(110, top, 210, top + 15), Node.of(WALLET, "View", 110, top, 210, top + 15)
                .add(Node.of(WALLET, "View", 110, top, 210, top + 15).text("Card 1234")));
        a.app("Home", Node.of("com.example.home", "View", 0, 0, 320, 470));
        return a;
    }

    /** Takes white screenshots; the screen can change while one is taken. */
    public static final class WhiteScreenService extends PhoneAccessibilityService {
        A11y after;

        void show(A11y screen) {
            org.robolectric.Shadows.shadowOf(this).setWindows(screen.service.getWindows());
            org.robolectric.Shadows.shadowOf(this).setRootInActiveWindow(screen.service.getRootInActiveWindow());
        }

        @Override Bitmap screenshotBitmap(ScreenshotResult screenshot, Screenshot shot) {
            android.hardware.HardwareBuffer hb = screenshot.getHardwareBuffer();
            if (hb != null) hb.close();
            return white();
        }

        @Override public void takeScreenshot(int display, java.util.concurrent.Executor executor, TakeScreenshotCallback callback) {
            if (after != null) show(after);
            super.takeScreenshot(display, executor, callback);
        }
    }

    private static Bitmap white() {
        Bitmap b = Bitmap.createBitmap(320, 470, Bitmap.Config.ARGB_8888);
        b.eraseColor(Color.WHITE);
        return b;
    }

    private static Bitmap jpeg(JSONObject shot) throws Exception {
        assertTrue(shot.toString(), shot.has("base64"));
        byte[] data = Base64.decode(shot.getString("base64"), Base64.DEFAULT);
        return BitmapFactory.decodeByteArray(data, 0, data.length);
    }

    private static void guardWallet() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, WALLET).commit();
        A11y.reset();
    }

    @Test @Config(sdk = 33) @GraphicsMode(GraphicsMode.Mode.NATIVE)
    public void aProtectedAppsSmallHandleIsBlackedOut() throws Exception {
        guardWallet();
        WhiteScreenService svc = org.robolectric.Robolectric.buildService(WhiteScreenService.class).create().get();
        PhoneAccessibilityService.instance = svc;
        RpcDispatcher rpc = new RpcDispatcher(svc);
        svc.show(homeWithHandle(440));
        JSONObject shot = rpc.dispatch("screenshot", new JSONObject().put("max_width", 320).put("quality", 95),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(shot.toString(), 1, shot.optInt("masked_protected"));
        assertFalse(shot.toString().contains("1234"));
        Bitmap image = jpeg(shot);
        for (int[] in : new int[][] {{111, 441}, {160, 447}, {208, 453}}) {
            assertTrue(Color.red(image.getPixel(in[0], in[1])) < 40);
        }
        for (int[] out : new int[][] {{160, 420}, {90, 447}, {230, 447}, {10, 10}}) {
            assertTrue(Color.red(image.getPixel(out[0], out[1])) > 215);
        }

        // A crop of just the handle shows nothing of it either.
        JSONObject crop = rpc.dispatch("screenshot", new JSONObject().put("crop", crop(110, 440, 100, 15)),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        Bitmap only = jpeg(crop);
        assertTrue(Color.red(only.getPixel(only.getWidth() / 2, only.getHeight() / 2)) < 40);

        // Moving while the frame is taken: black from where it was to where it is.
        svc.after = homeWithHandle(400);
        // The same window at another height, and the same home window under it.
        for (int i = 0; i < 2; i++) {
            org.robolectric.Shadows.shadowOf(svc.after.service.getWindows().get(i)).setId(svc.getWindows().get(i).getId());
        }
        Bitmap moved = jpeg(rpc.dispatch("screenshot", new JSONObject().put("max_width", 320),
                SystemClock.uptimeMillis() + 5000, "test", 0));
        for (int y : new int[] {402, 425, 452}) assertTrue(Color.red(moved.getPixel(160, y)) < 40);
        assertTrue(Color.red(moved.getPixel(160, 380)) > 215);

        // Without a handle nothing is painted; a protected app that comes up meanwhile stops the picture.
        A11y plain = new A11y();
        plain.app("Home", Node.of("com.example.home", "View", 0, 0, 320, 470));
        svc.after = null;
        svc.show(plain);
        JSONObject clean = rpc.dispatch("screenshot", new JSONObject(), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertTrue(clean.has("base64"));
        assertFalse(clean.has("masked_protected"));
        svc.after = new A11y();
        svc.after.app("Wallet", Node.of(WALLET, "View", 0, 0, 320, 470));
        JSONObject refused = rpc.dispatch("screenshot", new JSONObject(), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("blocked_app", refused.optString("error_code"));
        assertFalse(refused.has("base64"));
    }

    @Test @Config(sdk = 29) @GraphicsMode(GraphicsMode.Mode.NATIVE)
    public void aHandleIsBlackedOutOnOldAndroidToo() throws Exception {
        guardWallet();
        A11y a = homeWithHandle(440);
        PhoneAccessibilityService.instance = a.service;
        LegacyScreenCapture.setBackendForTest(ctx -> white());
        try {
            JSONObject shot = a.service.takeLegacyScreenshotBase64(new JSONObject().put("max_width", 320));
            assertEquals(1, shot.optInt("masked_protected"));
            Bitmap image = jpeg(shot);
            assertTrue(Color.red(image.getPixel(160, 447)) < 40);
            assertTrue(Color.red(image.getPixel(160, 420)) > 215);
        } finally {
            LegacyScreenCapture.setBackendForTest(null);
        }
    }

    private static JSONObject zoom(int x, int y, double factor) throws Exception {
        return new JSONObject().put("center_x", x).put("center_y", y).put("zoom", factor);
    }

    @Test public void zoomCenterTracksLastJpegAndClampsInsideTheSource() throws Exception {
        Screenshot full = Screenshot.create(1080, 2400, new JSONObject().put("max_width", 540), null);
        JSONObject opts = zoom(270, 600, 2).put("coord_space", "screenshot")
                .put("screenshot_id", full.id).put("grid_step", 25).put("max_width", 540);
        Screenshot middle = Screenshot.create(1080, 2400, opts, full);
        assertEquals(25, middle.step);
        assertArrayEquals(new int[]{270, 600}, middle.map(0, 0));
        assertArrayEquals(new int[]{540, 1200}, middle.map(270, 600));
        assertArrayEquals(new int[]{809, 1799}, middle.map(539, 1199));

        opts.put("center_x", 539).put("center_y", 1199);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(1080, 2400, opts, middle)).code);
        opts.put("screenshot_id", middle.id);
        Screenshot edge = Screenshot.create(1080, 2400, opts, middle);
        assertArrayEquals(new int[]{540, 1200}, edge.map(0, 0));
        assertArrayEquals(new int[]{809, 1799}, edge.map(539, 1199));
        opts.put(RpcDispatcher.PARAM_CALLER_ID, "other");
        assertEquals("no_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.create(1080, 2400, opts, middle)).code);
        Screenshot absolute = Screenshot.create(1080, 2400, zoom(0, 0, 2.5).put("max_width", 540), edge);
        assertArrayEquals(new int[]{0, 0}, absolute.map(0, 0));
        assertArrayEquals(new int[]{431, 959}, absolute.map(539, 1199));
    }

    @Test public void contextChangesInvalidateScreenshotCoordinates() throws Exception {
        Screenshot.ScreenContext initial = new Screenshot.ScreenContext(1080, 2400, 0, "com.app.one", 10);
        JSONObject meta = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "c1");
        Screenshot shot = Screenshot.create(initial, meta, null);

        JSONObject coords = new JSONObject()
                .put(RpcDispatcher.PARAM_CALLER_ID, "c1")
                .put("coord_space", "screenshot")
                .put("screenshot_id", shot.id);
        // Same context passes.
        assertSame(shot, Screenshot.forCoordinates(shot, coords, coords, initial));
        // 180-degree rotation keeps width/height identical but invalidates coordinates.
        Screenshot.ScreenContext flipped180 = new Screenshot.ScreenContext(1080, 2400, 2, "com.app.one", 10);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(shot, coords, coords, flipped180)).code);
        // Foreground app switch invalidates coordinates.
        Screenshot.ScreenContext otherApp = new Screenshot.ScreenContext(1080, 2400, 0, "com.app.two", 10);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(shot, coords, coords, otherApp)).code);
        // Active window switch (dialog / popup) invalidates coordinates.
        Screenshot.ScreenContext otherWindow = new Screenshot.ScreenContext(1080, 2400, 0, "com.app.one", 11);
        assertEquals("stale_screenshot", assertThrows(BridgeException.class,
                () -> Screenshot.forCoordinates(shot, coords, coords, otherWindow)).code);
    }

    @Test public void encodeIncludesRotationAndPackage() throws Exception {
        Bitmap source = Bitmap.createBitmap(320, 480, Bitmap.Config.ARGB_8888);
        Screenshot.ScreenContext ctx = new Screenshot.ScreenContext(320, 480, 1, "example.canvas", 7);
        Screenshot shot = Screenshot.create(ctx, new JSONObject(), null);
        JSONObject out = shot.encode(source, 75);
        assertEquals(90, out.getInt("rotation"));
        assertEquals("example.canvas", out.getString("package"));
        source.recycle();
    }

    @Test public void zoomHandlesOnePixelAndRejectsIncompleteOrConflictingArguments() throws Exception {
        Screenshot one = Screenshot.create(1080, 2400, new JSONObject().put("crop", crop(9, 52, 1, 1)), null);
        Screenshot again = Screenshot.create(1080, 2400, zoom(1, 1, 16).put("coord_space", "screenshot"), one);
        assertArrayEquals(new int[]{9, 52}, again.map(0, 0));
        for (JSONObject bad : new JSONObject[]{
                zoom(20, 10, 0.99), zoom(20, 10, 17), zoom(-1, 10, 2), zoom(1080, 10, 2),
                zoom(0, 2400, 2), zoom(5, 5, 2).put("center_y", 1.5), zoom(5, 5, 2).put("zoom", "2"),
                zoom(5, 5, 2).put("crop", crop(0, 0, 10, 10)), new JSONObject().put("zoom", 2),
                new JSONObject().put("center_x", 5).put("center_y", 5)}) {
            assertEquals("invalid_args", assertThrows(BridgeException.class,
                    () -> Screenshot.create(1080, 2400, bad, null)).code);
        }
    }
}
