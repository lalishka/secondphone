package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.app.AlertDialog;
import android.app.KeyguardManager;
import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.os.Bundle;
import android.os.Looper;
import android.os.SystemClock;
import android.service.notification.StatusBarNotification;
import java.time.Duration;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.shadows.ShadowBinder;
import org.robolectric.shadows.ShadowSystemClock;
import org.robolectric.util.ReflectionHelpers;

/** The owner presses Pause: everything stops at once, and the question only decides whether it stays so. */
@RunWith(RobolectricTestRunner.class)
public class PauseQuestionTest {
    private PhoneAccessibilityService access;
    private BridgeService bridge;
    private RpcDispatcher rpc;

    @Before
    public void aPhoneInUse() {
        TestApp.reset();
        ShadowAlertDialog.reset();
        TestApp.allow(true, true, true, true);
        access = Robolectric.buildService(ControlScreenHoldTest.TestService.class).create().get();
        PhoneAccessibilityService.instance = access;
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        bridge = TestApp.service();
        TestApp.running(bridge);
        bridge.updateStatus("Listening");
        rpc = new RpcDispatcher(access);
        opened();
    }

    @After
    public void end() {
        ShadowBinder.reset();
        access.onDestroy();
        TestApp.settle();
        TestApp.running(null);
    }

    private static boolean paused() {
        return Prefs.isPaused(TestApp.app());
    }

    /** Whether the question was opened since the last look, whatever opened it. */
    private static boolean opened() {
        boolean found = false;
        Intent i;
        while ((i = shadowOf(TestApp.app()).getNextStartedActivity()) != null) {
            found |= i.getComponent() != null && PauseActivity.class.getName().equals(i.getComponent().getClassName());
        }
        return found;
    }

