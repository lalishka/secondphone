package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.graphics.PathMeasure;
import android.graphics.Rect;
import android.os.SystemClock;
import android.text.InputType;
import android.view.KeyEvent;
import android.view.accessibility.AccessibilityWindowInfo;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.SurroundingText;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import android.view.accessibility.AccessibilityNodeInfo;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;
import org.robolectric.shadows.ShadowAccessibilityService;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
public class GesturesAndKeysTest {
    private static final String APP = "example.canvas";
    private A11y a;
    private RpcDispatcher rpc;

    private static class KeyConnection implements ImeEditor.Connection {
        final List<KeyEvent> events = new ArrayList<>();
        int selectAlls;

        public SurroundingText read(int limit) { return new SurroundingText("abc", 3, 3, 0); }
        public void selectAll() { selectAlls++; }
        public void select(int start, int end) {}
        public void commit(String text) {}
        public void submit(int action) {}
        public void sendKey(KeyEvent event) { events.add(event); }
    }

    @After public void still() { LiveNodes.now = null; }

    @Before public void setup() {
        TestApp.reset();
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        A11y.reset();
        a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        rpc = new RpcDispatcher(a.service);
    }

    /** Runs one RPC on a worker thread and completes each dispatched gesture on demand. */
    private JSONObject runWithGestures(String action, JSONObject params, int expectedDispatches,
            boolean failSecondDispatch) throws Exception {
        FutureTask<JSONObject> task = new FutureTask<>(
                () -> rpc.dispatch(action, params, SystemClock.uptimeMillis() + 5000, "test", 0));
        Thread t = new Thread(task);
        t.start();
        ShadowAccessibilityService shadow = shadowOf(a.service);
        int completed = 0;
        long end = System.currentTimeMillis() + 4000;
        while (completed < expectedDispatches && System.currentTimeMillis() < end) {
            List<ShadowAccessibilityService.GestureDispatch> list = shadow.getGesturesDispatched();
            if (list.size() > completed) {
                ShadowAccessibilityService.GestureDispatch d = list.get(completed);
                completed++;
                if (failSecondDispatch && completed == 1) {
                    shadow.setCanDispatchGestures(false);
                }
                d.callback().onCompleted(d.description());
            } else {
                Thread.sleep(5);
            }
        }
        return task.get(5, TimeUnit.SECONDS);
    }

    private static float[] pathEnd(GestureDescription.StrokeDescription s, boolean end) {
        PathMeasure pm = new PathMeasure(s.getPath(), false);
        float[] pos = new float[2];
        if (pm.getLength() == 0f) {
            android.graphics.RectF bounds = new android.graphics.RectF();
            s.getPath().computeBounds(bounds, true);
            pos[0] = bounds.left;
            pos[1] = bounds.top;
            return pos;
        }
        pm.getPosTan(end ? pm.getLength() : 0f, pos, null);
        return pos;
    }

    @Test public void dragImmediateAndLongPressContinuedStroke() throws Exception {
        Node item1 = Node.of(APP, "TextView", 20, 40, 280, 100).text("First");
        Node item2 = Node.of(APP, "TextView", 20, 220, 280, 280).text("Third");
        a.app("List", Node.of(APP, "RecyclerView", 0, 0, 320, 470).add(item1).add(item2));

        // 1. Immediate drag (hold_ms = 0): single stroke.
        JSONObject immediate = runWithGestures("drag", new JSONObject()
                .put("x1", 50).put("y1", 70).put("x2", 250).put("y2", 70)
                .put("hold_ms", 0).put("duration_ms", 250).put("return_tree", false), 1, false);
        assertEquals(immediate.toString(), "sent", immediate.getString("outcome"));
        assertEquals("gesture_drag", immediate.getString("method"));
        assertEquals(0, immediate.getInt("hold_ms"));
        List<ShadowAccessibilityService.GestureDispatch> list = shadowOf(a.service).getGesturesDispatched();
        assertEquals(1, list.size());
        GestureDescription.StrokeDescription moveOnly = list.get(0).description().getStroke(0);
        assertFalse(moveOnly.willContinue());
        assertEquals(250L, moveOnly.getDuration());
        assertEquals(50f, pathEnd(moveOnly, false)[0], 0.5f);
        assertEquals(250f, pathEnd(moveOnly, true)[0], 0.5f);

        // 2. Default long-press drag by selectors: two chained dispatches via continueStroke.
        shadowOf(a.service).getGesturesDispatched().clear();
        JSONObject longDrag = runWithGestures("drag", new JSONObject()
                .put("from", new JSONObject().put("text", "First"))
                .put("to", new JSONObject().put("text", "Third"))
                .put("return_tree", false), 2, false);
        assertEquals(longDrag.toString(), "sent", longDrag.getString("outcome"));
        assertEquals("gesture_long_drag", longDrag.getString("method"));
        assertEquals(150, longDrag.getInt("x1"));
        assertEquals(70, longDrag.getInt("y1"));
        assertEquals(150, longDrag.getInt("x2"));
        assertEquals(250, longDrag.getInt("y2"));
        list = shadowOf(a.service).getGesturesDispatched();
        assertEquals(2, list.size());
        GestureDescription.StrokeDescription hold = list.get(0).description().getStroke(0);
        GestureDescription.StrokeDescription move = list.get(1).description().getStroke(0);
        assertTrue(hold.willContinue());
        assertEquals(500L, hold.getDuration());
        assertFalse(move.willContinue());
        assertEquals(500L, move.getDuration());
        assertEquals(150f, pathEnd(move, false)[0], 0.5f);
        assertEquals(70f, pathEnd(move, false)[1], 0.5f);
        assertEquals(150f, pathEnd(move, true)[0], 0.5f);
        assertEquals(250f, pathEnd(move, true)[1], 0.5f);

        // 3. If the continued move stroke is refused after hold landed, outcome MUST be unknown.
        shadowOf(a.service).getGesturesDispatched().clear();
        JSONObject cancelled = runWithGestures("drag", new JSONObject()
                .put("x1", 50).put("y1", 70).put("x2", 50).put("y2", 250)
                .put("hold_ms", 400).put("return_tree", false), 1, true);
        assertEquals("unknown", cancelled.getString("outcome"));
        assertEquals("gesture_cancelled", cancelled.getString("error_code"));
    }

