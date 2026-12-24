package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.app.Activity;
import android.app.Notification;
import android.app.NotificationManager;
import android.content.Intent;
import android.content.pm.ProviderInfo;
import android.net.Uri;
import android.service.notification.StatusBarNotification;
import java.io.ByteArrayInputStream;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.shadows.ShadowLooper;
import org.robolectric.util.ReflectionHelpers;

/** What decides whether a file leaves the phone. Saving and the real picker are tried on emulators. */
@RunWith(RobolectricTestRunner.class)
public class FileTransferTest {
    private static final String ID = "f0123456789abcdef";
    private final Uri PICKED = Uri.parse("content://com.example.files/doc/1");

    private Bridge bridge;
    private File folder;

    @Before public void setup() {
        TestApp.reset();
        A11y.reset();
        PhoneAccessibilityService.instance = new A11y().service;
        bridge = new Bridge(new Transcript());
        folder = new File(TestApp.app().getFilesDir(), "tsnet-state/transfers");
        assertTrue(folder.isDirectory() || folder.mkdirs());
        provider("com.example.files");
    }

    @After public void nobodyTaps() {
        aiTapped(false);
        ReflectionHelpers.setStaticField(FileTransfer.class, "window", null);
    }

    private static void provider(String pkg) {
        ProviderInfo info = new ProviderInfo();
        info.packageName = pkg;
        info.authority = "com.example.files";
        info.name = pkg + ".Files";
        info.applicationInfo = new android.content.pm.ApplicationInfo();
        info.applicationInfo.packageName = pkg;
        shadowOf(TestApp.app().getPackageManager()).addOrUpdateProvider(info);
    }

    private static void aiTapped(boolean justNow) {
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", justNow ? android.os.SystemClock.uptimeMillis() : 0L);
    }

    private ActivityController<FilePickActivity> open() {
        FileTransfer.Window w = new FileTransfer.Window(ID, null, "*/*", 1000);
        ReflectionHelpers.setStaticField(FileTransfer.class, "window", w);
        ActivityController<FilePickActivity> a = Robolectric.buildActivity(FilePickActivity.class,
                new Intent().putExtra(FilePickActivity.FILE, ID)).create();
        Intent picker = shadowOf(a.get()).peekNextStartedActivityForResult().intent;
        assertEquals(Intent.ACTION_OPEN_DOCUMENT, picker.getAction());
        return a;
    }

    private void choose(ActivityController<FilePickActivity> a) {
        shadowOf(TestApp.app().getContentResolver())
                .registerInputStream(PICKED, new ByteArrayInputStream("picture".getBytes(StandardCharsets.UTF_8)));
        shadowOf(a.get()).receiveResult(shadowOf(a.get()).peekNextStartedActivityForResult().intent,
                Activity.RESULT_OK, new Intent().setData(PICKED));
    }

    private JSONObject picked() throws Exception {
        JSONObject now = bridge.dispatch("file_picked", "{\"file\":\"" + ID + "\"}");
        for (int i = 0; i < 400 && "copying".equals(now.optString("state")); i++) {
            Thread.sleep(5);
            now = bridge.dispatch("file_picked", "{\"file\":\"" + ID + "\"}");
        }
        return now;
    }

    @Test public void aFileTheAiTappedIsReady() throws Exception {
        ActivityController<FilePickActivity> a = open();
        aiTapped(true);
        choose(a);
        JSONObject now = picked();
        assertEquals(now.toString(), "ready", now.optString("state"));
        assertEquals(7, now.optInt("size"));
        assertEquals("picture", new String(Files.readAllBytes(new File(folder, ID).toPath()), StandardCharsets.UTF_8));
        ShadowLooper.idleMainLooper();
        assertTrue(a.get().isFinishing());
    }

    @Test public void aFileTheOwnerTappedStays() throws Exception {
        choose(open());
        assertEquals("picked_by_owner", picked().optString("error_code"));
        assertFalse(new File(folder, ID).exists());
    }

    @Test public void aProtectedAppsFileStays() throws Exception {
        shadowOf(TestApp.app().getPackageManager())
                .removeProvider(new android.content.ComponentName("com.example.files", "com.example.files.Files"));
        provider("com.example.bank");
        Prefs.saveSensitiveApps(TestApp.app(), Prefs.sensitiveApps(TestApp.app()).protect("com.example.bank"));
        ActivityController<FilePickActivity> a = open();
        aiTapped(true);
        choose(a);
        assertEquals("pick_not_allowed", picked().optString("error_code"));
        assertFalse(new File(folder, ID).exists());
    }

    /** Also when the pause is over again by the time the file is tapped. */
    @Test public void aPauseEndsThePicker() throws Exception {
        PauseGate.enter(TestApp.app());
        ActivityController<FilePickActivity> a = open();
        PauseGate.leave();
        Prefs.setPaused(TestApp.app(), true);
        Prefs.setPaused(TestApp.app(), false);
        aiTapped(true);
        choose(a);
        assertEquals("cancelled", picked().optString("state"));
        assertFalse(new File(folder, ID).exists());
    }

    @Test public void droppedWhilePausedClosesThePicker() throws Exception {
        ActivityController<FilePickActivity> a = open();
        Prefs.setPaused(TestApp.app(), true);
        bridge.dispatch("file_drop", "{\"file\":\"" + ID + "\"}");
        ShadowLooper.idleMainLooper();
        assertTrue(a.get().isFinishing());
        assertEquals("paused", bridge.dispatch("file_prepare", "{}").optString("error_code"));
    }

    @Test public void theNoticeNamesTheFileButNotOnTheLockScreen() throws Exception {
        assertTrue(bridge.dispatch("file_notice", "{\"name\":\"secret plan.pdf\",\"by\":\"Claude\"}").optBoolean("ok"));
        NotificationManager nm = TestApp.app().getSystemService(NotificationManager.class);
        Notification shown = null;
        for (StatusBarNotification n : nm.getActiveNotifications()) {
            if (n.getId() == BridgeService.FILE_NOTIFICATION_ID) shown = n.getNotification();
        }
        assertNotNull(shown);
        assertTrue(shown.extras.getString(Notification.EXTRA_TEXT).contains("secret plan.pdf"));
        assertTrue(shown.extras.getString(Notification.EXTRA_TEXT).contains("Claude"));
        assertEquals(Notification.VISIBILITY_PRIVATE, shown.visibility);
        assertFalse(shown.publicVersion.extras.toString().contains("secret"));

        shadowOf(nm).setNotificationsEnabled(false);
        assertFalse(bridge.dispatch("file_notice", "{\"name\":\"a\",\"by\":\"Claude\"}").optBoolean("ok"));
    }
}
