package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

import android.graphics.Rect;
import android.os.SystemClock;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityWindowInfo;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.time.Duration;
import java.util.HashSet;
import java.util.Set;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowSystemClock;
import org.robolectric.util.ReflectionHelpers;

/**
 * Screens where a node says it is not visible and what is in it is: Compose
 * says so of the holder of every AndroidView while an accessibility service
 * runs. The layouts are the ones real apps showed on a phone.
 */
@RunWith(RobolectricTestRunner.class)
public class VisibilityTest {
    private static final String APP = "com.example.market";
    private static final String WORK = "com.acme.chat";
    private static final String SYSTEM_UI = "com.android.systemui";
    private static final String WEB_VIEW = "android.webkit.WebView";
    private static final String COMPOSE_VIEW = "androidx.compose.ui.platform.ComposeView";
    /** The holder's class as the library names it, and as one app's release build did. */
    private static final String[] HOLDERS = {"androidx.compose.ui.viewinterop.ViewFactoryHolder", "a.b.k"};

    @Before
    public void freshInstall() {
        TestApp.reset();
        A11y.reset();
        ShadowSystemClock.advanceBy(Duration.ofSeconds(5));
    }

    private static Node view(String cls, int l, int t, int r, int b) {
        return Node.of(APP, cls.contains(".") ? cls : "android.widget." + cls, l, t, r, b);
    }

    private static Node holder(String cls, int l, int t, int r, int b) {
        return view(cls, l, t, r, b).invisible();
    }

    /** A Compose screen between its title and its bottom bar: whatever is given fills the middle. */
    private static Node composeScreen(Node middle) {
        return view("FrameLayout", 0, 0, 320, 470).add(
                view(COMPOSE_VIEW, 0, 0, 320, 470).add(
                        view("android.view.View", 0, 0, 320, 470).add(
                                view("TextView", 0, 0, 320, 40).text("Title"),
                                middle,
                                view("Button", 0, 430, 320, 470).click().text("Bottom bar"))));
    }

    /** A web page: the WebView, the page's own root in it, and the page's content. */
    private static Node webPage(Node... content) {
        return view(WEB_VIEW, 0, 40, 320, 430).add(
                view(WEB_VIEW, 0, 40, 320, 430).scroll().add(
                        view("ListView", 0, 40, 320, 430).add(content)));
    }

    private static Node item(int top, String name) {
        return view("Button", 0, top, 320, top + 60).click().text(name);
    }

    private static JSONObject read(A11y a, String params) throws Exception {
        return a.service.captureScreen(new JSONObject(params));
    }

    private static int count(A11y a, String text) throws Exception {
        return a.service.find(new JSONObject().put("text", text)).getInt("count");
    }

    /** The target a click on the selector goes to, as class@top, or the error code. */
    private static String target(A11y a, String params) throws Exception {
        JSONObject p = new JSONObject(params);
        Method m = PhoneAccessibilityService.class.getDeclaredMethod(
                "resolveSelector", Selector.class, boolean.class, boolean.class, JSONObject.class);
        m.setAccessible(true);
        try {
            AccessibilityNodeInfo n = (AccessibilityNodeInfo) m.invoke(
                    a.service, PhoneAccessibilityService.selectorFrom(p), false, false, p);
            Rect r = new Rect();
            n.getBoundsInScreen(r);
            return ScreenTree.shortClass(n.getClassName()) + "@" + r.top;
        } catch (InvocationTargetException e) {
            if (!(e.getCause() instanceof BridgeException)) throw e;
            return ((BridgeException) e.getCause()).code;
        }
    }

    private static void assertInOrder(String seen, String... parts) {
        int at = -1;
        for (String part : parts) {
            int next = seen.indexOf(part);
            assertTrue(part + " is missing or out of order in\n" + seen, next > at);
            at = next;
        }
    }

    // ---- What is read

