package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.app.AlertDialog;
import android.content.ClipboardManager;
import android.content.Intent;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.EditText;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;

/** Settings, Report a problem: what is filled in, what never is, and that nothing leaves without the owner's tap. */
@RunWith(RobolectricTestRunner.class)
public class ProblemReportScreenTest {
    private static final int WHAT = 0, STEPS = 1, VERSION = 2, DEVICE = 3, ERROR = 4;
    /** Newest first, as tsfunnel answers. The first name is on no list; the pause is the owner's own doing. */
    private static final String LOG = "{\"entries\":["
            + "{\"kind\":\"call\",\"tool\":\"phone_click\",\"client_name\":\"Muse\",\"client_id\":\"c-9f8a\",\"error_code\":\"paused\"},"
            + "{\"kind\":\"call\",\"tool\":\"phone_click\",\"client_name\":\"Muse\",\"client_id\":\"c-9f8a\",\"error_code\":\"com.kakao.talk\"},"
            + "{\"kind\":\"call\",\"tool\":\"phone_type\",\"script\":\"bank-login\",\"client_name\":\"Muse\",\"error_code\":\"wait_timeout\"},"
            + "{\"kind\":\"call\",\"tool\":\"phone_type\",\"client_name\":\"Muse\",\"error_code\":\"no_match\"}]}";

    private FakeTsfunnel tsfunnel;

