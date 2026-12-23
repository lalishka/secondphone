package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

import android.view.accessibility.AccessibilityNodeInfo;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/**
 * Selectors on real-world layouts found while driving a phone: list rows
 * whose label is a sibling of their button, nested class names, Unicode
 * spaces in times, find keeping earlier node_ids, wait on a selector, and
 * read_list finding the rows of a list wrapped in app bars or tall wrappers.
 */
@RunWith(RobolectricTestRunner.class)
public class SelectorRowsTest {
    private static final String CLOCK = "com.android.deskclock";

    @Before
    public void freshInstall() {
        TestApp.reset();
        A11y.reset();
        org.robolectric.shadows.ShadowSystemClock.advanceBy(java.time.Duration.ofSeconds(5));
    }

    private static Node view(String pkg, String cls, int l, int t, int r, int b) {
        return Node.of(pkg, cls.contains(".") ? cls : "android.widget." + cls, l, t, r, b);
    }

    /** Clock's alarm list: each row is a plain ViewGroup holding the time and an Expand button. */
    private static Node alarms() {
        String p = CLOCK;
        Node list = view(p, "androidx.recyclerview.widget.RecyclerView", 0, 60, 320, 470).scroll().id(p + ":id/alarm_recycler_view");
        list.add(
                view(p, "android.view.ViewGroup", 0, 60, 320, 160).add(
                        view(p, "TextView", 16, 70, 200, 120).text("\uc624\uc804\u200a7:45").id(p + ":id/digital_clock"),
                        view(p, "ImageButton", 260, 80, 310, 130).desc("Expand").click().id(p + ":id/arrow"),
                        view(p, "Switch", 200, 80, 250, 130).click().check(true).id(p + ":id/onoff")),
                view(p, "android.view.ViewGroup", 0, 160, 320, 260).add(
                        view(p, "TextView", 16, 170, 200, 220).text("\uc624\uc804\u200a8:30").id(p + ":id/digital_clock"),
                        view(p, "ImageButton", 260, 180, 310, 230).desc("Expand").click().id(p + ":id/arrow"),
                        view(p, "Switch", 200, 180, 250, 230).click().check(false).id(p + ":id/onoff")));
        Node picker = view(p, "android.widget.RadialTimePickerView$RadialPickerTouchHelper", 0, 270, 320, 300).desc("Hour picker");
        return view(p, "FrameLayout", 0, 0, 320, 470).add(
                view(p, "TextView", 16, 10, 200, 50).text("Alarm").id(p + ":id/title"), list, picker);
    }

    private static JSONObject find(A11y a, String params) throws Exception {
        return a.service.find(new JSONObject(params));
    }

    /** resolveSelector, as click uses it; returns the target's class and top, or the error code. */
    private static String resolve(A11y a, String params) throws Exception {
        JSONObject p = new JSONObject(params);
        Selector sel = PhoneAccessibilityService.selectorFrom(p);
        Method m = PhoneAccessibilityService.class.getDeclaredMethod(
                "resolveSelector", Selector.class, boolean.class, boolean.class, JSONObject.class);
        m.setAccessible(true);
        try {
            AccessibilityNodeInfo n = (AccessibilityNodeInfo) m.invoke(a.service, sel, false, false, p);
            android.graphics.Rect r = new android.graphics.Rect();
            n.getBoundsInScreen(r);
            return n.getClassName() + "@" + r.top;
        } catch (InvocationTargetException e) {
            if (!(e.getCause() instanceof BridgeException)) throw e;
            return ((BridgeException) e.getCause()).code;
        }
    }

    /** What resolveNode makes of a node_id: "ok" or the error code. */
    private static String resolveId(A11y a, int nodeId) throws Exception {
        Method m = PhoneAccessibilityService.class.getDeclaredMethod("resolveNode", int.class);
        m.setAccessible(true);
        try {
            m.invoke(a.service, nodeId);
            return "ok";
        } catch (InvocationTargetException e) {
            if (!(e.getCause() instanceof BridgeException)) throw e;
            return ((BridgeException) e.getCause()).code;
        }
    }

    @Test
    public void withinFindsTheRowAroundASiblingLabel() throws Exception {
        A11y a = new A11y();
        a.app("Clock", alarms());
        assertEquals("the button beside 7:45, not the one beside 8:30",
                "android.widget.ImageButton@80", resolve(a, "{\"desc\":\"Expand\",\"within\":\"\uc624\uc804 7:45\"}"));
        assertEquals("android.widget.ImageButton@180",
                resolve(a, "{\"desc\":\"Expand\",\"within\":{\"text\":\"8:30\"}}"));
        assertEquals("android.widget.Switch@180",
                resolve(a, "{\"class\":\"Switch\",\"within\":{\"text_regex\":\"8:30$\"}}"));
        assertEquals("a row label that matches nothing", "no_match",
                resolve(a, "{\"desc\":\"Expand\",\"within\":\"9:00\"}"));
        assertEquals("a label in both rows is never guessed between", "ambiguous_selector",
                resolve(a, "{\"desc\":\"Expand\",\"within\":\"\uc624\uc804\"}"));
        JSONObject r = find(a, "{\"desc\":\"Expand\",\"within\":\"7:45\"}");
        assertEquals(1, r.getInt("count"));
        // A container that holds the target itself still works as before.
        assertEquals("android.widget.ImageButton@80",
                resolve(a, "{\"desc\":\"Expand\",\"within\":\"#alarm_recycler_view\",\"index\":0}"));
    }