    @Test
    public void aWebPageInAComposeHolderIsRead() throws Exception {
        for (String cls : HOLDERS) {
            A11y a = new A11y();
            a.app("Market", composeScreen(holder(cls, 0, 40, 320, 430).id(APP + ":id/holder").add(
                    webPage(item(40, "Lamp 30,000"), item(100, "Chair 50,000")))));
            for (String params : new String[] {"{}", "{\"only_interactive\":false}",
                    "{\"format\":\"json\"}", "{\"format\":\"json\",\"only_interactive\":false}"}) {
                JSONObject screen = read(a, params);
                String seen = screen.toString();
                // What is in the holder stays between what comes before and after it.
                assertInOrder(seen, "Title", "Lamp 30,000", "Chair 50,000", "Bottom bar");
                assertFalse("the holder is not a line: " + seen, seen.contains("holder"));
                assertFalse(screen.getBoolean("truncated"));
            }
        }
    }

    // ---- What stays hidden

    @Test
    public void contentOfAHiddenHostStaysHidden() throws Exception {
        // As seen on a phone: the host is transparent, and its content still says it is visible.
        Node page = webPage(item(40, "Secret"));
        page.invisible();
        Node oldCompose = view(COMPOSE_VIEW, 0, 40, 320, 430).invisible().add(
                view("android.view.View", 0, 40, 320, 430).add(item(40, "Secret")));
        // A release build renames the host, and a host of the app's own gives the name of its base class.
        Node renamed = view("a.b.c", 0, 40, 320, 430).invisible().add(
                view("android.view.View", 0, 40, 320, 430).compose().add(item(40, "Secret").compose()));
        Node custom = view("android.view.ViewGroup", 0, 40, 320, 430).invisible().add(
                view("android.view.View", 0, 40, 320, 430).compose().add(item(40, "Secret").compose()));
        // Compose says itself that a part of it is transparent; the View in there does not know.
        Node part = view("android.view.View", 0, 40, 320, 430).compose().invisible().add(
                holder(HOLDERS[1], 0, 40, 320, 430).add(item(40, "Secret")));
        for (Node host : new Node[] {page, oldCompose, renamed, custom, part}) {
            for (Node middle : new Node[] {
                    host,
                    view("FrameLayout", 0, 40, 320, 430).invisible().add(host),
                    holder(HOLDERS[0], 0, 40, 320, 430).add(host)}) {
                A11y a = new A11y();
                a.app("Market", composeScreen(middle));
                String seen = read(a, "{\"only_interactive\":false}").toString();
                assertFalse(seen, seen.contains("Secret"));
                assertInOrder(seen, "Title", "Bottom bar");
                assertEquals(0, count(a, "Secret"));
                assertEquals("no_match", target(a, "{\"text\":\"Secret\"}"));
            }
        }
    }

    // ---- Limits

    /** A node that is not visible, with a child that is not either. */
    private static Node hiddenPair(int top, int bottom) {
        return view("FrameLayout", 0, top, 320, bottom).invisible().add(view("View", 0, top, 320, bottom).invisible());
    }

    @Test
    public void hiddenNodesNeverTakeThePlaceOfVisibleOnes() throws Exception {
        int max = PhoneAccessibilityService.MAX_VISIT;
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SENSITIVE_GUARD, true).commit();

        // A long page: far more nodes below the screen than a read looks at.
        Node page = view("FrameLayout", 0, 0, 320, 470);
        for (int i = 0; i < max + 1; i++) page.add(hiddenPair(470, 470));
        A11y a = new A11y();
        a.app("Page", page.add(item(0, "On screen")));
        JSONObject screen = read(a, "{}");
        assertTrue(screen.toString().contains("On screen"));
        assertFalse("nothing on screen was left out", screen.getBoolean("truncated"));
        assertEquals(1, count(a, "On screen"));
        a.service.guardPixels();