    @Before
    public void setUp() throws Exception {
        TestApp.reset();
        ShadowAlertDialog.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        TestApp.app().getSharedPreferences(CrashNote.FILE, 0).edit().clear().commit();
        TestApp.openPairingFixture();
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.mcpUrl = "https://k7x2m.sp.log8.kr/mcp";
            e.clientNames = "Muse";
            e.connectedClients = Collections.singletonList(new BridgeState.ConnectedClient("c-9f8a", "Muse", 1L));
        });
        tsfunnel = new FakeTsfunnel().answer("/control/activity", 200, LOG);
    }

    @After
    public void tearDown() throws Exception {
        TestApp.settle();
        tsfunnel.close();
    }

    private Screen open() {
        Screen s = Screen.launch(new Transcript(tsfunnel));
        s.tap("Settings").tap("Report a problem");
        assertTrue(dialog().isShowing());
        return s;
    }

    private static AlertDialog dialog() {
        return ShadowAlertDialog.getLatestAlertDialog();
    }

    private static <V extends View> List<V> all(Class<V> kind) {
        List<V> out = new ArrayList<>();
        collect(dialog().getWindow().getDecorView(), kind, out);
        return out;
    }

    private static <V extends View> void collect(View v, Class<V> kind, List<V> out) {
        if (kind.isInstance(v)) out.add(kind.cast(v));
        if (v instanceof ViewGroup) {
            for (int i = 0; i < ((ViewGroup) v).getChildCount(); i++) collect(((ViewGroup) v).getChildAt(i), kind, out);
        }
    }

    private static EditText field(int n) {
        return all(EditText.class).get(n);
    }

    private static boolean says(String text) {
        for (TextView t : all(TextView.class)) {
            if (ScreenDump.shown(t) && t.getText().toString().contains(text)) return true;
        }
        return false;
    }

    private static Intent opened() {
        return shadowOf(TestApp.app()).getNextStartedActivity();
    }

    private static void press(int button) {
        dialog().getButton(button).performClick();
        TestApp.settle();
    }

    private static String clipboard() {
        ClipboardManager cm = TestApp.app().getSystemService(ClipboardManager.class);
        return cm.getPrimaryClip() == null ? null : cm.getPrimaryClip().getItemAt(0).getText().toString();
    }

    @Test
    public void fillsInNamesFromListsAndNothingElse() {
        open();
        assertEquals("", field(WHAT).getText().toString());
        assertEquals("", field(STEPS).getText().toString());
        assertEquals(Updater.currentVersion(TestApp.app()), field(VERSION).getText().toString());
        assertTrue(field(DEVICE).getText().toString().endsWith("Android " + Build.VERSION.RELEASE));
        assertEquals("the newest name that is on the list", "wait_timeout", field(ERROR).getText().toString());
        assertTrue(says("anyone can read"));

        press(AlertDialog.BUTTON_POSITIVE);
        Intent i = opened();
        assertEquals(Intent.ACTION_VIEW, i.getAction());
        assertNull(i.getExtras());
        String url = i.getDataString();
        assertTrue(url, url.startsWith("https://github.com/sweetheart-dev/secondphone/issues/new?template=bug_report.yml&version="));
        for (String no : new String[] {"log8", "k7x2m", TestApp.PAIRING_CODE, "Muse", "c-9f8a", "kakao", "bank", "phone_"}) {
            assertFalse(no + " in " + url, url.contains(no));
        }
        assertTrue("the text stays, for a browser that is not signed in", dialog().isShowing());
    }

    /** A tap an AI sent just before the window came up can land on any of its buttons. */
    @Test
    public void anAisTapPressesNothing() {
        open();
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", android.os.SystemClock.uptimeMillis());
        for (int b : new int[] {AlertDialog.BUTTON_NEUTRAL, AlertDialog.BUTTON_NEGATIVE, AlertDialog.BUTTON_POSITIVE}) press(b);
        for (TextView t : all(TextView.class)) {
            if (t.getText().toString().equals(TestApp.app().getString(R.string.report_security_open))) t.performClick();
        }
        assertNull(opened());
        assertNull(clipboard());
        assertTrue(dialog().isShowing());
    }

    @Test
    public void nothingIsSentWithoutATap() {
        Screen s = open();
        String asked = tsfunnel.takeRequests();
        press(AlertDialog.BUTTON_NEGATIVE);
        assertFalse(dialog().isShowing());
        assertNull(opened());
        assertFalse(asked, asked.contains("POST"));
        assertFalse(s.activity.isFinishing());
    }

    @Test
    public void aCrashLeavesItsKindAndPlaceOnly() {
        Throwable t = new IllegalStateException("https://k7x2m.sp.log8.kr/mcp Muse 123456");
        t.setStackTrace(new StackTraceElement[] {
            new StackTraceElement("dev.sweetheart.secondphone.MainUi", "render", "MainUi.java", 120)});
        Thread.UncaughtExceptionHandler h = Thread.getDefaultUncaughtExceptionHandler();
        assertTrue("watching from the start of the app", h instanceof CrashNote);
        boolean[] told = {false};
        ReflectionHelpers.setField(h, "next", (Thread.UncaughtExceptionHandler) (thread, e) -> told[0] = e == t);
        h.uncaughtException(Thread.currentThread(), t);
        assertTrue("Android still handles the crash", told[0]);

        String kept = CrashNote.last(TestApp.app());
        assertTrue(kept, kept.matches("IllegalStateException at MainUi\\.render:120 \\([0-9.]+, \\d{4}-\\d\\d-\\d\\d\\)"));
        assertNull("only on the phone", opened());
        assertEquals("", tsfunnel.takeRequests());
        open();
        assertEquals("wait_timeout; " + kept, field(ERROR).getText().toString());
        press(AlertDialog.BUTTON_POSITIVE);
        assertNotNull("what the app fills in needs no warning", opened());
    }

    /** The warning is about the text as it was; once that changes, only another look can tell. */
    @Test
    public void theWarningGoesWhenTheTextChanges() {
        String warning = TestApp.app().getString(R.string.report_looks_private);
        open();
        field(WHAT).setText("Call me at 010-1234-5678");
        press(AlertDialog.BUTTON_POSITIVE);
        assertNull(opened());
        assertTrue(says(warning));
        assertTrue("a phone number is named", warning.contains("phone number"));
        field(WHAT).setText("Call me");
        assertFalse(says(warning));
        field(WHAT).setText("Call me at 010-1234-5678");
        press(AlertDialog.BUTTON_POSITIVE);
        assertNull("it is back, so it is pointed out again", opened());
        assertTrue(says(warning));
        field(WHAT).setText("Call me");
        press(AlertDialog.BUTTON_POSITIVE);
        assertNotNull(opened());
    }

    /** Seen before anything is written, not below the fields where one has to scroll. */
    @Test
    public void thePrivateReportComesBeforeTheFirstField() {
        open();
        List<TextView> order = all(TextView.class);
        int link = -1;
        for (int i = 0; i < order.size(); i++) {
            if (order.get(i).getText().toString().equals(TestApp.app().getString(R.string.report_security_open))) link = i;
        }
        assertTrue(link >= 0 && link < order.indexOf(field(WHAT)));
    }

    @Test
    public void whatLooksPrivateIsPointedOutOnce() {
        open();
        field(WHAT).setText("It fails at k7x2m.sp.log8.kr");
        press(AlertDialog.BUTTON_POSITIVE);
        assertNull(opened());
        assertTrue(says("looks like an address"));
        // Changed, so looked at again.
        field(WHAT).setText("My code is " + TestApp.PAIRING_CODE);
        press(AlertDialog.BUTTON_POSITIVE);
        assertNull(opened());
        // It is the owner's text and the owner's decision.
        press(AlertDialog.BUTTON_POSITIVE);
        assertNotNull(opened());
    }

    @Test
    public void aLongTextIsCopiedInstead() {
        open();
        String story = "버튼이 안 눌려요. ".repeat(300);
        field(WHAT).setText(story);
        press(AlertDialog.BUTTON_POSITIVE);
        String url = opened().getDataString();
        assertTrue(url.length() <= ProblemReport.MAX_URL && url.contains("error=wait_timeout") && !url.contains("what="));
        assertTrue(clipboard().contains(story.trim()));
    }

    @Test
    public void copiesAndOpensThePrivateReport() {
        open();
        field(WHAT).setText("Pause does nothing");
        press(AlertDialog.BUTTON_NEUTRAL);
        assertTrue(dialog().isShowing());
        assertTrue(clipboard().contains("Pause does nothing") && clipboard().contains("wait_timeout"));
        assertNull(opened());
        for (TextView t : all(TextView.class)) {
            if (t.getText().toString().equals("Open the private report")) t.performClick();
        }
        assertEquals("https://github.com/sweetheart-dev/secondphone/security/advisories/new", opened().getDataString());
    }

    /** SecondPhone's own windows take no input from an AI. This is about a tap already on its way, and about reading. */
    @Test
    public void anAiNeitherOpensNorReadsIt() {
        open();
        View fields = field(WHAT);
        while (fields != null && fields.getId() != R.id.activity_log) {
            fields = fields.getParent() instanceof View ? (View) fields.getParent() : null;
        }
        assertNotNull("inside a view that is left out of every tree (isProtectedNode)", fields);
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        press(AlertDialog.BUTTON_POSITIVE);
        assertNull(opened());
    }

    @Test
    public void turningThePhoneKeepsWhatWasWritten() {
        Screen s = open();
        field(WHAT).setText("Half a sentence");
        field(ERROR).setText("");
        Bundle state = new Bundle();
        ReflectionHelpers.callInstanceMethod(s.activity, "onSaveInstanceState",
                ReflectionHelpers.ClassParameter.from(Bundle.class, state));
        AlertDialog old = dialog();
        ActivityController<MainActivity> again = Robolectric.buildActivity(MainActivity.class).create(state);
        TestApp.settle();
        assertTrue(dialog() != old && dialog().isShowing());
        assertEquals("Half a sentence", field(WHAT).getText().toString());
        assertEquals("what was deleted stays deleted", "", field(ERROR).getText().toString());
        again.destroy();
    }
}
