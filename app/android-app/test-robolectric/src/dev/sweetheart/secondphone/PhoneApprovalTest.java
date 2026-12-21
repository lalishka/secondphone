package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertTrue;

import android.app.AlertDialog;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.Button;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;

/** One-tap approval: a waiting consent shows three numbers in SecondPhone's own, protected window. */
@RunWith(RobolectricTestRunner.class)
public class PhoneApprovalTest {
    @Before
    public void setUp() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
    }

    private static void waiting() {
        BridgeState.update(e -> e.phoneApproval = new BridgeState.PhoneApproval("ref1", "Claude",
                "claude.ai", "phone:read phone:control", Arrays.asList("27", "64", "13")));
    }

    private static List<Button> numberButtons(View v, List<Button> out) {
        if (v instanceof Button && ((Button) v).getText().toString().matches("\\d\\d")) out.add((Button) v);
        if (v instanceof ViewGroup) {
            for (int i = 0; i < ((ViewGroup) v).getChildCount(); i++) numberButtons(((ViewGroup) v).getChildAt(i), out);
        }
        return out;
    }

    @Test
    public void parsesOnlyAWellFormedRequest() throws Exception {
        assertNotNull(ControlClient.parsePhoneApproval(new JSONObject(
                "{\"ref\":\"r\",\"client_name\":\"C\",\"returns_to\":\"h\",\"scope\":\"phone:read\",\"choices\":[\"10\",\"55\",\"99\"]}")));
        assertEquals(null, ControlClient.parsePhoneApproval(new JSONObject("{\"ref\":\"r\",\"choices\":[\"10\",\"55\"]}")));
        assertEquals(null, ControlClient.parsePhoneApproval(new JSONObject("{\"ref\":\"\",\"choices\":[\"10\",\"55\",\"99\"]}")));
        assertEquals(null, ControlClient.parsePhoneApproval(new JSONObject("{\"ref\":\"r\",\"choices\":[\"1\",\"55\",\"99\"]}")));
        assertEquals(null, ControlClient.parsePhoneApproval(null));
    }

    @Test
    public void rightNumberApprovesAndClosesThePairingWindow() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()
                .answer("/control/phone-approval", 200, "{\"ok\":true,\"approved\":true}")) {
            Prefs.rotatePairingCode(TestApp.app());
            waiting();
            ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).create().start().resume();
            ReflectionHelpers.callInstanceMethod(c.get(), "showPhoneApproval");
            AlertDialog d = ShadowAlertDialog.getLatestAlertDialog();
            assertTrue(d.isShowing());
            assertTrue((d.getWindow().getAttributes().flags & WindowManager.LayoutParams.FLAG_SECURE) != 0);
            assertTrue(d.getWindow().getDecorView().getFilterTouchesWhenObscured());
            List<Button> numbers = numberButtons(d.getWindow().getDecorView(), new ArrayList<>());
            assertEquals(3, numbers.size());
            for (Button b : numbers) assertTrue(b.getFilterTouchesWhenObscured());
            assertTrue(d.getButton(AlertDialog.BUTTON_NEGATIVE).getFilterTouchesWhenObscured());
            tsfunnel.takeRequests();
            numbers.get(1).performClick();
            TestApp.settle();
            assertFalse(d.isShowing());
            assertTrue(tsfunnel.takeRequests().contains("POST /control/phone-approval {\"ref\":\"ref1\",\"pick\":\"64\"}"));
            assertEquals("", Prefs.getPairingCode(TestApp.app()));
        }
    }

    @Test
    public void declineSendsAnEmptyPick() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()
                .answer("/control/phone-approval", 200, "{\"ok\":true,\"approved\":false}")) {
            waiting();
            ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).create().start().resume();
            ReflectionHelpers.callInstanceMethod(c.get(), "showPhoneApproval");
            AlertDialog d = ShadowAlertDialog.getLatestAlertDialog();
            tsfunnel.takeRequests();
            d.getButton(AlertDialog.BUTTON_NEGATIVE).performClick();
            TestApp.settle();
            assertTrue(tsfunnel.takeRequests().contains("POST /control/phone-approval {\"ref\":\"ref1\",\"pick\":\"\"}"));
        }
    }

    @Test
    public void aRequestThatGoesAwayTakesItsDialogAlong() {
        waiting();
        ActivityController<MainActivity> c = Robolectric.buildActivity(MainActivity.class).create().start().resume();
        ReflectionHelpers.callInstanceMethod(c.get(), "showPhoneApproval");
        AlertDialog d = ShadowAlertDialog.getLatestAlertDialog();
        assertTrue(d.isShowing());
        BridgeState.update(e -> e.phoneApproval = null);
        ReflectionHelpers.callInstanceMethod(c.get(), "showPhoneApproval");
        assertFalse(d.isShowing());
    }
}