        // As many as the limit allows under a transparent overlay, then one more.
        for (int hidden : new int[] {max, max + 1}) {
            Node root = view("FrameLayout", 0, 0, 320, 470);
            for (int i = 0; i < hidden; i++) root.add(hiddenPair(0, 470));
            a.clear().app("Overlay", root.add(item(0, "On screen")));
            screen = read(a, "{}");
            assertTrue(screen.toString().contains("On screen"));
            assertEquals("says when it did not look everywhere", hidden > max, screen.getBoolean("truncated"));
            assertEquals(1, count(a, "On screen"));
            if (hidden > max) {
                refuses(a, "screenshot_failed");
            } else {
                a.service.guardPixels();
            }
        }
    }

    // ---- Selectors

    // ---- Lists

    private static JSONArray items(A11y a, String params) throws Exception {
        return a.service.readList(new JSONObject(params), SystemClock.uptimeMillis() + 45_000).getJSONArray("items");
    }

    // ---- Waiting for the screen to settle

    // ---- Sensitive App Guard

    private static void refuses(A11y a, String code) throws Exception {
        try {
            a.service.guardPixels();
        } catch (BridgeException e) {
            assertEquals(code, e.code);
            return;
        }
        fail("not refused: " + code);
    }

    @Test
    public void aProtectedAppsViewInAHolderIsLeftOutAndNotCaptured() throws Exception {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SENSITIVE_GUARD, true).commit();
        Prefs.saveSensitiveApps(TestApp.app(), Prefs.sensitiveApps(TestApp.app()).protect(WORK));
        A11y a = new A11y();
        a.app("Home", composeScreen(holder(HOLDERS[0], 0, 40, 320, 430).add(
                item(40, "Weather"),
                Node.of(WORK, "android.widget.FrameLayout", 0, 100, 320, 160).add(
                        Node.of(WORK, "android.widget.TextView", 0, 100, 320, 160).text("Payroll is late")))));
        JSONObject screen = read(a, "{\"only_interactive\":false}");
        assertTrue(screen.toString().contains("Weather"));
        assertFalse(screen.toString().contains("Payroll"));
        assertEquals(1, screen.getInt("hidden_protected"));
        assertEquals(0, count(a, "Payroll"));
        refuses(a, "blocked_app");

        // A holder of the protected app itself is not looked into, and does not count while it shows nothing.
        a.clear().app("Home", composeScreen(Node.of(WORK, HOLDERS[0], 0, 40, 320, 430).invisible().add(
                item(40, "Payroll is late"))));
        screen = read(a, "{\"only_interactive\":false}");
        assertFalse(screen.toString().contains("Payroll"));
        assertFalse(screen.has("hidden_protected"));
        assertEquals(0, count(a, "Payroll"));
    }

    @Test
    public void aProtectedNotificationInAStatusBarHolderIsNotCaptured() throws Exception {
        // Android 17 draws its status bar with Compose, and the old views sit in a holder there.
        Set<String> hidden = new HashSet<>();
        GuardText.add(hidden, "Your code is 493817");
        ReflectionHelpers.setStaticField(NotificationBridgeService.class, "protectedTexts", GuardText.freeze(hidden));
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SENSITIVE_GUARD, true).commit();
        for (String text : new String[] {"Your code is 493817", "Your order shipped"}) {
            A11y a = new A11y();
            a.window(AccessibilityWindowInfo.TYPE_SYSTEM, "Status bar", new Rect(0, 0, 320, 24),
                    Node.of(SYSTEM_UI, "android.widget.FrameLayout", 0, 0, 320, 24).add(
                            Node.of(SYSTEM_UI, HOLDERS[0], 0, 0, 320, 24).invisible().add(
                                    Node.of(SYSTEM_UI, "android.widget.TextView", 0, 0, 320, 24).text(text))));
            a.app("Market", composeScreen(item(40, "Lamp")));
            if (text.contains("code")) {
                refuses(a, "blocked_notification");
            } else {
                a.service.guardPixels();
            }
        }
    }

    @Test
    public void droidPodsOwnSecretsStayOutOfAHolderToo() throws Exception {
        String own = BridgeService.PACKAGE;
        String code = TestApp.openPairingFixture();
        A11y a = new A11y();
        a.app("SecondPhone", Node.of(own, "android.widget.FrameLayout", 0, 0, 320, 470).add(
                Node.of(own, HOLDERS[0], 0, 0, 320, 470).invisible().add(
                        Node.of(own, "android.widget.TextView", 0, 0, 320, 40).text("Code " + code),
                        Node.of(own, "android.widget.LinearLayout", 0, 40, 320, 400).id(own + ":id/activity_log").add(
                                Node.of(own, "android.widget.TextView", 0, 40, 320, 80).text("Other Agent tapped")))));
        for (String params : new String[] {"{}", "{\"format\":\"json\",\"only_interactive\":false}"}) {
            String seen = read(a, params).toString();
            assertTrue(seen, seen.contains("Code "));
            assertFalse(seen, seen.contains(code) || seen.contains("Other Agent") || seen.contains("hidden_protected"));
        }
        assertEquals(0, count(a, "Other Agent tapped"));
        assertEquals(0, count(a, code));
    }
}
