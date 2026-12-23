package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Application;
import android.app.Notification;
import android.app.NotificationManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.net.Uri;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.Switch;
import android.widget.TextView;
import java.io.File;
import java.util.Arrays;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.shadows.ShadowBinder;
import org.robolectric.shadows.ShadowToast;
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
        processOf(TestApp.app()).onCreate();
    }

    /** A new process of app: Android attaches it, opens its providers, then calls onCreate. */
    private static DroidPodApplication processOf(Application app) {
        DroidPodApplication next = new DroidPodApplication();
        ReflectionHelpers.callInstanceMethod(Application.class, next, "attach",
                ReflectionHelpers.ClassParameter.from(Context.class, app.getBaseContext()));
        return next;
    }

    /** setup's first call after an install saves the update mode, and Android answers it before onCreate. */
    @Test public void aNewInstallThatSetupCalledFirstHasItOn() {
        TestApp.prefs().edit().clear().commit();
        PackageInfo own = shadowOf(TestApp.app().getPackageManager())
                .getInternalMutablePackageInfo(TestApp.app().getPackageName());
        own.firstInstallTime = own.lastUpdateTime = 1000;
        DroidPodApplication next = processOf(TestApp.app());
        Prefs.setUpdateMode(TestApp.app(), UpdateRules.MODE_AUTO);
        next.onCreate();
        assertTrue(on());
        assertFalse(offered());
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
        assertTrue(((Switch) field(s, "agentConnectionsSwitch")).isChecked());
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
        assertEquals(TestApp.app().getString(R.string.toast_ai_is_tapping), ShadowToast.getTextOfLatestToast());
    }

    /** The switches on the same card are as open to such a tap; turning something off for AIs works at once. */
    @Test public void anAisTapDoesNotMoveTheSwitchesTowardsAIs() {
        processStart(true, 1000, 2000);
        Prefs.setSensitiveGuard(TestApp.app(), true);
        Prefs.setRemoteResume(TestApp.app(), false);
        Screen s = home();
        Switch connections = field(s, "agentConnectionsSwitch"), resume = field(s, "remoteResumeSwitch"), guard = field(s, "guardSwitch");
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        for (Switch w : new Switch[] {connections, resume, guard}) w.performClick();
        assertFalse(on());
        assertFalse(connections.isChecked());
        assertFalse(Prefs.remoteResumeEnabled(TestApp.app()));
        assertFalse(resume.isChecked());
        assertTrue(Prefs.sensitiveGuardEnabled(TestApp.app()));
        assertTrue(guard.isChecked());
        assertEquals(TestApp.app().getString(R.string.toast_ai_is_tapping), ShadowToast.getTextOfLatestToast());
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", 0L);
        connections.performClick();
        assertTrue(on());
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        connections.performClick();
        assertFalse("the owner turns it off while an AI works", on());
    }

    /** No room to save: the phone says so instead of calling it off, and a failed on is not on. */
    @Test public void aChangeThatWasNotSavedIsNotCalledDone() {
        processStart(false, 1000, 1000);
        Screen s = home();
        File dir = new File(TestApp.app().getDataDir(), "shared_prefs");
        assertTrue(dir.isDirectory() && dir.setWritable(false));
        try {
            Switch connections = field(s, "agentConnectionsSwitch");
            connections.performClick();
            assertFalse("off for now all the same", on());
            assertEquals(TestApp.app().getString(R.string.toast_setting_not_saved), ShadowToast.getTextOfLatestToast());
            assertFalse(Prefs.setAgentConnections(TestApp.app(), true));
            assertFalse(on());
            ShadowBinder.setCallingUid(2000);
            assertEquals("{\"ok\":false,\"error\":\"persist_failed\",\"by_ai\":false}", TestApp.app().getContentResolver()
                    .call(Uri.parse("content://dev.sweetheart.secondphone.usbapproval"), "by_ai", "off", null).getString("json"));
        } finally {
            ShadowBinder.setCallingUid(android.os.Process.myUid());
            assertTrue(dir.setWritable(true));
        }
        assertTrue(Prefs.setAgentConnections(TestApp.app(), false));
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