    @Test
    public void findKeepsTheIdsOfAnUnchangedScreen() throws Exception {
        A11y a = new A11y();
        a.app("Clock", alarms());
        JSONObject tree = a.service.captureScreen(new JSONObject("{\"format\":\"json\"}"));
        int fromTree = tree.getJSONArray("nodes").getJSONObject(0).getInt("node_id");
        int first = find(a, "{\"desc\":\"Expand\",\"index\":0}").getJSONArray("matches").getJSONObject(0).getInt("node_id");
        int second = find(a, "{\"text\":\"8:30\"}").getJSONArray("matches").getJSONObject(0).getInt("node_id");
        assertEquals("an id from the tree survives a find", "ok", resolveId(a, fromTree));
        assertEquals("an id from the first find survives a second", "ok", resolveId(a, first));
        assertEquals("ok", resolveId(a, second));
        assertEquals("the same node keeps its id", first,
                find(a, "{\"desc\":\"Expand\",\"index\":0}").getJSONArray("matches").getJSONObject(0).getInt("node_id"));

        // After an input the next find starts a fresh tree: the old ids go stale.
        a.service.noteInput();
        int fresh = find(a, "{\"desc\":\"Expand\",\"index\":0}").getJSONArray("matches").getJSONObject(0).getInt("node_id");
        assertTrue(fresh != first);
        assertEquals("stale_node", resolveId(a, first));
        assertEquals("ok", resolveId(a, fresh));

        // Another window in front: a fresh tree as well.
        a.clear().app("Clock", alarms());
        int other = find(a, "{\"desc\":\"Expand\",\"index\":0}").getJSONArray("matches").getJSONObject(0).getInt("node_id");
        assertTrue(other / 1000 != fresh / 1000);
        assertEquals("stale_node", resolveId(a, fresh));
    }

    private static int firstId(JSONObject found) throws Exception {
        return found.getJSONArray("matches").getJSONObject(0).getInt("node_id");
    }

    /** A view that changed in place keeps no old id: find gives it a new one and the old one is stale. */
    @Test
    public void findGivesANewIdToAViewThatChanged() throws Exception {
        A11y a = new A11y();
        Node label = view(CLOCK, "TextView", 16, 300, 300, 340).text("Snooze 5 min").id(CLOCK + ":id/snooze");
        a.app("Clock", alarms().add(label));
        int before = firstId(find(a, "{\"res_id\":\"snooze\"}"));
        assertEquals("ok", resolveId(a, before));
        label.text("Snooze 10 min");
        int after = firstId(find(a, "{\"res_id\":\"snooze\"}"));
        assertTrue("a changed view gets a new id", after != before);
        assertEquals("the same tree", before / 1000, after / 1000);
        assertEquals("ok", resolveId(a, after));
        assertEquals("stale_node", resolveId(a, before));
        assertEquals("an unchanged view keeps its id", after, firstId(find(a, "{\"res_id\":\"snooze\"}")));

        // A tree with too few ids left starts a fresh one rather than giving none.
        Object gen = ReflectionHelpers.getField(a.service, "current");
        java.util.List<Object> entries = ReflectionHelpers.getField(gen, "entries");
        while (entries.size() < 995) entries.add(null);
        int fresh = firstId(find(a, "{\"res_id\":\"snooze\"}"));
        assertTrue("a fresh tree: " + fresh, fresh > 0 && fresh / 1000 != after / 1000);
        assertEquals("ok", resolveId(a, fresh));
    }

