package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.TextView;
import java.util.Arrays;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;

/**
 * AIs connect other AIs is on for a new install. A phone that updated keeps
 * it off and is asked once; only a tap on SecondPhone's own screen answers.
 */
@RunWith(RobolectricTestRunner.class)
public class ConnectionsDefaultTest {
    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        notices().cancelAll();
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", 0L);
    }

    @After public void forget() {
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", 0L);
        BridgeState.update(e -> e.phoneApproval = null);
    }

    private static NotificationManager notices() {
        return TestApp.app().getSystemService(NotificationManager.class);
    }

    /** What the app finds when its process starts: nothing saved, or settings of an earlier version. */
    private static void processStart(boolean settings, long installed, long updated) {
        SharedPreferences.Editor e = TestApp.prefs().edit().clear();
        // Any version before 0.4.12 wrote these markers the first time it ran.
        if (settings) e.putBoolean("guard_owner_rules_v1", true).putBoolean("guard_payment_v2", true);
        e.commit();
        restart(installed, updated);
    }

    private static void restart(long installed, long updated) {
        PackageInfo own = shadowOf(TestApp.app().getPackageManager())
                .getInternalMutablePackageInfo(TestApp.app().getPackageName());
        own.firstInstallTime = installed;
        own.lastUpdateTime = updated;
        TestApp.app().onCreate();
    }

    private static boolean on() {
        return Prefs.agentConnectionsEnabled(TestApp.app());
    }

    private static boolean offered() {
        return Prefs.connectionsOffered(TestApp.app());
    }

    @Test public void aNewInstallHasItOnAndIsNotAsked() {
        processStart(false, 1000, 1000);
        assertTrue(on());
        assertFalse(offered());
    }

    @Test public void anUpdatedPhoneKeepsItOffAndIsAsked() {
        processStart(true, 1000, 2000);
        assertFalse(on());
        assertTrue(offered());
    }

    /** Installed long ago and never opened, or its settings were cleared: Android still knows it was updated. */
    @Test public void emptySettingsAloneAreNotANewInstall() {
        processStart(false, 1000, 2000);
        assertFalse(on());
        assertTrue(offered());
    }

    /** The same install time alone is not enough either: settings are there, so another version ran before. */
    @Test public void settingsAloneSayItIsNotNew() {
        processStart(true, 1000, 1000);
        assertFalse(on());
        assertTrue(offered());
    }

    @Test public void theOwnersOffSurvivesRestartsAndUpdates() {
        processStart(false, 1000, 1000);
        Prefs.setAgentConnections(TestApp.app(), false);
        restart(1000, 1000);
        assertFalse(on());
        restart(1000, 3000);
        assertFalse(on());
        assertFalse("already decided", offered());
    }

    @Test public void aNewInstallStaysOnAfterItsFirstUpdate() {
        processStart(false, 1000, 1000);
        restart(1000, 3000);
        assertTrue(on());
        assertFalse(offered());
    }

    /** Set over the cable on a test build before this version: a decision, not a phone to ask. */
    @Test public void aValueThatIsThereIsKept() {
        for (boolean chosen : new boolean[] {true, false}) {
            TestApp.prefs().edit().clear().putBoolean(Prefs.KEY_AGENT_CONNECTIONS, chosen).commit();
            restart(1000, 2000);
            assertEquals(chosen, on());
            assertFalse(offered());
        }
    }

    private static Notification offerNotice() {
        return shadowOf(notices()).getNotification(BridgeService.CONNECTIONS_OFFER_NOTIFICATION_ID);
    }

    @Test public void oneNoticeThatOnlyOpensTheApp() {
        processStart(true, 1000, 2000);
        BridgeService.offerConnections(TestApp.app());
        Notification n = offerNotice();
        assertNotNull(n);
        // An AI can read and tap notifications: a button here would let it turn the switch on.
        assertTrue(n.actions == null || n.actions.length == 0);
        assertEquals(MainActivity.class.getName(),
                shadowOf(n.contentIntent).getSavedIntent().getComponent().getClassName());
        assertFalse(on());
        notices().cancelAll();
        BridgeService.offerConnections(TestApp.app());
        assertNull("once", offerNotice());
        assertTrue("Home still asks", offered());
    }

    @Test public void withoutNotificationPermissionTheNoticeWaits() {
        processStart(true, 1000, 2000);
        shadowOf(notices()).setNotificationsEnabled(false);
        BridgeService.offerConnections(TestApp.app());
        assertNull(offerNotice());
        shadowOf(notices()).setNotificationsEnabled(true);
        BridgeService.offerConnections(TestApp.app());
        assertNotNull(offerNotice());
    }

    @Test public void aNewInstallGetsNoNotice() {
        processStart(false, 1000, 1000);
        BridgeService.offerConnections(TestApp.app());
        assertNull(offerNotice());
    }

    private static Screen home() {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        return Screen.launch(new Transcript(null));
    }

    private static <T> T field(Screen s, String name) {
        return ReflectionHelpers.getField(s.activity, name);
    }

    @Test public void oneTapOnHomeTurnsItOn() {
        processStart(true, 1000, 2000);
        BridgeService.offerConnections(TestApp.app());
        Screen s = home();
        View card = field(s, "connectionsOfferCard");
        assertEquals(View.VISIBLE, card.getVisibility());
        Button turnOn = field(s, "connectionsOfferOn");
        assertTrue(turnOn.getFilterTouchesWhenObscured());
        turnOn.performClick();
        assertTrue(on());
        assertFalse(offered());
        assertEquals(View.GONE, card.getVisibility());
        assertTrue(((android.widget.Switch) field(s, "agentConnectionsSwitch")).isChecked());
        assertNull("answered", offerNotice());
    }

    @Test public void notNowLeavesItOffAndDoesNotAskAgain() {
        processStart(true, 1000, 2000);
        Screen s = home();
        View card = field(s, "connectionsOfferCard");
        ((TextView) field(s, "connectionsOfferLater")).performClick();
        assertFalse(on());
        assertEquals(View.GONE, card.getVisibility());
        restart(1000, 3000);
        assertFalse(offered());
    }

    /** SecondPhone came to the front under an AI's tap that was already on its way. */
    @Test public void anAisTapDoesNotAnswer() {
        processStart(true, 1000, 2000);
        Screen s = home();
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        ((Button) field(s, "connectionsOfferOn")).performClick();
        assertFalse(on());
        assertTrue(offered());
    }

    @Test public void aNewInstallShowsNoCard() {
        processStart(false, 1000, 1000);
        assertEquals(View.GONE, ((View) field(home(), "connectionsOfferCard")).getVisibility());
    }

    private static boolean shows(View v, String text) {
        if (v instanceof TextView && ((TextView) v).getText().toString().equals(text)) return true;
        if (!(v instanceof ViewGroup)) return false;
        for (int i = 0; i < ((ViewGroup) v).getChildCount(); i++) if (shows(((ViewGroup) v).getChildAt(i), text)) return true;
        return false;
    }

    private static boolean approvalSays(String scope) {
        BridgeState.update(e -> e.phoneApproval = new BridgeState.PhoneApproval("ref-" + scope + on(), "Claude", "claude.ai",
                scope, Arrays.asList("27", "64", "13")));
        Screen s = home();
        ReflectionHelpers.callInstanceMethod(s.activity, "showPhoneApproval");
        boolean says = shows(ShadowAlertDialog.getLatestAlertDialog().getWindow().getDecorView(),
                TestApp.app().getString(R.string.agent_connections_notice));
        s.activity.finish();
        return says;
    }

    @Test public void theApprovalSaysSoWhileItIsOn() {
        processStart(false, 1000, 1000);
        assertTrue(approvalSays("phone:read phone:control"));
        assertFalse("a read-only AI cannot", approvalSays("phone:read"));
        Prefs.setAgentConnections(TestApp.app(), false);
        assertFalse(approvalSays("phone:read phone:control"));
    }
}