    @Test public void dragRejectsInvalidInputsAndProtectedScreens() throws Exception {
        a.app("Canvas", Node.of(APP, "View", 0, 0, 320, 470));
        // Same start and end point.
        JSONObject same = rpc.dispatch("drag", new JSONObject()
                .put("x1", 100).put("y1", 100).put("x2", 100).put("y2", 100)
                .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("not_sent", same.getString("outcome"));
        assertEquals("invalid_args", same.getString("error_code"));

        // Protected apps and SecondPhone own UI are refused before gesture dispatch.
        for (String pkg : new String[] {BridgeService.PACKAGE, "com.x8bit.bitwarden"}) {
            a.clear().app("Protected", Node.of(pkg, "View", 0, 0, 320, 470));
            JSONObject blocked = rpc.dispatch("drag", new JSONObject()
                    .put("x1", 40).put("y1", 40).put("x2", 200).put("y2", 200)
                    .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals("not_sent", blocked.getString("outcome"));
            assertEquals(pkg.equals(BridgeService.PACKAGE) ? "protected_ui" : "blocked_app",
                    blocked.getString("error_code"));
        }
        assertTrue(shadowOf(a.service).getGesturesDispatched().isEmpty());
    }

    // A remote AI cannot answer a one-tap approval itself: SecondPhone's own
    // screen, where the numbers are shown, refuses clicks by place and by text.
    @Test public void remoteClickCannotAnswerTheApprovalOnSecondPhonesScreen() throws Exception {
        Node number = Node.of(BridgeService.PACKAGE, "Button", 40, 200, 140, 260).text("47").click();
        a.clear().app("Approve", Node.of(BridgeService.PACKAGE, "FrameLayout", 0, 0, 320, 470).add(number));
        for (JSONObject how : new JSONObject[] {
                new JSONObject().put("x", 90).put("y", 230),
                new JSONObject().put("text", "47")}) {
            JSONObject blocked = rpc.dispatch("click", how.put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals("not_sent", blocked.getString("outcome"));
            assertEquals("protected_ui", blocked.getString("error_code"));
        }
        assertTrue(shadowOf(a.service).getGesturesDispatched().isEmpty());
    }

    @Test public void dragStopsBeforeMoveWhenPausedOrProtectedDuringHold() throws Exception {
        for (boolean pauseCase : new boolean[] {true, false}) {
            TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, false).commit();
            a.clear().app("Canvas", Node.of(APP, "View", 0, 0, 320, 470));
            shadowOf(a.service).getGesturesDispatched().clear();

            FutureTask<JSONObject> task = new FutureTask<>(() -> rpc.dispatch("drag", new JSONObject()
                    .put("x1", 50).put("y1", 70).put("x2", 50).put("y2", 250)
                    .put("hold_ms", 400).put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0));
            Thread t = new Thread(task);
            t.start();
            ShadowAccessibilityService shadow = shadowOf(a.service);
            long end = System.currentTimeMillis() + 4000;
            while (shadow.getGesturesDispatched().isEmpty() && System.currentTimeMillis() < end) {
                Thread.sleep(5);
            }
            assertEquals(1, shadow.getGesturesDispatched().size());
            if (pauseCase) {
                TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
            } else {
                a.clear().app("Vault", Node.of("com.x8bit.bitwarden", "View", 0, 0, 320, 470));
            }
            ShadowAccessibilityService.GestureDispatch hold = shadow.getGesturesDispatched().get(0);
            hold.callback().onCompleted(hold.description());

            JSONObject res = task.get(5, TimeUnit.SECONDS);
            assertEquals(res.toString(), "unknown", res.getString("outcome"));
            assertEquals(pauseCase ? "paused" : "blocked_app", res.getString("error_code"));
            // Second (move) stroke must NOT be dispatched.
            assertEquals(1, shadow.getGesturesDispatched().size());
        }
    }

    /** Runs something while the service reads the windows for one of its own methods. */
    public static final class InterruptedService extends PhoneAccessibilityService {
        private volatile String reader = "";
        private volatile Runnable then;

        void during(String method, Runnable what) {
            reader = method;
            then = what;
        }

        @Override public List<AccessibilityWindowInfo> getWindows() {
            Runnable what = then;
            if (what != null) {
                for (StackTraceElement at : Thread.currentThread().getStackTrace()) {
                    if (!at.getMethodName().equals(reader)) continue;
                    then = null;
                    what.run();
                    break;
                }
            }
            return super.getWindows();
        }
    }

    private InterruptedService interrupted() {
        InterruptedService svc = org.robolectric.Robolectric.buildService(InterruptedService.class).create().get();
        shadowOf(svc).setWindows(a.service.getWindows());
        shadowOf(svc).setRootInActiveWindow(a.service.getRootInActiveWindow());
        PhoneAccessibilityService.instance = svc;
        rpc = new RpcDispatcher(svc);
        return svc;
    }

    /** The owner presses Pause, and perhaps Cancel at once. What is asked of the screen last must not hide it. */
    private static void pauseAnd(boolean cancel) {
        BridgeService.setPaused(TestApp.app(), true);
        if (cancel) BridgeService.setPaused(TestApp.app(), false);
    }

    @Test public void aPauseDuringTheLastLookStopsTheDrag() throws Exception {
        a.app("Canvas", Node.of(APP, "View", 0, 0, 320, 470));
        for (boolean cancel : new boolean[] {true, false}) {
            InterruptedService svc = interrupted();
            FutureTask<JSONObject> task = new FutureTask<>(() -> rpc.dispatch("drag", new JSONObject()
                    .put("x1", 50).put("y1", 70).put("x2", 50).put("y2", 250)
                    .put("hold_ms", 400).put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0));
            new Thread(task).start();
            ShadowAccessibilityService shadow = shadowOf(svc);
            long end = System.currentTimeMillis() + 4000;
            while (shadow.getGesturesDispatched().isEmpty() && System.currentTimeMillis() < end) Thread.sleep(5);
            svc.during("rejectIfCovered", () -> pauseAnd(cancel));
            ShadowAccessibilityService.GestureDispatch hold = shadow.getGesturesDispatched().get(0);
            hold.callback().onCompleted(hold.description());
            assertEquals("only the press that had landed", 1, shadow.getGesturesDispatched().size());
            JSONObject res = task.get(5, TimeUnit.SECONDS);
            assertEquals(res.toString(), "unknown", res.getString("outcome"));
            assertEquals("paused", res.getString("error_code"));
        }
    }

    @Test @Config(sdk = 33) public void aPauseDuringTheLastLookStopsTheNextKey() throws Exception {
        a.window(AccessibilityWindowInfo.TYPE_INPUT_METHOD, "Keyboard",
                new Rect(0, 300, 320, 470), Node.of("ime", "Keyboard", 0, 300, 320, 470));
        Node field = Node.of(APP, "EditText", 0, 0, 320, 100).edit().focus().text("hello");
        a.app("Editor", field);
        ReflectionHelpers.callInstanceMethod(field.info, "setSealed",
                ReflectionHelpers.ClassParameter.from(boolean.class, true));
        for (boolean cancel : new boolean[] {true, false}) {
            BridgeService.setPaused(TestApp.app(), false);
            InterruptedService svc = interrupted();
            KeyConnection conn = new KeyConnection() {
                @Override public void sendKey(KeyEvent event) {
                    super.sendKey(event);
                    if (events.size() == 2) svc.during("editorWindow", () -> pauseAnd(cancel));
                }
            };
            EditorInfo info = new EditorInfo();
            info.packageName = APP;
            info.inputType = InputType.TYPE_CLASS_TEXT;
            ReflectionHelpers.setField(svc, "currentEditor", new ImeEditor(info, conn));
            JSONObject keys = rpc.dispatch("key", new JSONObject()
                    .put("key", "backspace").put("repeat", 3).put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(keys.toString(), 1, keys.getInt("sent_count"));
            assertEquals("down and up of one key", 2, conn.events.size());
            assertTrue(keys.toString(), keys.toString().contains("\"paused\""));

            BridgeService.setPaused(TestApp.app(), false);
            InterruptedService pad = interrupted();
            pad.during("stepStop", () -> pauseAnd(cancel));
            JSONObject dpad = rpc.dispatch("key", new JSONObject()
                    .put("key", "dpad_center").put("repeat", 3).put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(dpad.toString(), 1, dpad.getInt("sent_count"));
            assertEquals(1, shadowOf(pad).getGlobalActionsPerformed().size());
            assertTrue(dpad.toString(), dpad.toString().contains("\"paused\""));
        }
    }

    @Test public void pauseClearsCachedScreenshotsEvenWithoutInterveningRpc() throws Exception {
        Node view = Node.of("com.app.one", "View", 0, 0, 320, 470);
        a.app("AppOne", view);
        Screenshot.ScreenContext ctx1 = new Screenshot.ScreenContext(320, 470, 0, "com.app.one", 1);
        JSONObject pA = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "clientA");
        Screenshot shotA = Screenshot.create(ctx1, pA, null);
        ReflectionHelpers.callInstanceMethod(a.service, "recordScreenshot",
                ReflectionHelpers.ClassParameter.from(JSONObject.class, pA),
                ReflectionHelpers.ClassParameter.from(Screenshot.class, shotA));

        BridgeService.setPaused(a.service, true);
        BridgeService.setPaused(a.service, false);

        JSONObject res = rpc.dispatch("click", new JSONObject()
                .put(RpcDispatcher.PARAM_CALLER_ID, "clientA")
                .put("x", 100).put("y", 100)
                .put("coord_space", "screenshot").put("screenshot_id", shotA.id)
                .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("not_sent", res.getString("outcome"));
        assertEquals("no_screenshot", res.getString("error_code"));
    }

    @Test @Config(sdk = 33) public void screenshotRejectsContextChangeDuringAsyncCapture() throws Exception {
        // Subclass PhoneAccessibilityService to switch the active app while takeScreenshot is in flight.
        PhoneAccessibilityService svc = org.robolectric.Robolectric
                .buildService(MidCaptureSwitchService.class).create().get();
        MidCaptureSwitchService msvc = (MidCaptureSwitchService) svc;
        msvc.setupWindows("com.app.one", "com.app.two");
        PhoneAccessibilityService.instance = svc;
        RpcDispatcher localRpc = new RpcDispatcher(svc);

        JSONObject p = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "c1");
        JSONObject res = localRpc.dispatch("screenshot", p, SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(res.toString(), "stale_screenshot", res.optString("error_code"));
        assertFalse(res.has("base64"));
        // Stale capture must not have been recorded in the caller's screenshot cache.
        assertNull(ReflectionHelpers.callInstanceMethod(svc, "lastScreenshotFor",
                ReflectionHelpers.ClassParameter.from(JSONObject.class, p)));
    }

    public static final class MidCaptureSwitchService extends PhoneAccessibilityService {
        private List<AccessibilityWindowInfo> afterWindows;
        private android.view.accessibility.AccessibilityNodeInfo afterRoot;

        void setupWindows(String beforePkg, String afterPkg) {
            A11y before = new A11y();
            before.app("Before", Node.of(beforePkg, "View", 0, 0, 320, 470));
            shadowOf(this).setWindows(before.service.getWindows());
            shadowOf(this).setRootInActiveWindow(before.service.getRootInActiveWindow());

            A11y after = new A11y();
            after.app("After", Node.of(afterPkg, "View", 0, 0, 320, 470));
            afterWindows = after.service.getWindows();
            afterRoot = after.service.getRootInActiveWindow();
        }

        @Override
        android.graphics.Bitmap screenshotBitmap(ScreenshotResult screenshot, Screenshot shot) {
            android.hardware.HardwareBuffer hb = screenshot.getHardwareBuffer();
            if (hb != null) hb.close();
            return android.graphics.Bitmap.createBitmap(320, 470, android.graphics.Bitmap.Config.ARGB_8888);
        }

        @Override
        public void takeScreenshot(int displayId, java.util.concurrent.Executor executor,
                TakeScreenshotCallback callback) {
            shadowOf(this).setWindows(afterWindows);
            shadowOf(this).setRootInActiveWindow(afterRoot);
            super.takeScreenshot(displayId, executor, callback);
        }
    }

    @Test public void perCallerScreenshotIsolationAndStaleAppCheck() throws Exception {
        Node view = Node.of("com.app.one", "View", 0, 0, 320, 470);
        a.app("AppOne", view);
        Screenshot.ScreenContext ctx1 = new Screenshot.ScreenContext(320, 470, 0, "com.app.one", 1);
        JSONObject pA = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "clientA");
        JSONObject pB = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "clientB");
        Screenshot shotA = Screenshot.create(ctx1, pA, null);
        Screenshot shotB = Screenshot.create(ctx1, pB, null);
        ReflectionHelpers.callInstanceMethod(a.service, "recordScreenshot",
                ReflectionHelpers.ClassParameter.from(JSONObject.class, pA),
                ReflectionHelpers.ClassParameter.from(Screenshot.class, shotA));
        ReflectionHelpers.callInstanceMethod(a.service, "recordScreenshot",
                ReflectionHelpers.ClassParameter.from(JSONObject.class, pB),
                ReflectionHelpers.ClassParameter.from(Screenshot.class, shotB));

        // Client A's screenshot still works even after Client B captured its own.
        JSONObject clickA = runWithGestures("click", new JSONObject()
                .put(RpcDispatcher.PARAM_CALLER_ID, "clientA")
                .put("x", 100).put("y", 100)
                .put("coord_space", "screenshot").put("screenshot_id", shotA.id)
                .put("return_tree", false), 1, false);
        assertEquals(clickA.toString(), "sent", clickA.getString("outcome"));

        // Switching foreground app invalidates Client A's screenshot.
        a.clear().app("AppTwo", Node.of("com.app.two", "View", 0, 0, 320, 470));
        JSONObject stale = rpc.dispatch("click", new JSONObject()
                .put(RpcDispatcher.PARAM_CALLER_ID, "clientA")
                .put("x", 100).put("y", 100)
                .put("coord_space", "screenshot").put("screenshot_id", shotA.id)
                .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("not_sent", stale.getString("outcome"));
        assertEquals("stale_screenshot", stale.getString("error_code"));
    }

    private void bindEditor(String pkg, int inputType, KeyConnection conn) {
        EditorInfo info = new EditorInfo();
        info.packageName = pkg;
        info.inputType = inputType;
        ReflectionHelpers.setField(a.service, "currentEditor", new ImeEditor(info, conn));
    }

    /** A canvas editor in one half of a split screen takes keys; a protected app in the other half stops them. */
    @Test @Config(sdk = {33, 35}) public void pressKeyBesideAnotherApp() throws Exception {
        String[][] halves = {{"com.example.other", null}, {"com.x8bit.bitwarden", "blocked_app"}};
        for (String[] half : halves) {
            KeyConnection conn = new KeyConnection();
            a.clear().window(AccessibilityWindowInfo.TYPE_INPUT_METHOD, "Keyboard",
                    new Rect(0, 300, 320, 470), Node.of("ime", "Keyboard", 0, 300, 320, 470));
            a.window(AccessibilityWindowInfo.TYPE_APPLICATION, "Other", new Rect(0, 0, 320, 150),
                    Node.of(half[0], "Canvas", 0, 0, 320, 150));
            Node canvas = Node.of(APP, "Canvas", 0, 150, 320, 300);
            a.app("Editor", canvas);
            ReflectionHelpers.callInstanceMethod(canvas.info, "setSealed",
                    ReflectionHelpers.ClassParameter.from(boolean.class, true));
            bindEditor(APP, InputType.TYPE_CLASS_TEXT, conn);

            JSONObject bs = rpc.dispatch("key", new JSONObject()
                    .put("key", "backspace").put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            if (half[1] == null) {
                assertEquals(bs.toString(), "sent", bs.getString("outcome"));
                assertEquals("ime_key", bs.getString("method"));
                assertEquals(2, conn.events.size());
            } else {
                assertEquals(bs.toString(), half[1], bs.getString("error_code"));
                assertEquals(0, conn.events.size());
            }
        }
    }

    @Test @Config(sdk = {33, 35}) public void pressKeySendsEditorKeysAndGlobalDpad() throws Exception {
        KeyConnection conn = new KeyConnection();
        a.window(AccessibilityWindowInfo.TYPE_INPUT_METHOD, "Keyboard",
                new Rect(0, 300, 320, 470), Node.of("ime", "Keyboard", 0, 300, 320, 470));
        Node field = Node.of(APP, "EditText", 0, 0, 320, 100).edit().focus().text("hello");
        a.app("Editor", field);
        ReflectionHelpers.callInstanceMethod(field.info, "setSealed",
                ReflectionHelpers.ClassParameter.from(boolean.class, true));
        bindEditor(APP, InputType.TYPE_CLASS_TEXT, conn);

        // Repeat backspace 3 times -> 6 KeyEvents (DOWN+UP x3).
        JSONObject bs = rpc.dispatch("key", new JSONObject()
                .put("key", "backspace").put("repeat", 3).put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(bs.toString(), "sent", bs.getString("outcome"));
        assertEquals("ime_key", bs.getString("method"));
        assertEquals(3, bs.getInt("sent_count"));
        assertEquals(6, conn.events.size());
        assertEquals(KeyEvent.KEYCODE_DEL, conn.events.get(0).getKeyCode());
        assertEquals(KeyEvent.ACTION_DOWN, conn.events.get(0).getAction());
        assertEquals(KeyEvent.ACTION_UP, conn.events.get(1).getAction());

        // select_all calls context menu action, rejects repeat > 1.
        JSONObject badRepeat = rpc.dispatch("key", new JSONObject()
                .put("key", "select_all").put("repeat", 2).put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("invalid_args", badRepeat.getString("error_code"));
        JSONObject selAll = rpc.dispatch("key", new JSONObject()
                .put("key", "select_all").put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("sent", selAll.getString("outcome"));
        assertEquals("ime_context_action", selAll.getString("method"));
        assertEquals(1, conn.selectAlls);

        // Without an editor, dpad_down uses GLOBAL_ACTION_DPAD_DOWN, while backspace fails with no_focused_field.
        ReflectionHelpers.setField(a.service, "currentEditor", null);
        Node menu = Node.of(APP, "View", 0, 0, 320, 470);
        a.clear().app("Menu", menu);
        ReflectionHelpers.callInstanceMethod(menu.info, "setSealed",
                ReflectionHelpers.ClassParameter.from(boolean.class, true));
        JSONObject noField = rpc.dispatch("key", new JSONObject()
                .put("key", "backspace").put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals("not_sent", noField.getString("outcome"));
        assertEquals("no_focused_field", noField.getString("error_code"));

        JSONObject dpad = rpc.dispatch("key", new JSONObject()
                .put("key", "dpad_down").put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(dpad.toString(), "sent", dpad.getString("outcome"));
        assertEquals("global_dpad", dpad.getString("method"));
        assertTrue(shadowOf(a.service).getGlobalActionsPerformed()
                .contains(AccessibilityService.GLOBAL_ACTION_DPAD_DOWN));
    }

    @Test @Config(sdk = 33) public void pressKeyReachesPasswordFieldsButNotProtectedApps() throws Exception {
        KeyConnection conn = new KeyConnection();
        Node pw = Node.of(APP, "EditText", 0, 0, 320, 100).edit().focus().password();
        a.app("Login", pw);
        ReflectionHelpers.callInstanceMethod(pw.info, "setSealed",
                ReflectionHelpers.ClassParameter.from(boolean.class, true));
        bindEditor(APP, InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD, conn);

        JSONObject pwRes = rpc.dispatch("key", new JSONObject()
                .put("key", "backspace").put("return_tree", false),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        // Password fields take keys too (owner decision 2026-12-22).
        assertFalse(pwRes.toString(), "ime_password".equals(pwRes.optString("error_code")));

        // A custom password editor (no editable node in tree) takes D-pad keys too.
        Node canvas = Node.of(APP, "Canvas", 0, 0, 320, 470);
        a.clear().app("CustomLogin", canvas);
        ReflectionHelpers.callInstanceMethod(canvas.info, "setSealed",
                ReflectionHelpers.ClassParameter.from(boolean.class, true));
        bindEditor(APP, InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD, conn);
        for (String k : new String[] {"dpad_center", "dpad_down", "enter"}) {
            JSONObject dpadPw = rpc.dispatch("key", new JSONObject()
                    .put("key", k).put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            assertFalse(k + " " + dpadPw, "ime_password".equals(dpadPw.optString("error_code")));
        }

        // D-pad keys are also refused on SecondPhone's own UI and Sensitive Apps.
        ReflectionHelpers.setField(a.service, "currentEditor", null);
        int actionsBefore = shadowOf(a.service).getGlobalActionsPerformed().size();
        for (String pkg : new String[] {BridgeService.PACKAGE, "com.x8bit.bitwarden"}) {
            a.clear().app("Protected", Node.of(pkg, "View", 0, 0, 320, 470));
            JSONObject blocked = rpc.dispatch("key", new JSONObject()
                    .put("key", "dpad_center").put("return_tree", false),
                    SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals("not_sent", blocked.getString("outcome"));
            assertEquals(pkg.equals(BridgeService.PACKAGE) ? "protected_ui" : "blocked_app",
                    blocked.getString("error_code"));
        }
        assertEquals(actionsBefore, shadowOf(a.service).getGlobalActionsPerformed().size());
    }

    /**
     * A page whose lower part is under the keyboard. Chrome shrinks the page to what is left above
     * its own bar on top of the keyboard, and still reports the items further down: from the page's
     * edge on, at the place they would have. Seen on a Galaxy with Chrome, 2026-12-24: a tap in the
     * middle of such an item landed on that bar, and the answer was "sent".
     */
    private void page(Rect page, Rect keyboard, Node... items) {
        a.clear();
        if (keyboard != null) a.window(AccessibilityWindowInfo.TYPE_INPUT_METHOD, "Keyboard", keyboard, null);
        a.app("Browser", Node.of(APP, "FrameLayout", 0, 0, 320, 470)
                .add(Node.of(APP, "android.webkit.WebView", page.left, page.top, page.right, page.bottom).add(items))
                .add(Node.of(APP, "LinearLayout", 0, page.bottom, 320, page.bottom + 40).id("x:id/keyboard_accessory")));
    }

    @Test public void webItemsUnderTheKeyboardAreNotTapped() throws Exception {
        Rect shrunk = new Rect(0, 40, 320, 220), docked = new Rect(0, 260, 320, 470);
        Node under = Node.of(APP, "RadioButton", 10, 220, 30, 262).text("Evening").click().check(false);
        Node free = Node.of(APP, "RadioButton", 10, 60, 30, 100).text("Morning").click().check(false);
        page(shrunk, docked, free, under);
        JSONObject evening = new JSONObject().put("text", "Evening"), morning = new JSONObject().put("text", "Morning");
        Object[][] calls = {
                {"click", new JSONObject().put("text", "Evening")},
                {"click", new JSONObject().put("text", "Evening").put("long_click", true)},
                {"click", new JSONObject().put("text", "Evening").put("double_click", true)},
                {"drag", new JSONObject().put("from", evening).put("to", morning)},
                {"drag", new JSONObject().put("from", morning).put("to", evening)},
        };
        for (Object[] call : calls) {
            JSONObject p = ((JSONObject) call[1]).put("return_tree", false);
            JSONObject out = runWithGestures((String) call[0], p, 0, false);
            assertEquals(p + " -> " + out, "not_sent", out.optString("outcome"));
            assertEquals(p + " -> " + out, "obscured", out.optString("error_code"));
            assertEquals(p.toString(), 0, shadowOf(a.service).getGesturesDispatched().size());
        }
    }

    @Test public void whatTheKeyboardLeavesFreeIsStillTapped() throws Exception {
        Rect shrunk = new Rect(0, 40, 320, 220), docked = new Rect(0, 260, 320, 470);
        Rect whole = new Rect(0, 40, 320, 470), floating = new Rect(60, 200, 260, 330);
        Object[][] cases = {
                // what, page, keyboard, item, where the tap goes
                {"half covered: the free half", shrunk, docked, new Rect(10, 180, 30, 262), 20, 200},
                {"above the keyboard", shrunk, docked, new Rect(10, 60, 30, 100), 20, 80},
                {"below a floating keyboard", whole, floating, new Rect(10, 380, 30, 420), 20, 400},
                {"no keyboard", whole, null, new Rect(10, 380, 30, 420), 20, 400},
                {"a page that reports no size", new Rect(0, 0, 0, 0), null, new Rect(10, 380, 30, 420), 20, 400},
        };
        for (Object[] c : cases) {
            Rect b = (Rect) c[3];
            page((Rect) c[1], (Rect) c[2], Node.of(APP, "Button", b.left, b.top, b.right, b.bottom).text("Item").click());
            shadowOf(a.service).getGesturesDispatched().clear();
            JSONObject out = runWithGestures("click", new JSONObject().put("text", "Item").put("return_tree", false), 1, false);
            assertEquals(c[0] + ": " + out, "sent", out.optString("outcome"));
            assertEquals(c[0] + ": " + out, c[4] + "," + c[5], out.optInt("x") + "," + out.optInt("y"));
        }
        // A key of the keyboard itself, by coordinates, is what the caller asked for.
        page(shrunk, docked);
        shadowOf(a.service).getGesturesDispatched().clear();
        JSONObject key = runWithGestures("click", new JSONObject().put("x", 100).put("y", 400).put("return_tree", false), 1, false);
        assertEquals(key.toString(), "sent", key.optString("outcome"));
    }

    /**
     * What Chrome reported on a Galaxy, 2026-12-24. After phone_scroll without a keyboard the page is said to
     * end as far too high up as it was scrolled, while its items are where they are said to be. With the
     * keyboard open its end is right, at every place the page was scrolled to.
     */
    @Config(qualifiers = "w360dp-h800dp-xxhdpi")
    @Test public void onlyThePageEndAtTheKeyboardIsBelieved() throws Exception {
        int open = 1374, none = 0;
        Object[][] cases = {
                // what, keyboard top, page end, item, where the tap goes (0: refused)
                {"scrolled by 534", none, 1722, new Rect(87, 1956, 963, 2115), 2035},
                {"scrolled by 534, across that end", none, 1722, new Rect(54, 1650, 1026, 1770), 1710},
                {"scrolled twice", none, 1887, new Rect(54, 1896, 1026, 2016), 1956},
                {"not scrolled", none, 2256, new Rect(54, 1443, 1026, 1563), 1503},
                {"keyboard, free", open, 1230, new Rect(54, 513, 1026, 660), 586},
                {"keyboard, free after a scroll", open, 1230, new Rect(54, 1116, 1026, 1230), 1173},
                {"keyboard, partly covered", open, 1230, new Rect(54, 1130, 1026, 1300), 1180},
                {"keyboard, covered", open, 1230, new Rect(66, 1230, 114, 2385), 0},
                {"keyboard, covered after a scroll", open, 1230, new Rect(87, 1230, 963, 1584), 0},
                {"an end that cannot be the keyboard's", open, 696, new Rect(54, 900, 1026, 1000), 950},
        };
        for (Object[] c : cases) {
            Rect b = (Rect) c[3];
            a.clear();
            if ((int) c[1] > 0) a.window(AccessibilityWindowInfo.TYPE_INPUT_METHOD, "Keyboard", new Rect(0, (int) c[1], 1080, 2256), null);
            Node root = Node.of(APP, "FrameLayout", 0, 0, 1080, 2400)
                    .add(Node.of(APP, "android.webkit.WebView", 0, 246, 1080, (int) c[2])
                            .add(Node.of(APP, "Button", b.left, b.top, b.right, b.bottom).text("Item").click()));
            AccessibilityWindowInfo w = a.app("Browser", root);
            shadowOf(w).setBoundsInScreen(new Rect(0, 0, 1080, 2400));
            shadowOf(a.service).getGesturesDispatched().clear();
            JSONObject out = runWithGestures("click", new JSONObject().put("text", "Item").put("return_tree", false), (int) c[4] == 0 ? 0 : 1, false);
            assertEquals(c[0] + ": " + out, (int) c[4] == 0 ? "obscured" : "", out.optString("error_code"));
            assertEquals(c[0] + ": " + out, c[4], out.optInt("y"));
        }
    }

    /** What the steps of phone_script ask of a tap: the control it lands on is the one whose state counts. */
    @Config(shadows = LiveNodes.class)
    @Test public void aCarefulTapReportsTheControlItLandedOn() throws Exception {
        for (String then : new String[] {"changed", "same", "gone", "window_gone", "chosen"}) {
            // One choice of several closes its list when it is made; a check box whose window goes proves nothing.
            Node box = Node.of(APP, "chosen".equals(then) ? "RadioButton" : "CheckBox", 40, 60, 300, 110).text("Item").check(false).click();
            Node label = Node.of(APP, "TextView", 10, 20, 290, 50).text("Item");
            a.clear();
            a.app("Form", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(label).add(box));
            boolean[] tapped = {false};
            shadowOf(box.info).setOnPerformActionListener((action, args) -> {
                if (then.equals("window_gone") || then.equals("chosen")) {
                    a.clear();
                    a.app("Next", Node.of(APP, "FrameLayout", 0, 0, 320, 470));
                }
                return tapped[0] = true;
            });
            LiveNodes.now = node -> {
                if (!tapped[0] || !node.isCheckable()) return true;
                if ("changed".equals(then)) node.setChecked(true);
                if ("gone".equals(then)) node.setCheckable(false);
                return !(then.equals("window_gone") || then.equals("chosen"));
            };
            JSONObject out = rpc.dispatch("click", new JSONObject().put("text", "Item").put("careful", true)
                    .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(then + ": " + out, "sent", out.optString("outcome"));
            assertEquals(then + ": " + out, then.equals("window_gone") ? "gone" : then.equals("chosen") ? "window_gone" : then,
                    out.optString("check"));
        }
    }

    @Config(shadows = LiveNodes.class)
    @Test public void aCarefulTapIsNotSentAtAMovingTargetOrInAnotherApp() throws Exception {
        Node moving = Node.of(APP, "Button", 10, 20, 100, 50).text("Item").click();
        a.app("Feed", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(moving));
        int[] taps = {0};
        shadowOf(moving.info).setOnPerformActionListener((action, args) -> {
            taps[0]++;
            return true;
        });
        JSONObject other = rpc.dispatch("click", new JSONObject().put("text", "Item").put("careful", true)
                .put("in_package", "example.other").put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(other.toString(), "app_changed", other.optString("error_code"));
        int[] reads = {1};
        LiveNodes.now = node -> {
            if ("Button".contentEquals(node.getClassName())) node.setBoundsInScreen(new Rect(10, 20 + reads[0], 100, 50 + reads[0]++));
            return true;
        };
        JSONObject out = rpc.dispatch("click", new JSONObject().put("text", "Item").put("careful", true)
                .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(out.toString(), "still_moving", out.optString("error_code"));
        assertEquals("not_sent", out.optString("outcome"));
        assertEquals(0, taps[0]);
    }

    /** Something else can take the target's very place while the tap waits for it to come to rest. */
    @Config(shadows = LiveNodes.class)
    @Test public void aCarefulTapIsNotSentAtWhatTookTheTargetsPlace() throws Exception {
        for (String then : new String[] {"same", "renamed", "hidden"}) {
            Node item = Node.of(APP, "Button", 10, 20, 100, 50).text("Item").click();
            a.clear();
            a.app("Feed", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(item));
            int[] taps = {0};
            shadowOf(item.info).setOnPerformActionListener((action, args) -> {
                taps[0]++;
                return true;
            });
            LiveNodes.now = node -> {
                for (AccessibilityNodeInfo n : new AccessibilityNodeInfo[] {node, item.info}) {
                    if (!"Button".contentEquals(n.getClassName())) continue;
                    if (then.equals("renamed")) n.setText("Cancel");
                    if (then.equals("hidden")) n.setVisibleToUser(false);
                }
                return true;
            };
            shadowOf(a.service).getGesturesDispatched().clear();
            JSONObject out = rpc.dispatch("click", new JSONObject().put("text", "Item").put("careful", true)
                    .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
            boolean stays = then.equals("same");
            assertEquals(then + ": " + out, stays ? "sent" : "not_sent", out.optString("outcome"));
            assertEquals(then, stays ? 1 : 0, taps[0] + shadowOf(a.service).getGesturesDispatched().size());
        }
    }

    /** One dialog after another, each with an OK: the second one's is not the one that was meant. */
    @Config(shadows = LiveNodes.class)
    @Test public void aCarefulTapStaysInTheWindowItsTargetWasFoundIn() throws Exception {
        for (boolean replaced : new boolean[] {false, true}) {
            Node first = Node.of(APP, "Button", 10, 20, 150, 62).text("OK").click();
            Node second = Node.of(APP, "Button", 130, 270, 300, 325).text("OK").click();
            a.clear().app("First", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(first));
            int[] taps = {0, 0};
            shadowOf(first.info).setOnPerformActionListener((action, args) -> ++taps[0] > 0);
            shadowOf(second.info).setOnPerformActionListener((action, args) -> ++taps[1] > 0);
            boolean[] gone = {false};
            LiveNodes.now = node -> {
                if (!replaced || gone[0] || !"Button".contentEquals(node.getClassName())) return true;
                gone[0] = true;
                a.clear().app("Second", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(second));
                return false;
            };
            JSONObject out = rpc.dispatch("click", new JSONObject().put("text", "OK").put("careful", true)
                    .put("return_tree", false), SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(out.toString(), replaced ? "app_changed" : "", out.optString("error_code"));
            assertEquals(out.toString(), replaced ? "not_sent" : "sent", out.optString("outcome"));
            assertEquals(replaced ? 0 : 1, taps[0]);
            assertEquals(0, taps[1]);
        }
    }

    /** The window a step's target was found in goes with the step's input. */
    @Test public void aStepsInputIsRefusedInAnotherWindow() throws Exception {
        Node ok = Node.of(APP, "Button", 10, 20, 150, 62).text("OK").click();
        Node field = Node.of(APP, "EditText", 10, 100, 150, 162).edit().hint("Name");
        a.app("Form", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(ok).add(field));
        int[] inputs = {0};
        shadowOf(ok.info).setOnPerformActionListener((action, args) -> ++inputs[0] > 0);
        shadowOf(field.info).setOnPerformActionListener((action, args) -> ++inputs[0] > 0);
        JSONObject found = rpc.dispatch("find", new JSONObject().put("text", "OK").put("careful", true),
                SystemClock.uptimeMillis() + 5000, "test", 0);
        assertEquals(found.toString(), ok.info.getWindowId(), found.optInt("window", -7));
        assertFalse(rpc.dispatch("find", new JSONObject().put("text", "OK"), SystemClock.uptimeMillis() + 5000, "test", 0).has("window"));
        for (String action : new String[] {"click", "type"}) {
            JSONObject p = new JSONObject().put("careful", true).put("in_window", ok.info.getWindowId() + 1).put("return_tree", false);
            if (action.equals("click")) p.put("text", "OK");
            else p.put("text", "abc").put("target", new JSONObject().put("hint", "Name"));
            JSONObject out = rpc.dispatch(action, p, SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(action + ": " + out, "app_changed", out.optString("error_code"));
            assertEquals(action, "not_sent", out.optString("outcome"));
        }
        assertEquals(0, inputs[0]);
    }

    /** What comes back only after the time limit is not tapped any more. */
    @Config(shadows = LiveNodes.class)
    @Test public void aCarefulTapDoesNotBeginAfterItsDeadline() throws Exception {
        for (long limit : new long[] {3000, 300}) {
            Node item = Node.of(APP, "Button", 10, 20, 100, 50).text("Confirm").click();
            a.clear().app("Form", Node.of(APP, "FrameLayout", 0, 0, 320, 470).add(item));
            int[] taps = {0};
            shadowOf(item.info).setOnPerformActionListener((action, args) -> ++taps[0] > 0);
            long start = SystemClock.uptimeMillis();
            LiveNodes.now = node -> !"Button".contentEquals(node.getClassName()) || SystemClock.uptimeMillis() > start + 600;
            java.util.concurrent.atomic.AtomicBoolean over = new java.util.concurrent.atomic.AtomicBoolean();
            Thread clock = new Thread(() -> {
                while (!over.get()) {
                    org.robolectric.shadows.ShadowSystemClock.advanceBy(java.time.Duration.ofMillis(5));
                    java.util.concurrent.locks.LockSupport.parkNanos(5_000_000);
                }
            });
            clock.start();
            JSONObject out;
            try {
                out = rpc.dispatch("click", new JSONObject().put("text", "Confirm").put("careful", true)
                        .put("return_tree", false), start + limit, "test", 0);
            } finally {
                over.set(true);
                clock.join();
            }
            assertEquals(out.toString(), limit == 300 ? "script_timeout" : "", out.optString("error_code"));
            assertEquals(out.toString(), limit == 300 ? "not_sent" : "sent", out.optString("outcome"));
            assertEquals(limit == 300 ? 0 : 1, taps[0]);
        }
    }

    /** phone_script asks before its first step, by the rules the calls themselves go by. */
    @Test public void checkRefusesWhatTheCallsWouldRefuse() throws Exception {
        String[][] bad = {{"text_regex", "[", "invalid_regex"}, {"text_regex", "(?=ok", "invalid_regex"},
                {"url", "nonsense", "invalid_url"}, {"url", "javascript:alert(1)", "blocked_scheme"}, {"url", "https://", "invalid_url"}};
        for (String[] c : bad) {
            boolean url = c[0].equals("url");
            JSONObject p = url ? new JSONObject().put("urls", new org.json.JSONArray().put("tel:1").put(c[1]))
                    : new JSONObject().put("selectors", new org.json.JSONArray().put(new JSONObject().put("text_regex", "a.*b"))
                            .put(new JSONObject().put(c[0], c[1])));
            JSONObject out = rpc.dispatch("check", p, SystemClock.uptimeMillis() + 5000, "test", 0);
            assertEquals(c[1] + ": " + out, c[2], out.optString("error_code"));
            assertEquals(c[1] + ": " + out, 1, out.optInt("at"));
        }
    }
}