    /** Two rows in one section of a list: the button of the neighbouring row is never taken. */
    @Test
    public void withinNeverTakesTheButtonOfANeighbouringRow() throws Exception {
        String p = CLOCK;
        Node list = view(p, "androidx.recyclerview.widget.RecyclerView", 0, 60, 320, 470).scroll();
        list.add(view(p, "android.view.ViewGroup", 0, 60, 320, 260).id(p + ":id/section").add(
                view(p, "android.view.ViewGroup", 0, 60, 320, 160).add(
                        view(p, "TextView", 16, 70, 200, 120).text("07:45"),
                        view(p, "TextView", 16, 120, 200, 150).text("Weekdays")),
                view(p, "android.view.ViewGroup", 0, 160, 320, 260).add(
                        view(p, "TextView", 16, 170, 200, 220).text("08:30"),
                        view(p, "Button", 220, 180, 310, 230).text("Delete").click())));
        A11y a = new A11y();
        a.app("Clock", view(p, "FrameLayout", 0, 0, 320, 470).add(list));
        assertEquals("07:45's row has no Delete", "no_match",
                resolve(a, "{\"text\":\"Delete\",\"within\":\"07:45\"}"));
        assertEquals("android.widget.Button@180",
                resolve(a, "{\"text\":\"Delete\",\"within\":\"08:30\"}"));
        try {
            a.service.click(new JSONObject("{\"text\":\"Delete\",\"within\":\"07:45\",\"return_tree\":false}"));
            fail("click must not reach the other row's button");
        } catch (BridgeException e) {
            assertEquals("no_match", e.code);
            assertEquals(BridgeException.NOT_SENT, e.outcome);
        }

        // Even when the neighbouring row has a different container class and carries only a button.
        Node list2 = view(p, "androidx.recyclerview.widget.RecyclerView", 0, 60, 320, 470).scroll();
        list2.add(view(p, "android.view.ViewGroup", 0, 60, 320, 260).id(p + ":id/section").add(
                view(p, "android.view.ViewGroup", 0, 60, 320, 160).add(
                        view(p, "TextView", 16, 70, 200, 120).text("07:45")),
                view(p, "LinearLayout", 0, 160, 320, 260).add(
                        view(p, "Button", 220, 180, 310, 230).text("Delete").click())));
        a.clear().app("Clock", view(p, "FrameLayout", 0, 0, 320, 470).add(list2));
        assertEquals("button-only neighbour row is never clicked", "no_match",
                resolve(a, "{\"text\":\"Delete\",\"within\":\"07:45\"}"));
    }

    /** A key that shows nothing (NBSP, hair space, zero-width characters) is refused, not matched everywhere. */
    @Test
    public void blankTextsAreRefused() throws Exception {
        A11y a = new A11y();
        a.app("Clock", alarms());
        long deadline = android.os.SystemClock.uptimeMillis() + 20_000;
        String[] blanks = {"\\u00a0", "\\u200a\\u200b", "\\u200c\\u200d\\u2060\\ufeff", " \\u3000 "};
        for (String b : blanks) {
            String[] calls = {
                "find:{\"text\":\"" + b + "\"}",
                "find:{\"desc\":\"" + b + "\"}",
                "find:{\"hint\":\"" + b + "\"}",
                "click:{\"text\":\"" + b + "\"}",
                "click:{\"desc\":\"Expand\",\"within\":\"" + b + "\"}",
                "click:{\"desc\":\"Expand\",\"within\":{\"text\":\"" + b + "\"}}",
                "wait:{\"text\":\"" + b + "\",\"timeout_ms\":0}",
                "wait:{\"text\":\"Alarm\",\"within\":\"" + b + "\",\"timeout_ms\":0}",
                "wait:{\"text\":\"Alarm\",\"within\":{\"text\":\"" + b + "\"},\"timeout_ms\":0}",
                "wait:{\"text_gone\":\"" + b + "\",\"timeout_ms\":0}",
                "scroll:{\"until_text\":\"" + b + "\"}",
                "read_list:{\"stop_on_text\":\"" + b + "\"}",
                "read_list:{\"within\":\"" + b + "\"}",
                "read_list:{\"group_selector\":\"" + b + "\"}",
                "read_list:{\"item_res_id\":\"" + b + "\"}",
            };
            for (String c : calls) {
                String action = c.substring(0, c.indexOf(':'));
                JSONObject params = new JSONObject(c.substring(c.indexOf(':') + 1));
                try {
                    switch (action) {
                        case "find": a.service.find(params); break;
                        case "click": a.service.click(params); break;
                        case "wait": a.service.waitFor(params, deadline); break;
                        case "scroll": a.service.scroll(params, deadline); break;
                        default: a.service.readList(params, deadline);
                    }
                    fail(c + " was accepted");
                } catch (BridgeException e) {
                    assertEquals(c, "invalid_args", e.code);
                }
            }
        }
        // Explicit empty strings and wrong types for scope/filter parameters are refused too.
        String[] explicitEmpty = {
            "click:{\"desc\":\"Expand\",\"within\":\"\"}",
            "click:{\"desc\":\"Expand\",\"within\":42}",
            "wait:{\"text\":\"Alarm\",\"within\":\"\",\"timeout_ms\":0}",
            "wait:{\"text\":\"Alarm\",\"within\":42,\"timeout_ms\":0}",
            "read_list:{\"within\":\"\"}",
            "read_list:{\"group_selector\":\"\"}",
            "read_list:{\"item_res_id\":\"\"}",
            "read_list:{\"item_res_id\":42}",
        };
        for (String c : explicitEmpty) {
            String action = c.substring(0, c.indexOf(':'));
            JSONObject params = new JSONObject(c.substring(c.indexOf(':') + 1));
            try {
                switch (action) {
                    case "click": a.service.click(params); break;
                    case "wait": a.service.waitFor(params, deadline); break;
                    default: a.service.readList(params, deadline);
                }
                fail(c + " was accepted");
            } catch (BridgeException e) {
                assertEquals(c, "invalid_args", e.code);
            }
        }
        // A blank key beside a real one is just left out.
        assertEquals(2, find(a, "{\"text\":\"\\u00a0\",\"res_id\":\"onoff\"}").getInt("count"));
    }
}
