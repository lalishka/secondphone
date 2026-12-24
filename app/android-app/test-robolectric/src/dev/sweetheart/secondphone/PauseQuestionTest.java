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
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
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

    /** The one that is always there. */
    private Notification notification() {
        return shadowOf(TestApp.app().getSystemService(NotificationManager.class)).getNotification(1);
    }

    /** The one that stands out while paused; null when there is none. */
    private static Notification pausedNotice() {
        return shadowOf(TestApp.app().getSystemService(NotificationManager.class)).getNotification(8);
    }

    private static String textOf(Notification n) {
        return n.extras.getCharSequence(Notification.EXTRA_TEXT).toString();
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

    /** The time a window has to come up passes, and the screen's thread sees it pass. */
    private static void noWindowComes() {
        shadowOf(Looper.getMainLooper()).idle();
        later(3_100);
        shadowOf(Looper.getMainLooper()).idle();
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
            ReflectionHelpers.<android.widget.Button>getField(s.activity, "statusActionBtn").performClick();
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
        Prefs.setRemoteResume(access, true);
        noWindowComes();
        assertTrue(ai("resume").getBoolean("ok"));
    }

    @Test
    public void notificationPausesAsksAndTurnsBackOn() {
        tapNotification();
        assertTrue(paused());
        assertTrue(opened());
        assertEquals("Resume", notification().actions[0].title.toString());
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

    /** While paused a second notification stands out without a sound; the everyday one stays where it is. */
    @Test
    public void thePausedNotificationStandsOutAndGoesWithThePause() {
        NotificationManager nm = TestApp.app().getSystemService(NotificationManager.class);
        ReflectionHelpers.callInstanceMethod(bridge, "createChannel");
        bridge.startForeground(1, notification());
        assertNull(pausedNotice());
        BridgeService.setPaused(access, true);
        android.app.NotificationChannel paused = nm.getNotificationChannel(pausedNotice().getChannelId());
        assertEquals(NotificationManager.IMPORTANCE_DEFAULT, paused.getImportance());
        assertNull(paused.getSound());
        assertFalse(paused.shouldVibrate());
        assertEquals(BridgeService.CHANNEL_ID, notification().getChannelId());
        assertEquals(NotificationManager.IMPORTANCE_LOW,
                nm.getNotificationChannel(BridgeService.CHANNEL_ID).getImportance());
        assertTrue(textOf(notification()).startsWith("Paused."));
        assertEquals("Paused", pausedNotice().extras.getString(Notification.EXTRA_TITLE));
        assertTrue(textOf(pausedNotice()), textOf(pausedNotice()).contains("Resume"));
        for (Notification n : new Notification[] {notification(), pausedNotice()}) {
            assertEquals("Resume", n.actions[0].title.toString());
        }
        // Android folds two ungrouped notifications of an app into one line, and Resume with them.
        assertNotNull(pausedNotice().getGroup());
        assertEquals("a summary would be a line of its own", 0, pausedNotice().flags & Notification.FLAG_GROUP_SUMMARY);
        assertNull(notification().getGroup());

        BridgeService.setPaused(access, false);
        assertNull(pausedNotice());
        assertEquals("Listening", textOf(notification()));
        assertEquals("Pause", notification().actions[0].title.toString());
        assertEquals(1, nm.getActiveNotifications().length);
        assertFalse(shadowOf(bridge).isForegroundStopped());
    }

    /** Android drops what comes for a channel the owner turned off, and leaves what was there before. */
    @org.robolectric.annotation.Implements(NotificationManager.class)
    public static class OneChannelOff extends org.robolectric.shadows.ShadowNotificationManager {
        static String off = "";

        @Override
        @org.robolectric.annotation.Implementation
        protected void notify(String tag, int id, Notification n) {
            if (!off.equals(n.getChannelId())) super.notify(tag, id, n);
        }
    }

    @Test
    @Config(sdk = {28, 35}, shadows = OneChannelOff.class)
    public void withOneChannelOffNothingOldIsLeft() {
        NotificationManager nm = TestApp.app().getSystemService(NotificationManager.class);
        ReflectionHelpers.callInstanceMethod(bridge, "createChannel");
        try {
            OneChannelOff.off = BridgeService.PAUSED_CHANNEL_ID;
            tapNotification();
            assertTrue(paused());
            assertTrue(textOf(notification()).startsWith("Paused."));
            noWindowComes();
            tapNotification();
            assertFalse("the everyday one resumes too", paused());
            assertEquals("Listening", textOf(notification()));

            OneChannelOff.off = BridgeService.CHANNEL_ID;
            nm.cancel(1); // Android takes down what is in a channel that is turned off.
            BridgeService.setPaused(access, true);
            assertEquals("Resume", pausedNotice().actions[0].title.toString());
            BridgeService.setPaused(access, false);
            bridge.updateStatus("Ready again");
            assertEquals("nothing says paused any more", 0, nm.getActiveNotifications().length);
        } finally {
            OneChannelOff.off = "";
        }
    }

    /** The app can die with the notice on display, and the pause can end while the service is not running. */
    @Test
    public void theNoticeOfAnEarlierRunGoes() {
        BridgeService.setPaused(access, true);
        Notification old = pausedNotice();
        assertNotNull(old);
        TestApp.app().onCreate();
        assertNotNull("still paused", pausedNotice());
        TestApp.running(null);
        BridgeService.setPaused(access, false);
        assertNull(pausedNotice());

        TestApp.app().getSystemService(NotificationManager.class).notify(8, old);
        TestApp.app().onCreate();
        assertNull(pausedNotice());
    }

    /** A tap on the notification itself leads to Home, where Resume is, from wherever the app was left. */
    @Test
    public void aTapOnThePausedNotificationShowsResumeAndEndsNothing() throws Exception {
        Screen s = Screen.launch(new Transcript());
        BridgeState.update(e -> { e.funnelReady = true; e.mcpUrl = "https://k7x2m.sp.log8.kr/mcp"; });
        ReflectionHelpers.callInstanceMethod(s.activity, "selectTab",
                ReflectionHelpers.ClassParameter.from(int.class, ReflectionHelpers.getStaticField(MainUi.class, "TAB_SETTINGS")));
        android.widget.Button resume = ReflectionHelpers.getField(s.activity, "statusActionBtn");
        android.view.View home = ReflectionHelpers.getField(s.activity, "homeContainer");
        assertEquals(android.view.View.GONE, home.getVisibility());
        BridgeService.setPaused(access, true);
        Intent tap = shadowOf(pausedNotice().contentIntent).getSavedIntent();
        assertTrue(tap.filterEquals(shadowOf(notification().contentIntent).getSavedIntent()));
        assertEquals(MainActivity.class.getName(), tap.getComponent().getClassName());
        s.activity.onNewIntent(tap);
        s.refresh();
        assertEquals(android.view.View.VISIBLE, home.getVisibility());
        assertEquals(android.view.View.VISIBLE, resume.getVisibility());
        assertEquals("Resume", resume.getText().toString());
        assertTrue(paused());

        BridgeService.setPaused(access, false);
        assertFalse("the everyday one opens the app as it was left",
                tap.filterEquals(shadowOf(notification().contentIntent).getSavedIntent()));
    }

    @Test
    public void withoutAPlaceForTheWindowItJustPauses() {
        KeyguardManager keyguard = TestApp.app().getSystemService(KeyguardManager.class);
        shadowOf(keyguard).setKeyguardLocked(true);
        tapNotification();
        assertTrue(paused());
        assertFalse("not over the lock screen", opened());
        assertEquals("Resume", notification().actions[0].title.toString());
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

    /** The pause must not wait behind an ordinary question to tsfunnel, which can take seconds. */
    @Test
    public void tsfunnelHearsOfThePauseWhileItOwesAnAnswer() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":false,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            tsfunnel.hold("/control/status");
            ControlClient.pollControl(access);
            tsfunnel.awaitHeld();
            BridgeService.pauseByOwner(access);
            String sent = "";
            for (int i = 0; i < 100 && !sent.contains("/control/pause {\"paused\":true}"); i++) {
                Thread.sleep(20);
                sent += tsfunnel.takeRequests();
            }
            assertTrue(sent, sent.contains("/control/pause {\"paused\":true}"));
            tsfunnel.release();
            TestApp.settle();
        }
    }

    private static boolean arrives(FakeTsfunnel tsfunnel, boolean paused) throws InterruptedException {
        String sent = "";
        for (int i = 0; i < 100; i++) {
            sent += tsfunnel.takeRequests();
            if (sent.contains("/control/pause {\"paused\":" + paused + "}")) return true;
            Thread.sleep(20);
        }
        return false;
    }

    /** Runs {@code press} while the storage writes nothing, and says whether tsfunnel heard of the pause meanwhile. */
    private boolean heardBeforeSaved(FakeTsfunnel tsfunnel, Runnable press) throws Exception {
        Object disk = ReflectionHelpers.getField(TestApp.prefs(), "mWritingToDiskLock");
        CountDownLatch busy = new CountDownLatch(1);
        FutureTask<Boolean> heard = new FutureTask<>(() -> {
            synchronized (disk) {
                busy.countDown();
                return arrives(tsfunnel, true);
            }
        });
        new Thread(heard).start();
        busy.await();
        press.run();
        return heard.get(20, TimeUnit.SECONDS);
    }

    @Test
    @Config(shadows = AndroidApply.class)
    public void tsfunnelHearsOfThePauseBeforeItIsSaved() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":true,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            assertTrue(heardBeforeSaved(tsfunnel, () -> BridgeService.pauseByOwner(access)));
            assertTrue(paused());
            TestApp.settle();
        }
    }

    /** Pause, Cancel and Pause again on a slow phone: the last press does not wait for the Cancel to be saved. */
    @Test
    @Config(shadows = AndroidApply.class)
    public void aResumeThatIsStillBeingSavedDoesNotHoldUpThePause() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":false,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            BridgeService.setPaused(access, true);
            TestApp.settle();
            tsfunnel.takeRequests();
            Thread cancel = new Thread(() -> BridgeService.setPaused(access, false));
            assertTrue(heardBeforeSaved(tsfunnel, () -> {
                cancel.start();
                while (paused()) Thread.yield();
                BridgeService.pauseByOwner(access);
            }));
            cancel.join(20_000);
            assertTrue(paused());
            TestApp.settle();
            assertTrue("on disk too", TestApp.prefs().getBoolean(Prefs.KEY_PAUSED, false) && Prefs.flush(access));
            assertFalse(BridgeState.get().pauseUnsaved);
        }
    }

    /** An AI that is told it may go on must not be turned away because tsfunnel still owes a status answer. */
    @Test
    public void tsfunnelHearsOfTheResumeWhileItOwesAnAnswer() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel().status("{\"paused\":true,\"client_count\":0,\"clients\":[]}")
                .answer("/control/pause", 200, "{\"ok\":true}")) {
            BridgeService.setPaused(access, true);
            TestApp.settle();
            tsfunnel.hold("/control/status");
            ControlClient.pollControl(access);
            tsfunnel.awaitHeld();
            BridgeService.setPaused(access, false);
            boolean heard = arrives(tsfunnel, false);
            tsfunnel.release();
            assertTrue(heard);
            TestApp.settle();
        }
    }

    /** An AI that may resume tries at the very moment the window is being opened. */
    @Test
    public void anAiDoesNotSlipInBeforeTheWindow() throws Exception {
        Prefs.setRemoteResume(access, true);
        String[] answer = {""};
        android.app.Activity slow = new android.app.Activity() {
            @Override public String getPackageName() { return TestApp.app().getPackageName(); }
            @Override public android.content.Context getApplicationContext() { return TestApp.app(); }
            @Override public Object getSystemService(String name) { return TestApp.app().getSystemService(name); }
            @Override public android.content.SharedPreferences getSharedPreferences(String name, int mode) {
                return TestApp.app().getSharedPreferences(name, mode);
            }
            @Override public void startActivity(Intent i) {
                try {
                    answer[0] = ai("resume").optString("error_code");
                } catch (Exception e) {
                    throw new AssertionError(e);
                }
            }
        };
        BridgeService.pauseByOwner(slow);
        assertEquals("paused", answer[0]);
        assertTrue(paused());
    }

    /** Keeps the storage from writing until told otherwise, or for 10 seconds. */
    private static CountDownLatch busyStorage() throws InterruptedException {
        Object disk = ReflectionHelpers.getField(TestApp.prefs(), "mWritingToDiskLock");
        CountDownLatch busy = new CountDownLatch(1);
        CountDownLatch free = new CountDownLatch(1);
        new Thread(() -> {
            synchronized (disk) {
                busy.countDown();
                try {
                    free.await(10, TimeUnit.SECONDS);
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                }
            }
        }).start();
        busy.await();
        return free;
    }

    /** However long the saving takes, the question comes first; its window then has its own time to come up. */
    @Test
    @Config(shadows = AndroidApply.class)
    public void anAiDoesNotResumeWhileThePauseIsBeingSaved() throws Exception {
        Prefs.setRemoteResume(access, true);
        TestApp.settle();
        CountDownLatch free = busyStorage();
        FutureTask<String> tries = new FutureTask<>(() -> {
            while (!paused()) Thread.sleep(1);
            later(3_220);
            FutureTask<JSONObject> resume = new FutureTask<>(() -> ai("resume"));
            new Thread(resume).start();
            try {
                return resume.get(1, TimeUnit.SECONDS).optString("error_code");
            } catch (java.util.concurrent.TimeoutException e) {
                return "it was let through";
            } finally {
                free.countDown();
            }
        });
        new Thread(tries).start();
        BridgeService.pauseByOwner(access);
        assertEquals("paused", tries.get(20, TimeUnit.SECONDS));
        assertTrue(paused());
        assertTrue(opened());
        assertTrue(PauseActivity.isAsking());
        noWindowComes();
        assertFalse("a window that never came up", PauseActivity.isAsking());
        assertTrue(ai("resume").getBoolean("ok"));
    }

    /** A storage that never answers takes neither the question nor any way back from the owner. */
    @Test
    @Config(shadows = AndroidApply.class)
    public void aSaveThatDoesNotEndLeavesTheOwnerEveryWayBack() throws Exception {
        CountDownLatch free = busyStorage();
        try {
            BridgeService.pauseByOwner(access);
            assertTrue("before the storage was free again", free.getCount() > 0 && BridgeState.get().pauseUnsaved);
            assertTrue(opened());
            ActivityController<PauseActivity> window = question();
            press(AlertDialog.BUTTON_NEGATIVE);
            assertFalse("Cancel", paused());
            window.pause().stop().destroy();

            BridgeService.pauseByOwner(access);
            noWindowComes();
            assertFalse("the mark goes", PauseActivity.isAsking());
            tapNotification();
            assertFalse("the notification", paused());

            BridgeService.pauseByOwner(access);
            BridgeService.resume(access, "adb");
            assertFalse("the cable", paused());

            BridgeService.pauseByOwner(access);
            BridgeService.setPaused(access, false);
            assertFalse("Home", paused());
            BridgeService.setPaused(access, true);
            assertTrue(BridgeState.get().pauseUnsaved);
        } finally {
            free.countDown();
        }
        for (int i = 0; i < 200 && BridgeState.get().pauseUnsaved; i++) Thread.sleep(20);
        assertFalse("saved late, and said so", BridgeState.get().pauseUnsaved);
        assertTrue(paused());
        TestApp.settle();
    }

    /** Hands a tap to the service through Android's own code, which waits for the app's writes before it goes on. */
    private void deliver(Intent press) throws Exception {
        Class<?> type = Class.forName("android.app.ActivityThread");
        Object thread = type.getMethod("currentActivityThread").invoke(null);
        android.os.IBinder token = new android.os.Binder();
        ReflectionHelpers.<java.util.Map<Object, Object>>getField(thread, "mServices").put(token, bridge);
        if (android.os.Build.VERSION.SDK_INT >= 31) {
            Object made = ReflectionHelpers.callConstructor(Class.forName("android.app.ActivityThread$CreateServiceData"));
            ReflectionHelpers.setField(made, "info", new android.content.pm.ServiceInfo());
            ReflectionHelpers.setField(made, "token", token);
            ReflectionHelpers.<java.util.Map<Object, Object>>getField(thread, "mServicesData").put(token, made);
        }
        Class<?> argsType = Class.forName("android.app.ActivityThread$ServiceArgsData");
        Object args = ReflectionHelpers.callConstructor(argsType);
        ReflectionHelpers.setField(args, "token", token);
        ReflectionHelpers.setField(args, "args", press);
        ReflectionHelpers.setField(args, "startId", 1);
        java.lang.reflect.Method handle = type.getDeclaredMethod("handleServiceArgs", argsType);
        handle.setAccessible(true);
        handle.invoke(thread, args);
        ReflectionHelpers.<java.util.Map<Object, Object>>getField(thread, "mServices").remove(token);
    }

    private static boolean waitsForWrites(Thread t) {
        for (StackTraceElement e : t.getStackTrace()) {
            if (e.getClassName().equals("android.app.QueuedWork") && e.getMethodName().contains("waitToFinish")) return true;
        }
        return false;
    }

    /** Another setting is still being written: Android holds up the screen's thread, and with it the question. */
    @Test
    @Config(sdk = {28, 35}, shadows = AndroidApply.class)
    public void theQuestionsTimeStartsWhenItCanOpen() throws Exception {
        Prefs.setRemoteResume(access, true);
        TestApp.settle();
        Intent press = shadowOf(notification().actions[0].actionIntent).getSavedIntent();
        Thread screen = Thread.currentThread();
        CountDownLatch free = busyStorage();
        TestApp.prefs().edit().putBoolean("another_setting", true).apply();
        FutureTask<String> tries = new FutureTask<>(() -> {
            try {
                for (int i = 0; i < 400 && !waitsForWrites(screen); i++) Thread.sleep(20);
                if (!waitsForWrites(screen)) return "Android did not wait";
                later(10_000);
                return ai("resume").optString("error_code", "it was let through");
            } finally {
                free.countDown();
            }
        });
        new Thread(tries).start();
        deliver(press);
        assertEquals("paused", tries.get(20, TimeUnit.SECONDS));
        assertTrue(paused());
        assertTrue(opened());
        assertTrue("its own time starts now", PauseActivity.isAsking());
        noWindowComes();
        assertFalse(PauseActivity.isAsking());
        TestApp.settle();
    }

    /** The pause itself is no write that Android would hold up the screen's thread for. */
    @Test
    @Config(sdk = {28, 35}, shadows = AndroidApply.class)
    public void aSlowSaveOfThePauseDoesNotHoldUpTheScreen() throws Exception {
        TestApp.settle();
        assertTrue(Prefs.flush(access));
        Intent press = shadowOf(notification().actions[0].actionIntent).getSavedIntent();
        CountDownLatch free = busyStorage();
        try {
            long start = System.nanoTime();
            deliver(press);
            assertTrue("free after the app's own 4 seconds", System.nanoTime() - start < 7_000_000_000L);
            assertTrue(paused());
            assertTrue(opened());
            noWindowComes();
            tapNotification();
            assertFalse("the owner can resume", paused());
        } finally {
            free.countDown();
        }
        TestApp.settle();
        assertFalse(TestApp.prefs().getBoolean(Prefs.KEY_PAUSED, true));
    }

    /** What is on disk, read as a new run of the app would. Not while it is being written: reading puts back the backup. */
    private static boolean pausedOnDisk() throws Exception {
        android.content.SharedPreferences p = TestApp.prefs();
        java.lang.reflect.Constructor<?> read = p.getClass().getDeclaredConstructor(java.io.File.class, int.class);
        read.setAccessible(true);
        return ((android.content.SharedPreferences) read.newInstance(ReflectionHelpers.<java.io.File>getField(p, "mFile"), 0))
                .getBoolean(Prefs.KEY_PAUSED, false);
    }

    private static void awaitSaver() throws Exception {
        ReflectionHelpers.<java.util.concurrent.ExecutorService>getStaticField(BridgeService.class, "pauseSaver")
                .submit(() -> { }).get(20, TimeUnit.SECONDS);
        shadowOf(Looper.getMainLooper()).idle();
    }

    /** The end of the last pause is saved at last. That says nothing about the pause that has begun since. */
    @Test
    @Config(shadows = AndroidApply.class)
    public void anOlderSaveLeavesTheWarningOfTheNewPause() throws Exception {
        String warning = access.getString(R.string.pause_not_saved);
        BridgeService.setPaused(access, true);
        awaitSaver();
        assertTrue(Prefs.flush(access));
        CountDownLatch free = busyStorage();
        CountDownLatch others = new CountDownLatch(1);
        try {
            BridgeService.setPaused(access, false);
            // What the storage does after that, before it gets to the new pause.
            Runnable slow = () -> {
                try {
                    others.await(10, TimeUnit.SECONDS);
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                }
            };
            Class.forName("android.app.QueuedWork").getMethod("queue", Runnable.class, boolean.class).invoke(null, slow, false);
            TestApp.prefs().edit().putBoolean("another_setting", true).apply();
            BridgeService.setPaused(access, true);
            assertTrue(textOf(notification()).contains(warning));
            free.countDown();
            Thread.sleep(800);
            assertFalse("the new pause is not on disk", pausedOnDisk());
            assertTrue(BridgeState.get().pauseUnsaved);
            assertTrue(textOf(notification()).contains(warning));
            assertTrue(textOf(pausedNotice()).contains(warning));
        } finally {
            free.countDown();
            others.countDown();
        }
        awaitSaver();
        assertTrue(pausedOnDisk());
        assertFalse(BridgeState.get().pauseUnsaved);
        assertFalse(textOf(notification()).contains(warning));
        assertFalse(textOf(pausedNotice()).contains(warning));
    }

    @Test
    @Config(sdk = {28, 35}, shadows = AndroidApply.class)
    public void theOpenQuestionStopsWarningOnceItIsSaved() throws Exception {
        String warning = access.getString(R.string.pause_not_saved);
        CountDownLatch free = busyStorage();
        ActivityController<PauseActivity> c;
        try {
            BridgeService.pauseByOwner(access);
            c = question();
            assertTrue(shadowOf(ShadowAlertDialog.getLatestAlertDialog()).getMessage().toString().contains(warning));
        } finally {
            free.countDown();
        }
        awaitSaver();
        assertTrue(paused());
        String now = shadowOf(ShadowAlertDialog.getLatestAlertDialog()).getMessage().toString();
        assertFalse(now, now.contains(warning));
        assertTrue(now, now.contains("only you"));
        press(AlertDialog.BUTTON_NEGATIVE);
        assertFalse(paused());
        c.pause().stop().destroy();
    }

    @Test
    public void anErrorOnTheWayLeavesNoMark() throws Exception {
        Prefs.setRemoteResume(access, true);
        int[] calls = {0};
        android.content.Context failing = new android.content.ContextWrapper(access) {
            @Override public android.content.Context getApplicationContext() {
                if (++calls[0] == 2) throw new IllegalStateException("test");
                return super.getApplicationContext();
            }
        };
        try {
            BridgeService.pauseByOwner(failing);
            org.junit.Assert.fail("the error goes on");
        } catch (IllegalStateException expected) {
            assertTrue(paused());
        }
        noWindowComes();
        assertFalse(PauseActivity.isAsking());
        assertTrue(ai("resume").getBoolean("ok"));
    }

    /** Another window of the same activity comes and goes; the one on screen still asks. */
    @Test
    public void onlyItsOwnEndEndsTheAsking() throws Exception {
        Prefs.setRemoteResume(access, true);
        BridgeService.pauseByOwner(access);
        ActivityController<PauseActivity> first = question();
        first.pause();
        ActivityController<PauseActivity> second = question();
        first.stop().destroy();
        later(4_500);
        assertEquals("paused", ai("resume").getString("error_code"));

        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        Intent turnOn = shadowOf(notification().actions[0].actionIntent).getSavedIntent();
        Robolectric.buildActivity(PauseActivity.class, turnOn).create().destroy();
        assertEquals("a refused Resume", "paused", ai("resume").getString("error_code"));
        second.pause().stop().destroy();
        assertTrue(paused());
    }

    /** The owner's switch counts here, even if tsfunnel did not hear that it is off. */
    @Test
    public void theAppItselfKeepsTheResumeSwitch() throws Exception {
        BridgeService.setPaused(access, true);
        assertEquals("resume_on_phone", ai("resume").getString("error_code"));
        assertTrue(paused());

        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()
                .status("{\"paused\":true,\"remote_resume\":true,\"client_count\":0,\"clients\":[]}")
                .answer("/control/remote-resume", 200, "{\"ok\":true}")) {
            ControlClient.pollControl(access);
            TestApp.settle();
            String sent = tsfunnel.takeRequests();
            assertTrue(sent, sent.contains("/control/remote-resume {\"allow\":false}"));
        }
    }

    private static final int DOWN = android.view.MotionEvent.ACTION_DOWN, UP = android.view.MotionEvent.ACTION_UP;

    /** An AI's input of 80 ms, and when its touch went down. */
    private static long anAisTouch() {
        AiInputs.Input input = AiInputs.begin(Prefs.ownScreenOpen(TestApp.app()));
        long at = SystemClock.uptimeMillis();
        later(80);
        ended(input);
        return at;
    }

    private static void ended(AiInputs.Input input) {
        AiInputs.end(input, true);
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
    }

    /** The screen's thread does what waits for it. */
    private static void run() {
        shadowOf(Looper.getMainLooper()).idle();
    }

    /** A finger that went down at that time. The click it makes waits for the screen's thread. */
    private static void touch(android.view.View v, long at, int... actions) {
        for (int action : actions) {
            android.view.MotionEvent e = android.view.MotionEvent.obtain(at, Math.max(at, SystemClock.uptimeMillis()), action,
                    Math.max(1, v.getWidth() / 2), Math.max(1, v.getHeight() / 2), 0);
            v.dispatchTouchEvent(e);
            e.recycle();
        }
    }

    private static void key(android.view.View v, int code, int... actions) {
        long at = SystemClock.uptimeMillis();
        for (int action : actions) v.dispatchKeyEvent(new android.view.KeyEvent(at, at, action, code, 0));
    }

    private static boolean tool(android.view.View v) {
        return v.performAccessibilityAction(android.view.accessibility.AccessibilityNodeInfo.ACTION_CLICK, null);
    }

    private android.widget.Button cancelOfANewQuestion() {
        BridgeService.setPaused(access, false);
        BridgeService.pauseByOwner(access);
        question();
        run();
        later(1_100);
        assertTrue(paused());
        return ShadowAlertDialog.getLatestAlertDialog().getButton(AlertDialog.BUTTON_NEGATIVE);
    }

    /** The owner answers with a finger, a keyboard or an accessibility tool of their own. */
    @Test
    public void theOwnersOwnCancelCounts() throws Exception {
        for (int how = 0; how < 3; how++) {
            android.widget.Button cancel = cancelOfANewQuestion();
            anAisTouch();
            later(1_001);
            if (how == 0) touch(cancel, SystemClock.uptimeMillis(), DOWN, UP);
            else if (how == 1) key(cancel, android.view.KeyEvent.KEYCODE_ENTER, DOWN, UP);
            else assertTrue(tool(cancel));
            run();
            assertFalse("way " + how, paused());
        }
    }

    /** Whose a click is stays with it, whatever comes after it, and the owner's next one counts. */
    @Test
    public void aClickStaysWhoseItIs() throws Exception {
        java.util.List<java.util.function.Consumer<android.view.View>> after = java.util.Arrays.asList(
                v -> { },
                v -> touch(v, SystemClock.uptimeMillis(), DOWN),
                v -> touch(v, SystemClock.uptimeMillis(), DOWN, android.view.MotionEvent.ACTION_CANCEL),
                v -> key(v, android.view.KeyEvent.KEYCODE_SHIFT_LEFT, DOWN),
                v -> key(v, android.view.KeyEvent.KEYCODE_ENTER, DOWN, UP),
                v -> tool(v));
        for (int taps = 1; taps <= 2; taps++) {
            android.widget.Button cancel = cancelOfANewQuestion();
            // Android may give a touch the time at which it hands it on.
            for (long handedOn : new long[] {-1, 0, 250, 900}) {
                for (int i = 0; i < after.size(); i++) {
                    long at = anAisTouch();
                    if (handedOn >= 0) at = SystemClock.uptimeMillis() + handedOn;
                    later(1_000);
                    for (int n = 0; n < taps; n++) touch(cancel, at, DOWN, UP);
                    later(5_000);
                    after.get(i).accept(cancel);
                    run();
                    assertTrue(taps + " taps, " + handedOn + " ms, then " + i, paused());
                    if (i == 1) touch(cancel, SystemClock.uptimeMillis(), android.view.MotionEvent.ACTION_CANCEL);
                }
            }
            touch(cancel, SystemClock.uptimeMillis(), DOWN, UP);
            run();
            assertFalse("the owner's next one", paused());
        }
    }

    /** While an input runs and for a second after it nothing counts as the owner's, however it was made. */
    @Test
    public void nothingCountsNearAnInput() throws Exception {
        java.util.concurrent.locks.ReentrantLock lock = ReflectionHelpers.getStaticField(RpcDispatcher.class, "inputLock");
        for (int how = 0; how < 4; how++) {
            android.widget.Button cancel = cancelOfANewQuestion();
            for (long after : new long[] {-1, 0, 1, 250, 999}) {
                for (long made : new long[] {-500, -1, 0, 40, 80, 300}) {
                    long from = SystemClock.uptimeMillis();
                    AiInputs.Input input = AiInputs.begin(Prefs.ownScreenOpen(TestApp.app()));
                    lock.lock();
                    later(80);
                    if (after >= 0) {
                        ended(input);
                        lock.unlock();
                        later(after);
                    }
                    try {
                        if (how == 0) touch(cancel, from + made, DOWN, UP);
                        else if (how == 1) key(cancel, android.view.KeyEvent.KEYCODE_ENTER, DOWN, UP);
                        else if (how == 2) tool(cancel);
                        else cancel.performClick();
                        run();
                    } finally {
                        if (after < 0) {
                            ended(input);
                            lock.unlock();
                        }
                    }
                    assertTrue(after + " ms after, made at " + made + ", way " + how, paused());
                    later(2_000);
                }
            }
            touch(cancel, SystemClock.uptimeMillis(), DOWN, UP);
            run();
            assertFalse("the owner's next one, way " + how, paused());
        }
    }

    private static android.widget.Button homeButton(Screen s) {
        BridgeState.update(e -> { e.funnelReady = true; e.tsOnline = true; e.mcpUrl = "https://k7x2m.sp.log8.kr/mcp"; });
        s.refresh();
        return ReflectionHelpers.getField(s.activity, "statusActionBtn");
    }

    @Test
    public void theHomeButtonResumesForTheOwner() throws Exception {
        homeButton(Screen.launch(new Transcript()));
        BridgeService.setPaused(access, true);
        ActivityController<MainActivity> home = Robolectric.buildActivity(MainActivity.class).setup();
        run();
        android.widget.Button b = ReflectionHelpers.getField(home.get(), "statusActionBtn");
        assertEquals("Resume", b.getText().toString());
        assertTrue(b.isAttachedToWindow());
        later(1_100);
        touch(b, anAisTouch(), DOWN, UP);
        later(5_000);
        run();
        assertTrue(paused());
        touch(b, SystemClock.uptimeMillis(), DOWN, UP);
        run();
        assertFalse("the owner's own", paused());
        home.pause().stop().destroy();
    }

    @Test
    public void theHomeButtonDoesWhatItSays() throws Exception {
        android.widget.Button b = homeButton(Screen.launch(new Transcript()));
        assertEquals("Pause", b.getText().toString());
        // Paused over the cable a moment ago: the button still says Pause.
        BridgeService.setPaused(access, true);
        b.performClick();
        assertTrue(paused());

        assertEquals("Resume", b.getText().toString());
        b.performClick();
        assertTrue("the second tap of a double tap", paused());
        later(1_100);
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
        b.performClick();
        assertTrue("an AI's tap that was on its way", paused());
        later(1_100);
        b.performClick();
        assertFalse(paused());

        // And the other way round: it still says Resume, and the cable has ended the pause.
        BridgeService.setPaused(access, true);
        b = homeButton(Screen.launch(new Transcript()));
        assertEquals("Resume", b.getText().toString());
        BridgeService.setPaused(access, false);
        b.performClick();
        assertFalse(paused());
    }

    @Test
    public void turnBackOnEndsOnlyItsOwnPause() throws Exception {
        BridgeService.setPaused(access, true);
        shadowOf(Looper.getMainLooper()).idle();
        PendingIntent old = notification().actions[0].actionIntent;
        BridgeService.setPaused(access, false);
        BridgeService.setPaused(access, true);
        shadowOf(Looper.getMainLooper()).idle();
        later(1_800);
        Robolectric.buildActivity(PauseActivity.class, shadowOf(old).getSavedIntent()).setup();
        assertTrue(paused());
        tapNotification();
        assertFalse(paused());
    }

    @Test
    public void turnBackOnWaitsForTheUnlock() {
        KeyguardManager keyguard = TestApp.app().getSystemService(KeyguardManager.class);
        BridgeService.setPaused(access, true);
        shadowOf(Looper.getMainLooper()).idle();
        shadowOf(keyguard).setKeyguardLocked(true);
        shadowOf(keyguard).setIsDeviceLocked(true);
        tapNotification();
        assertTrue(paused());
        shadowOf(keyguard).setIsDeviceLocked(false);
        shadowOf(keyguard).setKeyguardLocked(false);
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse("the owner unlocked it", paused());
    }

    /** The storage is full. The pause holds, and the owner hears what a restart would do to it. */
    @Test
    public void aPauseThatCannotBeSavedSaysSo() {
        android.content.SharedPreferences p = TestApp.prefs();
        java.io.File disk = ReflectionHelpers.getField(p, "mFile");
        java.io.File backup = ReflectionHelpers.getField(p, "mBackupFile");
        String warning = TestApp.app().getString(R.string.pause_not_saved);
        ReflectionHelpers.setField(p, "mFile", new java.io.File(disk, "cannot-write"));
        ReflectionHelpers.setField(p, "mBackupFile", new java.io.File(disk, "cannot-backup"));
        try {
            BridgeService.pauseByOwner(access);
            assertTrue(paused());
            question();
            String message = shadowOf(ShadowAlertDialog.getLatestAlertDialog()).getMessage().toString();
            assertTrue(message, message.contains(warning));
            String text = notification().extras.getString(Notification.EXTRA_TEXT);
            assertTrue(text, text.contains(warning));
        } finally {
            ReflectionHelpers.setField(p, "mFile", disk);
            ReflectionHelpers.setField(p, "mBackupFile", backup);
        }
        // There is room again, and the next pause is saved.
        BridgeService.setPaused(access, false);
        BridgeService.setPaused(access, true);
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse(notification().extras.getString(Notification.EXTRA_TEXT).contains(warning));
    }
}