    private JSONObject ai(String action) throws Exception {
        return rpc.dispatch(action, new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "claude-id"),
                SystemClock.uptimeMillis() + 3000, "Claude", 0);
    }

    private Notification notification() {
        return shadowOf(TestApp.app().getSystemService(NotificationManager.class)).getNotification(1);
    }

    /** A tap on the notification's button, as Android delivers it. */
    private void tapNotification() {
        PendingIntent pi = notification().actions[0].actionIntent;
        Intent i = shadowOf(pi).getSavedIntent();
        if (shadowOf(pi).isService()) bridge.onStartCommand(i, 0, 1);
        else Robolectric.buildActivity(PauseActivity.class, i).setup();
        shadowOf(Looper.getMainLooper()).idle();
    }

    private ActivityController<PauseActivity> question() {
        ActivityController<PauseActivity> c = Robolectric.buildActivity(PauseActivity.class).setup();
        assertTrue("the question is on screen", ShadowAlertDialog.getLatestAlertDialog().isShowing());
        return c;
    }

    private static void press(int button) {
        ShadowAlertDialog.getLatestAlertDialog().getButton(button).performClick();
        shadowOf(Looper.getMainLooper()).idle();
    }

    private static void later(long ms) {
        ShadowSystemClock.advanceBy(Duration.ofMillis(ms));
    }

    @Test
    public void homeStopsTheAiBeforeItAsks() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":false,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            Screen s = Screen.launch(new Transcript(tsfunnel));
            BridgeState.update(e -> { e.funnelReady = true; e.mcpUrl = "https://k7x2m.sp.log8.kr/mcp"; });
            s.refresh();
            opened();
            tsfunnel.takeRequests();
            ReflectionHelpers.callInstanceMethod(s.activity, "togglePause");
            assertTrue("saved before the question comes up", paused());
            assertEquals("paused", ai("click").getString("error_code"));
            assertTrue(opened());
            TestApp.settle();
            assertTrue("tsfunnel ends running steps and calls sent on at the press",
                    tsfunnel.takeRequests().contains("/control/pause {\"paused\":true}"));
        }
    }

    @Test
    public void cancelGoesOnAndPauseStays() {
        BridgeService.pauseByOwner(access);
        ActivityController<PauseActivity> c = question();
        press(AlertDialog.BUTTON_NEGATIVE);
        assertFalse(paused());
        assertTrue(c.get().isFinishing());

        BridgeService.pauseByOwner(access);
        c = question();
        press(AlertDialog.BUTTON_POSITIVE);
        assertTrue(paused());
        assertTrue(c.get().isFinishing());
    }

    /** Cancel can come before tsfunnel was asked anything. It hears of the pause all the same, so what ran there ends. */
    @Test
    public void tsfunnelHearsOfAPauseThatWasCancelledAtOnce() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":true,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            tsfunnel.hold("/control/status");
            ControlClient.pollControl(access);
            tsfunnel.awaitHeld();
            BridgeService.pauseByOwner(access);
            BridgeService.setPaused(access, false);
            tsfunnel.release();
            TestApp.settle();
            String sent = tsfunnel.takeRequests();
            int on = sent.indexOf("/control/pause {\"paused\":true}");
            assertTrue(sent, on >= 0 && sent.lastIndexOf("/control/pause {\"paused\":false}") > on);
        }
    }

    @Test
    public void noAnswerLeavesItPaused() {
        BridgeService.pauseByOwner(access);
        ActivityController<PauseActivity> closed = question();
        ShadowAlertDialog.getLatestAlertDialog().cancel();
        shadowOf(Looper.getMainLooper()).idle();
        assertTrue("closed", paused());
        assertTrue(closed.get().isFinishing());

        // Home, another app or the screen going off: the question goes, the pause stays.
        ActivityController<PauseActivity> left = question();
        left.pause().stop();
        assertTrue("left", paused());
        assertTrue(left.get().isFinishing());

        // The app dies with the question open. Only the saved setting is left, and tsfunnel starts with it.
        question();
        assertTrue("saved on disk", TestApp.prefs().getBoolean(Prefs.KEY_PAUSED, false));

        // Android brings an old question back after the owner resumed elsewhere: it neither asks nor pauses.
        BridgeService.setPaused(access, false);
        ActivityController<PauseActivity> old = Robolectric.buildActivity(PauseActivity.class).create(new Bundle());
        assertTrue(old.get().isFinishing());
        assertFalse(paused());
    }

    @Test
    public void anAiAnswersNothing() throws Exception {
        Prefs.setRemoteResume(access, true);
        BridgeService.pauseByOwner(access);
        assertEquals("not even while the window is on its way", "paused", ai("resume").getString("error_code"));
        ActivityController<PauseActivity> c = question();
        later(10_000);
        assertEquals("nor while it is open", "paused", ai("resume").getString("error_code"));
        assertEquals("paused", ai("click").getString("error_code"));
        assertTrue(paused());

        // A tap the AI sent just before the pause can land on Cancel.
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        press(AlertDialog.BUTTON_NEGATIVE);
        assertTrue(paused());
        assertTrue("the owner can still answer", ShadowAlertDialog.getLatestAlertDialog().isShowing());
        later(1_100);
        press(AlertDialog.BUTTON_POSITIVE);
        c.pause().stop();

        // Answered: what the owner's switch allows is as before.
        assertTrue(ai("resume").getBoolean("ok"));
        assertFalse(paused());
    }

    @Test
    public void aQuestionThatNeverCameUpDoesNotBlockTheSwitch() throws Exception {
        BridgeService.pauseByOwner(access);
        later(3_100);
        assertTrue(ai("resume").getBoolean("ok"));
    }

    @Test
    public void notificationPausesAsksAndTurnsBackOn() {
        tapNotification();
        assertTrue(paused());
        assertTrue(opened());
        assertEquals("Turn back on", notification().actions[0].title.toString());
        // Through an activity, so that a locked phone asks for the owner first.
        assertTrue(shadowOf(notification().actions[0].actionIntent).isActivity());
        assertTrue(notification().actions[0].actionIntent.isImmutable());

        tapNotification();
        assertTrue("the second tap of a double tap", paused());
        later(1_100);
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        tapNotification();
        assertTrue("an AI's tap that was on its way", paused());
        later(1_100);
        tapNotification();
        assertFalse(paused());
        assertEquals("Pause", notification().actions[0].title.toString());
    }

    @Test
    public void withoutAPlaceForTheWindowItJustPauses() {
        KeyguardManager keyguard = TestApp.app().getSystemService(KeyguardManager.class);
        shadowOf(keyguard).setKeyguardLocked(true);
        tapNotification();
        assertTrue(paused());
        assertFalse("not over the lock screen", opened());
        assertEquals("Turn back on", notification().actions[0].title.toString());
        shadowOf(keyguard).setKeyguardLocked(false);

        BridgeService.setPaused(access, false);
        PhoneAccessibilityService.instance = null;
        tapNotification();
        assertTrue(paused());
        assertFalse("Android lets nothing else open a window from here", opened());
        PhoneAccessibilityService.instance = access;
    }

    /** No MCP tool pauses. The cable does, and nobody has to be at the phone. */
    @Test
    public void aCommandAsksNothing() {
        ShadowBinder.setCallingUid(2000);
        assertTrue(Robolectric.setupContentProvider(ResumeProvider.class).call("pause", null, null).getBoolean("ok"));
        assertTrue(paused());
        assertFalse(opened());
    }

    /** The notification tools neither list SecondPhone's own notifications nor press a button on them. */
    @Test
    public void notificationToolsDoNotReachTheButton() throws Exception {
        BridgeService.setPaused(access, true);
        StatusBarNotification own = new StatusBarNotification(BridgeService.PACKAGE, BridgeService.PACKAGE, 1, null,
                10100, 1, 0, notification(), android.os.Process.myUserHandle(), 1L);
        NotificationBridgeService listener = NotificationBridgeService.instance;
        assertNull(ReflectionHelpers.callInstanceMethod(listener, "recordNotification",
                ReflectionHelpers.ClassParameter.from(StatusBarNotification.class, own)));
        assertNull("a button without a text field is no reply target", ReflectionHelpers.callStaticMethod(
                NotificationBridgeService.class, "targetOf",
                ReflectionHelpers.ClassParameter.from(StatusBarNotification.class, own)));
        assertNotNull(own.getNotification().actions);
    }

    @Test
    public void theWarningFollowsTheSwitch() {
        for (boolean ai : new boolean[] {false, true}) {
            Prefs.setRemoteResume(access, ai);
            BridgeService.setPaused(access, true);
            ActivityController<PauseActivity> c = question();
            String message = shadowOf(ShadowAlertDialog.getLatestAlertDialog()).getMessage().toString();
            assertEquals(message, ai, message.contains("a connected AI can"));
            assertEquals(message, !ai, message.contains("only you"));
            c.pause().stop().destroy();
        }
    }
}
