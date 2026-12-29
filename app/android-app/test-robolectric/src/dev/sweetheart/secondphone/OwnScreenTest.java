package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.AlertDialog;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.os.Bundle;
import android.os.SystemClock;
import android.view.InputDevice;
import android.view.MotionEvent;
import android.view.SurfaceView;
import android.view.View;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityNodeInfo;
import android.widget.EditText;
import android.widget.Switch;
import android.widget.TextView;
import java.time.Duration;
import java.util.Arrays;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.shadows.ShadowToast;
import org.robolectric.util.ReflectionHelpers;

/** The switch "AIs use SecondPhone's screen": what it opens, what stays, and who turns it on. */
@RunWith(RobolectricTestRunner.class)
public class OwnScreenTest {
    private static final String OWN = BridgeService.PACKAGE;
    private static final String SWITCH = "AIs use SecondPhone's screen";
    /** MotionEvent.FLAG_IS_ACCESSIBILITY_EVENT: Android puts it on a gesture of an accessibility service. */
    private static final int BY_ACCESSIBILITY = 0x800;

    private A11y a;
    private RpcDispatcher rpc;

    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        A11y.reset();
        a = new A11y();
        PhoneAccessibilityService.instance = a.service;
        rpc = new RpcDispatcher(a.service);
    }

    private JSONObject ask(String action, String params) throws Exception {
        return rpc.dispatch(action, new JSONObject(params), SystemClock.uptimeMillis() + 5000, "test", 0);
    }

    private void ownWindow() {
        a.clear().app("SecondPhone", Node.of(OWN, "FrameLayout", 0, 0, 320, 470).add(
                Node.of(OWN, "Button", 40, 200, 140, 260).text("47").click(),
                Node.of(OWN, "FrameLayout", 0, 300, 320, 400).id(OWN + ":id/activity_log").add(
                        Node.of(OWN, "TextView", 0, 300, 320, 400).text("Claude tapped 3 times"))));
    }

    private static <T> T field(Screen s, String name) {
        return ReflectionHelpers.getField(s.activity, name);
    }

    private static Screen home() {
        return Screen.launch(new Transcript()).refresh();
    }

    /** One whose views are in a window, so that what they post to themselves runs. */
    private static Screen homeInItsWindow() {
        Screen s = home();
        ReflectionHelpers.setField(android.app.Activity.class, s.activity, "mDecor", s.activity.getWindow().getDecorView());
        ReflectionHelpers.callInstanceMethod(s.activity, "makeVisible");
        idle(1);
        return s;
    }

    /** A finger on v at the given moment, as Android hands it to the view; the click is the caller's. */
    private static void touch(View v, long at, int flags) {
        for (int action : new int[] {MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP}) {
            MotionEvent.PointerProperties id = new MotionEvent.PointerProperties();
            MotionEvent e = MotionEvent.obtain(at, at, action, 1, new MotionEvent.PointerProperties[] {id},
                    new MotionEvent.PointerCoords[] {new MotionEvent.PointerCoords()}, 0, 0, 1, 1, 3, 0,
                    InputDevice.SOURCE_TOUCHSCREEN, flags);
            View.OnTouchListener l = ReflectionHelpers.getField(ReflectionHelpers.getField(v, "mListenerInfo"), "mOnTouchListener");
            if (l != null) assertFalse("the touch still goes to the view", l.onTouch(v, e));
            e.recycle();
        }
    }

    private static void byHand(View v) {
        touch(v, SystemClock.uptimeMillis(), 0);
        v.performClick();
    }

    private static void inputEnded() {
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
    }

    /** An AI's finger on v while its input runs; the click is the caller's, as late as it likes. */
    private static void touchByAi(View v) {
        AiInputs.Input input = AiInputs.begin(open());
        SystemClock.sleep(20);
        touch(v, SystemClock.uptimeMillis(), BY_ACCESSIBILITY);
        SystemClock.sleep(20);
        AiInputs.end(input, true);
        inputEnded();
    }

    /** What reaches a view when an AI clicks its node: a mark that only our own service puts on. */
    private static void clickByAi(View v) {
        Bundle mark = new Bundle();
        mark.putBoolean(OwnerTap.BY_AI, true);
        v.performAccessibilityAction(AccessibilityNodeInfo.ACTION_CLICK, mark);
    }

    private static void idle(long ms) {
        shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofMillis(ms));
    }

    private static boolean open() {
        return Prefs.ownScreenOpen(TestApp.app());
    }

    // ---- What it opens

    @Test public void offIsTheDefaultAndEveryRefusalNamesTheSwitch() throws Exception {
        assertFalse(open());
        ownWindow();
        String[][] calls = {{"click", "{\"text\":\"47\"}"}, {"click", "{\"x\":90,\"y\":230}"}, {"type", "{\"text\":\"a\"}"},
            {"scroll", "{\"direction\":\"down\"}"}, {"screenshot", "{}"}, {"key", "{\"key\":\"enter\"}"},
            {"drag", "{\"x1\":1,\"y1\":1,\"x2\":90,\"y2\":90}"}, {"read_list", "{}"}, {"wait_still", "{}"}};
        for (String[] c : calls) {
            JSONObject out = ask(c[0], c[1]);
            assertEquals(c[0] + out, "protected_ui", out.optString("error_code"));
            assertEquals(c[0], "not_sent", out.optString("outcome"));
            assertTrue(c[0] + out, out.getString("error").contains(SWITCH));
            assertTrue(c[0] + out, out.getString("error").contains("Protection & activity"));
        }
        JSONObject app = ask("open_app", "{\"app\":\"" + OWN + "\"}");
        assertEquals("blocked_app", app.optString("error_code"));
        assertTrue(app.toString(), app.getString("error").contains(SWITCH));
        assertTrue(app.toString(), app.getString("hint").contains("switch"));
        JSONObject intent = ask("intent", "{\"action\":\"android.intent.action.MAIN\",\"package\":\"" + OWN + "\"}");
        assertEquals("blocked_app", intent.optString("error_code"));
        assertTrue(intent.toString(), intent.getString("error").contains(SWITCH));
        assertFalse(ask("get_tree", "{}").toString().contains("Claude tapped"));
        assertTrue(shadowOf(a.service).getGesturesDispatched().isEmpty());
    }

    @Test public void onOpensTheScreenLikeAnyOther() throws Exception {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        ownWindow();
        a.service.guardScreen(true);
        JSONObject tree = ask("get_tree", "{}");
        assertTrue("the activity log too: " + tree, tree.toString().contains("Claude tapped"));
        for (String[] c : new String[][] {{"key", "{\"key\":\"dpad_down\",\"return_tree\":false}"},
            {"open_app", "{\"app\":\"" + OWN + "\",\"return_tree\":false,\"timeout_ms\":100}"}}) {
            JSONObject out = ask(c[0], c[1]);
            assertFalse(out.toString(), "protected_ui".equals(out.optString("error_code")) || "blocked_app".equals(out.optString("error_code")));
        }
        // The owner's list is still the owner's: another app on it stays closed.
        TestApp.prefs().edit().putString(Prefs.KEY_GUARD_APPS, "com.x8bit.bitwarden").commit();
        a.clear().app("Vault", Node.of("com.x8bit.bitwarden", "View", 0, 0, 320, 470));
        assertEquals("blocked_app", ask("click", "{\"x\":9,\"y\":9}").optString("error_code"));
    }

    @Test public void aPauseStillStopsEverything() throws Exception {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        ownWindow();
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        for (String c : new String[] {"click", "type", "scroll", "screenshot", "get_tree", "key"}) {
            assertEquals(c, "paused", ask(c, "{\"x\":90,\"y\":230}").optString("error_code"));
        }
        assertTrue(shadowOf(a.service).getGesturesDispatched().isEmpty());
    }

    /** Android's own question for screenshots: an AI that opened it must be able to answer it, or the phone is stuck. */
    @Test @Config(sdk = 29) public void theScreenshotQuestionOfOldAndroidsOpensToo() throws Exception {
        long gen = LegacyScreenCapture.beginConsent();
        try {
            a.app("Allow?", Node.of("com.android.systemui", "Button", 0, 0, 320, 470).text("Start now").click());
            assertEquals("protected_ui", ask("get_tree", "{}").optString("error_code"));
            Prefs.setOwnScreenOpen(TestApp.app(), true);
            assertTrue(ask("get_tree", "{}").toString().contains("Start now"));
        } finally {
            LegacyScreenCapture.cancelConsent(gen);
        }
    }

    @Test @Config(sdk = {26, 27, 28, 29, 32, 33}, shadows = HomeScreenTest.RecentsPicture.class)
    public void theWindowsCanBeCapturedOnlyWhileItIsOn() {
        int sdk = android.os.Build.VERSION.SDK_INT;
        boolean secure = sdk < 28 || (sdk >= 30 && sdk < 33);
        HomeScreenTest.RecentsPicture.off = null;
        BridgeState.update(e -> e.phoneApproval = new BridgeState.PhoneApproval("r1", "Claude", "claude.ai", "phone:read",
                Arrays.asList("27", "64", "13")));
        Screen s = home();
        assertEquals(secure, secured(s.activity.getWindow()));
        if (sdk >= 28 && sdk < 30) assertEquals(true, HomeScreenTest.RecentsPicture.off);
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        s.refresh();
        if (sdk >= 28 && sdk < 30) assertEquals(false, HomeScreenTest.RecentsPicture.off);
        assertFalse(secured(s.activity.getWindow()));
        ReflectionHelpers.callInstanceMethod(s.activity, "showPhoneApproval");
        assertFalse(secured(ShadowAlertDialog.getLatestAlertDialog().getWindow()));
        Prefs.setOwnScreenOpen(TestApp.app(), false);
        s.refresh();
        assertEquals(secure, secured(s.activity.getWindow()));
        if (sdk >= 28 && sdk < 30) assertEquals(true, HomeScreenTest.RecentsPicture.off);
        assertTrue("one that is up closes with it", secured(ShadowAlertDialog.getLatestAlertDialog().getWindow()));
    }

    private static boolean secured(android.view.Window w) {
        return (w.getAttributes().flags & WindowManager.LayoutParams.FLAG_SECURE) != 0;
    }

    /** An AI may limit the hub here as with phone_settings; the hour stands for the owner. */
    @Test public void anAiThatLimitsTheHubStartsNoHour() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            Prefs.setOwnScreenOpen(TestApp.app(), true);
            BridgeState.update(e -> e.hubPinCount = 1);
            Screen s = homeInItsWindow();
            Switch w = field(s, "hubWindowSwitch");
            String[] sent = new String[3];
            for (int i = 0; i < 3; i++) {
                Prefs.setHubWindow(TestApp.app(), false);
                s.refresh();
                ControlClient.controlPool.submit(() -> { }).get();
                tsfunnel.takeRequests();
                if (i == 0) clickByAi(w);
                else if (i == 1) { touchByAi(w); SystemClock.sleep(3000); w.performClick(); idle(1); }
                else byHand(w);
                assertTrue(Prefs.hubWindowEnabled(TestApp.app()));
                ControlClient.controlPool.submit(() -> { }).get();
                sent[i] = tsfunnel.takeRequests();
            }
            assertTrue(sent[0], sent[0].contains("{\"limit\":true,\"open\":false}"));
            assertTrue(sent[1], sent[1].contains("{\"limit\":true,\"open\":false}"));
            assertTrue(sent[2], sent[2].contains("{\"limit\":true,\"open\":true}"));
        }
    }

    @Test public void buttonsTakeAnAisTapWhileItIsOn() {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        Prefs.setAgentConnections(TestApp.app(), false);
        Screen s = home();
        inputEnded();
        ((Switch) field(s, "agentConnectionsSwitch")).performClick();
        ((Switch) field(s, "guardSwitch")).performClick();
        assertTrue(Prefs.agentConnectionsEnabled(TestApp.app()));
        assertFalse(Prefs.sensitiveGuardEnabled(TestApp.app()));
    }

    /** A tool that presses for the owner, by a touch or an action of its own, counts as their hand, as before. */
    @Test @Config(sdk = {29, 33, 35}) public void anotherAccessibilityToolPressesForTheOwner() {
        Screen s = homeInItsWindow();
        Switch resume = field(s, "remoteResumeSwitch");
        AiInputs.end(AiInputs.begin(false), true);
        inputEnded();
        touch(resume, SystemClock.uptimeMillis(), BY_ACCESSIBILITY);
        resume.performClick();
        assertFalse("not right after an AI's input", Prefs.remoteResumeEnabled(TestApp.app()));
        idle(1_001);
        touch(resume, SystemClock.uptimeMillis(), BY_ACCESSIBILITY);
        resume.performClick();
        assertTrue("a touch", Prefs.remoteResumeEnabled(TestApp.app()));
        resume.performClick();
        resume.performAccessibilityAction(AccessibilityNodeInfo.ACTION_CLICK, null);
        assertTrue("an action", Prefs.remoteResumeEnabled(TestApp.app()));
        touch(field(s, "ownScreenSwitch"), SystemClock.uptimeMillis(), BY_ACCESSIBILITY);
        ((Switch) field(s, "ownScreenSwitch")).performClick();
        assertTrue(ShadowAlertDialog.getLatestAlertDialog().isShowing());
    }

    /** What our own service sends to SecondPhone's screen carries the mark; what goes to other apps does not. */
    @Test public void ourOwnServiceMarksItsClicks() throws Exception {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        for (String pkg : new String[] {OWN, "com.example.app"}) {
            Node button = Node.of(pkg, "Button", 40, 200, 140, 260).text("47").click();
            Boolean[] marked = {null};
            shadowOf(button.info).setOnPerformActionListener((action, args) -> {
                marked[0] = args != null && args.getBoolean(OwnerTap.BY_AI);
                return true;
            });
            a.clear().app("App", button);
            ask("click", "{\"text\":\"47\",\"return_tree\":false}");
            assertEquals(pkg, OWN.equals(pkg), marked[0]);
        }
    }

    // ---- What stays closed

    @Test public void anAIsTapNeverEndsAPauseOrStartsTheHubsHour() {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        Prefs.setHubWindow(TestApp.app(), true);
        HubWindow.forget();
        Screen s = home();
        BridgeService.setPaused(TestApp.app(), true);
        inputEnded();
        ReflectionHelpers.callInstanceMethod(s.activity, "resume");
        assertTrue("a tap from right before the pause", Prefs.isPaused(TestApp.app()));
        AiInputs.Input input = AiInputs.begin(true);
        MotionEvent up = MotionEvent.obtain(SystemClock.uptimeMillis(), SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, 5, 5, 0);
        AiInputs.end(input, true);
        SystemClock.sleep(5000);
        s.activity.dispatchTouchEvent(up);
        up.recycle();
        assertEquals(-60_000L, (long) ReflectionHelpers.<Long>getStaticField(HubWindow.class, "startedAt"));
    }

    @Test public void onlyTheOwnersHandTurnsOnTheTwoSwitches() {
        for (String name : new String[] {"ownScreenSwitch", "remoteResumeSwitch"}) {
            Prefs.setOwnScreenOpen(TestApp.app(), !name.equals("ownScreenSwitch"));
            Prefs.setRemoteResume(TestApp.app(), false);
            Screen s = home();
            Switch w = field(s, name);
            AlertDialog before = ShadowAlertDialog.getLatestAlertDialog();
            Runnable[] notTheOwner = {
                () -> clickByAi(w),
                () -> { touchByAi(w); w.performClick(); },
                () -> { touchByAi(w); SystemClock.sleep(5000); w.performClick(); },
                () -> { // and so long that it had not even seen the touch
                    AiInputs.Input input = AiInputs.begin(open());
                    long tapped = SystemClock.uptimeMillis();
                    AiInputs.end(input, true);
                    SystemClock.sleep(5000);
                    touch(w, tapped, 0);
                    w.performClick();
                },
                () -> { // Android dropped the mark of a click on its way
                    AiInputs.Input input = AiInputs.begin(open());
                    w.performAccessibilityAction(AccessibilityNodeInfo.ACTION_CLICK, null);
                    AiInputs.end(input, true);
                }};
            for (int i = 0; i < notTheOwner.length; i++) {
                notTheOwner[i].run();
                assertFalse(name + i, w.isChecked());
                assertFalse(name + i, name.equals("ownScreenSwitch") ? open() : Prefs.remoteResumeEnabled(TestApp.app()));
                assertSame(name + i, before, ShadowAlertDialog.getLatestAlertDialog());
                assertEquals(TestApp.app().getString(R.string.toast_owner_only), ShadowToast.getTextOfLatestToast());
                SystemClock.sleep(5000);
            }
        }
    }

    @Test public void theOwnerTurnsItOnOnceAfterTheWarningAndAnyoneTurnsItOff() throws Exception {
        Screen s = home();
        Switch w = field(s, "ownScreenSwitch");
        byHand(w);
        AlertDialog ask = ShadowAlertDialog.getLatestAlertDialog();
        assertEquals(TestApp.app().getString(R.string.own_screen_risk), shadowOf(ask).getMessage());
        assertFalse("not before the answer", open() || w.isChecked());
        clickByAi(ask.getButton(AlertDialog.BUTTON_POSITIVE));
        idle(1000);
        assertFalse("the answer is the owner's too", open());
        assertTrue(ask.isShowing());
        byHand(ask.getButton(AlertDialog.BUTTON_POSITIVE));
        shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofSeconds(1));
        assertTrue(open());
        assertTrue(w.isChecked());
        inputEnded();
        w.performClick();
        assertFalse(open());
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        JSONObject by = new JSONObject().put("setting", "switch").put("name", "ai_own_screen");
        assertEquals("{\"ok\":false}", rpc.dispatch("apply_setting", new JSONObject(by.toString()).put("value", "on"), 0, "Claude", 0).toString());
        assertEquals("{\"ok\":true,\"changed\":true}", rpc.dispatch("apply_setting", by.put("value", "off"), 0, "Claude", 0).toString());
        assertFalse(open());
    }

    /** The code is drawn where Android leaves it out of every picture; the rest of the screen is not touched. */
    @Test public void theCodeAndTheWebhookAreMaskedWhileItIsOn() {
        Prefs.saveWebhook(TestApp.app(), "https://hooks.example/T0/abc", "s3cr3t-s3cr3t", "");
        String code = TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Screen s = home();
        TextView plain = field(s, "codeText");
        EditText url = field(s, "webhookUrlInput"), secret = field(s, "webhookSecretInput");
        assertEquals("123 456", plain.getText().toString());
        assertEquals("https://hooks.example/T0/abc", shown(url));

        byHand((Switch) field(s, "ownScreenSwitch"));
        SecretText masked = field(s, "codeMasked");
        assertEquals("from the question on: Android may keep a picture of this moment", "", plain.getText().toString());
        assertEquals("", shown(url).replace("\u2022", ""));
        ShadowAlertDialog.getLatestAlertDialog().cancel();
        idle(10);
        assertEquals("answered no", "123 456", plain.getText().toString());
        assertEquals("https://hooks.example/T0/abc", shown(url));
        byHand((Switch) field(s, "ownScreenSwitch"));
        byHand(ShadowAlertDialog.getLatestAlertDialog().getButton(AlertDialog.BUTTON_POSITIVE));
        assertFalse("still closed while the old picture may be up", open());
        assertEquals("masked first", "", plain.getText().toString());
        shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofSeconds(1));
        assertTrue(open());
        assertEquals(View.GONE, plain.getVisibility());
        assertEquals(View.VISIBLE, masked.getVisibility());
        assertEquals("123 456", ReflectionHelpers.getField(masked, "text"));
        // SurfaceControl.SECURE: Android leaves this surface, and only this one, black in every picture.
        assertEquals(0x80, ReflectionHelpers.<Integer>getField((SurfaceView) masked, "mSurfaceFlags") & 0x80);
        AccessibilityNodeInfo node = masked.createAccessibilityNodeInfo();
        assertFalse(String.valueOf(node).contains("123"));
        for (EditText e : new EditText[] {url, secret}) {
            assertEquals("", shown(e).replace("\u2022", ""));
            e.append("Z");
            // What the field draws now; asking for a new transformation would forget the letter just typed.
            assertFalse("not even the letter just typed",
                    ReflectionHelpers.getField(e, "mTransformed").toString().contains("Z"));
        }

        // Copying it would take it out from behind the mask.
        android.content.ClipboardManager cm = TestApp.app().getSystemService(android.content.ClipboardManager.class);
        TextView copy = field(s, "copyCodeLink");
        clickByAi(copy);
        assertNull(cm.getPrimaryClip());
        assertEquals(TestApp.app().getString(R.string.toast_copy_owner_only), ShadowToast.getTextOfLatestToast());
        byHand(copy);
        assertEquals(code, cm.getPrimaryClip().getItemAt(0).getText().toString());

        ((Switch) field(s, "ownScreenSwitch")).performClick();
        s.refresh();
        assertEquals("123 456", plain.getText().toString());
        assertEquals("", ReflectionHelpers.getField(masked, "text"));
        assertTrue(shown(url).startsWith("https://hooks.example/"));
    }

    private static String shown(EditText e) {
        return e.getTransformationMethod() == null ? e.getText().toString()
                : e.getTransformationMethod().getTransformation(e.getText(), e).toString();
    }

    /** Whoever pressed, and what they were allowed then, holds until the click, also when the switch goes off between. */
    @Test public void aCopyThatWaitsWhileTheSwitchGoesOffIsStillAnAis() throws Exception {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Screen s = homeInItsWindow();
        android.content.ClipboardManager cm = TestApp.app().getSystemService(android.content.ClipboardManager.class);
        TextView copy = field(s, "copyCodeLink");
        JSONObject off = new JSONObject("{\"setting\":\"switch\",\"name\":\"ai_own_screen\",\"value\":\"off\"}");

        touchByAi(copy);
        assertTrue(rpc.dispatch("apply_setting", off, 0, "Claude", 0).getBoolean("changed"));
        SystemClock.sleep(3000);
        copy.performClick();
        assertNull("the touch had arrived", cm.getPrimaryClip());

        Prefs.setOwnScreenOpen(TestApp.app(), true);
        AiInputs.Input input = AiInputs.begin(true);
        long tapped = SystemClock.uptimeMillis();
        AiInputs.end(input, true);
        rpc.dispatch("apply_setting", off, 0, "Claude", 0);
        touch(copy, tapped, 0);
        copy.performClick();
        assertNull("the touch had not arrived either", cm.getPrimaryClip());
        clickByAi(copy);
        assertNull("nor had its click", cm.getPrimaryClip());

        idle(1_001);
        byHand(copy);
        assertEquals(TestApp.PAIRING_CODE, cm.getPrimaryClip().getItemAt(0).getText().toString());
    }

    // ---- Turning it on while the screen is made anew

    /** Stands in for the display: draws each started MainActivity late, and notes what is on it when the switch goes on. */
    private static final class Display implements android.app.Application.ActivityLifecycleCallbacks,
            android.content.SharedPreferences.OnSharedPreferenceChangeListener, OwnScreenGate.Frames {
        /** Each screen that is up, with the code in its last picture; "nothing yet" before the first. */
        final java.util.Map<MainActivity, String> pictures = new java.util.LinkedHashMap<>();
        String atOpening = "";
        long drawMs = 5;

        @Override public void next(View decor, Runnable shown) {
            new android.os.Handler(android.os.Looper.getMainLooper()).postDelayed(() -> {
                for (MainActivity m : pictures.keySet()) {
                    if (m.getWindow().getDecorView() == decor) pictures.put(m, "code " + text(m, "codeText"));
                }
                shown.run();
            }, drawMs);
        }

        @Override public void onSharedPreferenceChanged(android.content.SharedPreferences p, String key) {
            if (!Prefs.KEY_OWN_SCREEN.equals(key) || !open()) return;
            atOpening += pictures.values();
            for (MainActivity m : pictures.keySet()) atOpening += " now " + text(m, "codeText");
        }

        @Override public void onActivityStarted(android.app.Activity a) {
            if (a instanceof MainActivity) pictures.put((MainActivity) a, "nothing yet");
        }

        @Override public void onActivityStopped(android.app.Activity a) {
            pictures.remove(a);
        }

        @Override public void onActivityCreated(android.app.Activity a, Bundle b) { }
        @Override public void onActivityResumed(android.app.Activity a) { }
        @Override public void onActivityPaused(android.app.Activity a) { }
        @Override public void onActivitySaveInstanceState(android.app.Activity a, Bundle b) { }
        @Override public void onActivityDestroyed(android.app.Activity a) { }
    }

    /**
     * The switch goes on only once every screen that is up has shown a picture with the mask, however long that takes
     * and however often Android makes the screen anew meanwhile.
     */
    @Test @Config(sdk = {28, 30, 33, 35}, qualifiers = "w411dp-h900dp-port-xhdpi")
    public void aTurnOfThePhoneWhileItOpensShowsNoCode() throws Exception {
        TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Display display = new Display();
        OwnScreenGate.resetForTest(display);
        TestApp.app().registerActivityLifecycleCallbacks(display);
        TestApp.prefs().registerOnSharedPreferenceChangeListener(display);
        try {
            for (long drawMs : new long[] {5, 2000}) {
                for (int[] turns : new int[][] {{}, {0}, {3}, {100}, {240}, {0, 0, 100}}) {
                    String when = "turned after " + Arrays.toString(turns) + " ms, drawn after " + drawMs;
                    display.drawMs = drawMs;
                    display.atOpening = "";
                    Prefs.setOwnScreenOpen(TestApp.app(), false);
                    ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).setup();
                    idle(20);
                    assertEquals("123 456", text(c.get(), "codeText"));
                    byHand(ReflectionHelpers.<Switch>getField(c.get(), "ownScreenSwitch"));
                    byHand(ShadowAlertDialog.getLatestAlertDialog().getButton(AlertDialog.BUTTON_POSITIVE));
                    for (int before : turns) {
                        idle(before);
                        MainActivity old = c.get();
                        c.recreate();
                        assertNotSame(old, c.get());
                        assertEquals(when, "", text(c.get(), "codeText"));
                    }
                    if (drawMs > 1000) assertFalse("not by the time: " + when, open());
                    idle(5000);
                    assertTrue("it opens after all, " + when, open());
                    assertEquals(when, "[code ] now ", display.atOpening);
                    assertEquals(android.os.Build.VERSION.SDK_INT < 30 ? "" : "123 456",
                            ReflectionHelpers.getField(ReflectionHelpers.getField(c.get(), "codeMasked"), "text"));
                    c.pause().stop().destroy();
                }
            }
        } finally {
            TestApp.app().unregisterActivityLifecycleCallbacks(display);
            TestApp.prefs().unregisterOnSharedPreferenceChangeListener(display);
        }
    }

    /** With SecondPhone gone right after the tap nobody can say what is still up: it stays off. */
    @Test public void aScreenThatIsGoneOpensNothing() {
        ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).setup();
        idle(20);
        byHand(ReflectionHelpers.<Switch>getField(c.get(), "ownScreenSwitch"));
        byHand(ShadowAlertDialog.getLatestAlertDialog().getButton(AlertDialog.BUTTON_POSITIVE));
        c.pause().stop().destroy();
        idle(2000);
        assertFalse(open());
        assertEquals("and the next one shows the owner what they had", false, ReflectionHelpers.callInstanceMethod(home().activity, "masked"));
    }

    private static String text(MainActivity m, String field) {
        return ReflectionHelpers.<TextView>getField(m, field).getText().toString();
    }

    /** There, one secure surface keeps the owner from every picture of the screen, so it is up only while they look. */
    @Test @Config(sdk = {26, 27, 28, 29, 30, 33}) public void oldAndroidsShowTheMaskedCodeOnlyWhenAsked() {
        boolean folds = android.os.Build.VERSION.SDK_INT < 30;
        TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Screen s = homeInItsWindow();
        View masked = field(s, "codeMasked");
        TextView view = field(s, "viewCodeLink"), plain = field(s, "codeText");
        assertEquals("closed: the code is simply there", "123 456", plain.getText().toString());
        assertEquals(View.GONE, view.getVisibility());

        Prefs.setOwnScreenOpen(TestApp.app(), true);
        s.refresh();
        assertEquals("", plain.getText().toString());
        assertEquals(folds ? View.GONE : View.VISIBLE, masked.getVisibility());
        assertEquals(folds ? "" : "123 456", ReflectionHelpers.getField(masked, "text"));
        assertEquals(folds ? View.VISIBLE : View.GONE, view.getVisibility());
        if (!folds) return;

        // An AI may press it as well: it gets the same black surface as everywhere.
        clickByAi(view);
        assertEquals("", plain.getText().toString());
        assertEquals(View.VISIBLE, masked.getVisibility());
        assertEquals("123 456", ReflectionHelpers.getField(masked, "text"));
        assertEquals(TestApp.app().getString(R.string.action_hide), view.getText().toString());
        byHand(view);
        assertEquals(View.GONE, masked.getVisibility());
        assertEquals("", ReflectionHelpers.getField(masked, "text"));
        assertEquals(TestApp.app().getString(R.string.action_view), view.getText().toString());

        byHand(view);
        Prefs.setOwnScreenOpen(TestApp.app(), false);
        s.refresh();
        assertEquals("123 456", plain.getText().toString());
        assertEquals(View.GONE, view.getVisibility());
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        s.refresh();
        assertEquals("folded anew", View.GONE, masked.getVisibility());
    }

    @Test @Config(sdk = {26, 27, 28, 35}) public void freshInstallMasksBeforeShowingTheFirstScreen() {
        TestApp.prefs().edit().clear().commit();
        DroidPodApplication.initializeConnections(TestApp.prefs(), true);
        assertTrue(open());
        Prefs.saveWebhook(TestApp.app(), "https://hooks.example/T0/abc", "s3cr3t-s3cr3t", "");
        TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Screen s = Screen.launch(new Transcript());
        assertTrue(((Switch) field(s, "ownScreenSwitch")).isChecked());
        assertEquals("", ((TextView) field(s, "codeText")).getText().toString());
        for (String input : new String[] {"webhookUrlInput", "webhookSecretInput"}) {
            EditText v = field(s, input);
            assertTrue(shown(v).length() > 0);
            assertEquals("", shown(v).replace("\u2022", ""));
        }
        TextView notice = field(s, "ownScreenNotice");
        assertEquals(View.VISIBLE, notice.getVisibility());
        assertTrue(notice.getText().toString().contains("Protection & activity"));
        Prefs.setOwnScreenOpen(TestApp.app(), false);
        s.refresh();
        assertEquals(View.GONE, notice.getVisibility());
    }

    /** An app that starts with the switch on never shows the code unmasked, and an update keeps the switch. */
    @Test public void itIsMaskedFromTheFirstFrame() {
        Prefs.setOwnScreenOpen(TestApp.app(), true);
        String code = TestApp.openPairingFixture();
        BridgeState.update(e -> e.mcpUrl = "https://phone.example/mcp");
        Screen s = Screen.launch(new Transcript());
        assertEquals("", ((TextView) field(s, "codeText")).getText().toString());
        assertEquals("123 456", ReflectionHelpers.getField(field(s, "codeMasked"), "text"));
        assertTrue(((Switch) field(s, "ownScreenSwitch")).isChecked());
    }

    @Test @GraphicsMode(GraphicsMode.Mode.NATIVE) public void theOwnerSeesTheCode() {
        SecretText v = new SecretText(home().activity, 28, Color.BLACK, Color.WHITE);
        v.setText("123456");
        v.measure(View.MeasureSpec.makeMeasureSpec(600, View.MeasureSpec.AT_MOST), View.MeasureSpec.UNSPECIFIED);
        assertTrue(v.getMeasuredWidth() > 60 && v.getMeasuredHeight() > 20);
        Bitmap b = Bitmap.createBitmap(v.getMeasuredWidth(), v.getMeasuredHeight(), Bitmap.Config.ARGB_8888);
        v.paint(new android.graphics.Canvas(b));
        int dark = 0;
        for (int x = 0; x < b.getWidth(); x++) for (int y = 0; y < b.getHeight(); y++) if (Color.red(b.getPixel(x, y)) < 90) dark++;
        assertTrue("drawn: " + dark, dark > 50);
    }
}
