package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.app.Activity;
import android.app.KeyguardManager;
import android.app.Notification;
import android.app.NotificationManager;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Intent;
import android.content.pm.ProviderInfo;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.SystemClock;
import android.provider.OpenableColumns;
import android.service.notification.StatusBarNotification;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Collections;
import java.util.HashSet;
import java.util.Set;
import java.util.concurrent.atomic.AtomicInteger;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.shadows.ShadowContentResolver;
import org.robolectric.shadows.ShadowLooper;
import org.robolectric.shadows.ShadowStatFs;
import org.robolectric.util.ReflectionHelpers;

/** What decides whether a file leaves the phone. Saving and the real picker are tried on emulators. */
@RunWith(RobolectricTestRunner.class)
public class FileTransferTest {
    private static final String ID = "f0123456789abcdef";
    private static final String PICKER = "com.google.android.documentsui";
    private static final String AI = "client_ai";
    private static final long TURN = 7;
    private final Uri PICKED = Uri.parse("content://com.example.files/doc/1");

    private A11y screen;
    private Bridge bridge;
    private File folder;

    @Before public void setup() {
        TestApp.reset();
        A11y.reset();
        screen = new A11y();
        PhoneAccessibilityService.instance = screen.service;
        bridge = new Bridge(new Transcript());
        folder = new File(TestApp.app().getFilesDir(), "tsnet-state/transfers");
        assertTrue(folder.isDirectory() || folder.mkdirs());
        provider("com.example.files");
        ShadowContentResolver.registerProviderInternal("com.example.files", new Provider());
    }

    @After public void nobodyTaps() {
        ReflectionHelpers.setStaticField(FileTransfer.class, "window", null);
    }

    /** A provider that knows the name of its file. */
    private static class Provider extends ContentProvider {
        @Override public boolean onCreate() {
            return true;
        }

        @Override public Cursor query(Uri uri, String[] columns, String where, String[] args, String order) {
            MatrixCursor c = new MatrixCursor(new String[] {OpenableColumns.DISPLAY_NAME});
            c.addRow(new Object[] {ROW});
            return c;
        }

        @Override public String getType(Uri uri) {
            return null;
        }

        @Override public Uri insert(Uri uri, ContentValues v) {
            return null;
        }

        @Override public int delete(Uri uri, String where, String[] args) {
            return 0;
        }

        @Override public int update(Uri uri, ContentValues v, String where, String[] args) {
            return 0;
        }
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

    private static final String ROW = "mine.png";
    private Runnable onTap;
    private byte[] content = "picture".getBytes(StandardCharsets.UTF_8);

    /** The picker's list, with a file in each row; onTap is what a tap does. */
    private void showPicker() {
        Node list = Node.of(PICKER, "androidx.recyclerview.widget.RecyclerView", 0, 50, 320, 400);
        for (String name : new String[] {ROW, "other.png"}) {
            int top = 50 + 60 * list.info.getChildCount();
            Node row = Node.of(PICKER, "android.widget.LinearLayout", 0, top, 320, top + 60).click()
                    .add(Node.of(PICKER, "android.widget.TextView", 60, top, 300, top + 30).text(name));
            shadowOf(row.info).setOnPerformActionListener((action, args) -> tapped());
            Node preview = Node.of(PICKER, "android.widget.FrameLayout", 300, top, 320, top + 60).desc("Preview " + name).click();
            shadowOf(preview.info).setOnPerformActionListener((action, args) -> tapped());
            list.add(row.add(preview));
        }
        Node open = Node.of(PICKER, "android.widget.Button", 0, 420, 100, 460).text("Open").click();
        shadowOf(open.info).setOnPerformActionListener((action, args) -> tapped());
        screen.app("Files", Node.of(PICKER, "android.widget.FrameLayout", 0, 0, 320, 470).add(list, open));
    }

    private boolean tapped() {
        if (onTap != null) onTap.run();
        return true;
    }

    private JSONObject call(String action, String caller, long turn, String params) throws Exception {
        JSONObject p = new JSONObject(params).put(RpcDispatcher.PARAM_CALLER_ID, caller).put("_screen_turn", turn);
        return bridge.dispatch(action, p.toString());
    }

    private void aiTaps(String text) throws Exception {
        JSONObject out = call("click", AI, TURN, "{\"text\":\"" + text + "\",\"return_tree\":false}");
        assertEquals(out.toString(), "sent", out.optString("outcome"));
    }

    private ActivityController<FilePickActivity> open() {
        return open(1000);
    }

    private ActivityController<FilePickActivity> open(long max) {
        FileTransfer.Window w = new FileTransfer.Window(ID, null, "*/*", max, AI, TURN);
        ReflectionHelpers.setStaticField(FileTransfer.class, "window", w);
        ActivityController<FilePickActivity> a = Robolectric.buildActivity(FilePickActivity.class,
                new Intent().putExtra(FilePickActivity.FILE, ID)).create();
        Intent picker = shadowOf(a.get()).peekNextStartedActivityForResult().intent;
        assertEquals(Intent.ACTION_OPEN_DOCUMENT, picker.getAction());
        showPicker();
        return a;
    }

    private void choose(ActivityController<FilePickActivity> a) {
        shadowOf(TestApp.app().getContentResolver())
                .registerInputStream(PICKED, new ByteArrayInputStream(content));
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
        onTap = () -> choose(a);
        aiTaps(ROW);
        JSONObject now = picked();
        assertEquals(now.toString(), "ready", now.optString("state"));
        assertEquals(7, now.optInt("size"));
        assertEquals("picture", new String(Files.readAllBytes(new File(folder, ID).toPath()), StandardCharsets.UTF_8));
        ShadowLooper.idleMainLooper();
        assertTrue(a.get().isFinishing());
    }

    @Test public void aFileTheOwnerTappedStays() throws Exception {
        choose(open());
        notTaken();
    }

    private void notTaken() throws Exception {
        assertEquals("picked_by_owner", picked().optString("error_code"));
        assertFalse(new File(folder, ID).exists());
    }

    /** What an AI does besides tapping a file says nothing about who chose one. */
    @Test public void aFileTheOwnerTapsRightAfterAnotherInputStays() throws Exception {
        ActivityController<FilePickActivity> a = open();
        assertEquals("sent", call("clipboard", AI, TURN, "{\"action\":\"write\",\"text\":\"x\"}").optString("outcome"));
        choose(a);
        notTaken();
    }

    @Test public void aFileTheOwnerTapsWhileTheAiTapsAnotherStays() throws Exception {
        ActivityController<FilePickActivity> a = open();
        onTap = () -> choose(a);
        aiTaps("other.png");
        notTaken();
    }

    /** The room was there when the picker opened, and something else has used it since. */
    @Test public void aFileThatFillsThePhoneIsGivenUp() throws Exception {
        content = new byte[9 << 20];
        ShadowStatFs.registerStats(TestApp.app().getFilesDir(), 1000, 1, 1);
        ActivityController<FilePickActivity> a = open(20L << 20);
        onTap = () -> choose(a);
        aiTaps(ROW);
        assertEquals("storage_full", picked().optString("error_code"));
        assertFalse(new File(folder, ID).exists());
    }

    /** Nothing says which file a button stands for. */
    @Test public void aFileChosenWithAButtonStays() throws Exception {
        ActivityController<FilePickActivity> a = open();
        onTap = () -> choose(a);
        aiTaps("Open");
        notTaken();
    }

    /** Buttons inside a file's row do not choose it, though its name is next to them. */
    @Test public void aFileChosenWithThePreviewInItsRowStays() throws Exception {
        ActivityController<FilePickActivity> a = open();
        onTap = () -> choose(a);
        JSONObject out = call("click", AI, TURN, "{\"desc\":\"Preview " + ROW + "\",\"return_tree\":false}");
        assertEquals(out.toString(), "sent", out.optString("outcome"));
        notTaken();
    }

    @Test public void aTapLongAgoDoesNotCount() throws Exception {
        ActivityController<FilePickActivity> a = open();
        aiTaps(ROW);
        SystemClock.sleep(RpcDispatcher.INPUT_SETTLE_MS + 1);
        choose(a);
        notTaken();
    }

    /** The picker belongs to the AI that asked, for as long as it has the screen. */
    @Test public void thePickerClosesForAnotherAiAndAnotherTurn() throws Exception {
        for (Object[] who : new Object[][] {{"client_other", TURN + 1}, {AI, TURN + 1}}) {
            ActivityController<FilePickActivity> a = open();
            call("get_tree", (String) who[0], (Long) who[1], "{}");
            ShadowLooper.idleMainLooper();
            assertTrue(a.get().isFinishing());
            assertEquals("cancelled", picked().optString("state"));
        }
    }

    @Test public void aProtectedAppsFileStays() throws Exception {
        shadowOf(TestApp.app().getPackageManager())
                .removeProvider(new android.content.ComponentName("com.example.files", "com.example.files.Files"));
        provider("com.example.bank");
        Prefs.saveSensitiveApps(TestApp.app(), Prefs.sensitiveApps(TestApp.app()).protect("com.example.bank"));
        ActivityController<FilePickActivity> a = open();
        onTap = () -> choose(a);
        aiTaps(ROW);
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
        onTap = () -> choose(a);
        aiTaps(ROW);
        assertEquals("cancelled", picked().optString("state"));
        assertFalse(new File(folder, ID).exists());
    }

    /** Not even a lock screen that opens with a swipe is opened for a file. */
    @Test public void aLockedPhoneOpensNoFileWindow() throws Exception {
        KeyguardManager km = TestApp.app().getSystemService(KeyguardManager.class);
        shadowOf(km).setKeyguardLocked(true);
        for (String action : new String[] {"file_pick", "file_save_as"}) {
            JSONObject out = call(action, AI, TURN, "{\"file\":\"" + ID + "\",\"name\":\"a.jpg\"}");
            assertEquals(out.toString(), "device_locked", out.optString("error_code"));
        }
        assertNull(shadowOf(TestApp.app()).getNextStartedActivity());
    }

    // ---- saving a file that came --------------------------------------------------

    private final Uri SHOWN = Uri.parse("content://media/external_primary/downloads/1");
    private int updated;
    private int rows = 1;
    private int deleted;

    /** The gallery, or on Android 9 the place chosen in the save window. */
    private final Set<String> made = Collections.synchronizedSet(new HashSet<>());
    private String shownAs;
    private String full;
    private final AtomicInteger naming = new AtomicInteger();
    private final AtomicInteger namingAtOnce = new AtomicInteger();

    private final class Gallery extends Provider {
        /** Android picks a free name here, and two at once may pick the same one. */
        private void name() {
            namingAtOnce.accumulateAndGet(naming.incrementAndGet(), Math::max);
            try {
                Thread.sleep(100);
            } catch (InterruptedException e) {
                throw new IllegalStateException(e);
            }
            naming.decrementAndGet();
        }

        @Override public Uri insert(Uri uri, ContentValues v) {
            made.add(v.getAsString(OpenableColumns.DISPLAY_NAME));
            return SHOWN;
        }

        @Override public int update(Uri uri, ContentValues v, String where, String[] args) {
            name();
            shownAs = v.getAsString(OpenableColumns.DISPLAY_NAME);
            if (shownAs.equals(full)) throw new IllegalStateException("Failed to create unique file");
            updated++;
            return rows;
        }

        @Override public int delete(Uri uri, String where, String[] args) {
            deleted++;
            return 1;
        }

        @Override public Bundle call(String method, String arg, Bundle extras) {
            if ("android:deleteDocument".equals(method)) deleted++;
            return new Bundle();
        }
    }

    private JSONObject save(Runnable atClose) throws Exception {
        ShadowContentResolver.registerProviderInternal("media", new Gallery());
        into(SHOWN, atClose);
        return bridge.dispatch("file_save", "{\"file\":\"" + ID + "\",\"name\":\"a.pdf\",\"kind\":\"file\"}");
    }

    private void into(Uri uri, Runnable atClose) throws Exception {
        Files.write(new File(folder, ID).toPath(), content);
        shadowOf(TestApp.app().getContentResolver()).registerOutputStream(uri, new ByteArrayOutputStream() {
            @Override public void close() throws IOException {
                atClose.run();
            }
        });
    }

    @Test public void aFileThatCameIsShown() throws Exception {
        JSONObject out = save(() -> { });
        assertTrue(out.toString(), out.optBoolean("saved"));
        assertEquals(1, updated);
        assertEquals(0, deleted);
    }

    /**
     * Seen on Android 13 and 15: of two files of one name, begun or ended together, one was gone. Android names a
     * file on its way by its name and the second, and looks for a free name without holding it.
     */
    @Test public void twoFilesOfOneNameKeepApart() throws Exception {
        String other = "f0000000000000002";
        Files.write(new File(folder, other).toPath(), content);
        ShadowContentResolver.registerProviderInternal("media", new Gallery());
        Thread second = new Thread(() -> bridge.dispatch("file_save", "{\"file\":\"" + other + "\",\"name\":\"a.pdf\",\"kind\":\"file\"}"));
        second.start();
        assertTrue(save(() -> { }).optBoolean("saved"));
        second.join();
        assertEquals(2, updated);
        assertEquals(1, namingAtOnce.get());
        assertEquals(made.toString(), 2, made.size());
        assertEquals("a.pdf", shownAs);
    }

    /** Seen on Android 13 and 15: after 32 files of one name Android finds no free number any more. */
    @Test public void aNameThatIsUsedUpGetsTheTime() throws Exception {
        full = "a.pdf";
        JSONObject out = save(() -> { });
        assertTrue(out.toString(), out.optBoolean("saved"));
        assertTrue(shownAs, shownAs.matches("a \\d{8}-\\d{6}\\.pdf"));
        assertEquals(0, deleted);
    }

    /** The transfer ends after its last byte is copied: the file does not show up all the same. */
    @Test public void aFileStoppedAtTheLastMomentIsNotShown() throws Exception {
        JSONObject out = save(() -> new File(folder, ID).delete());
        assertEquals(out.toString(), "transfer_ended", out.optString("error_code"));
        assertEquals(0, updated);
        assertEquals(1, deleted);
    }

    @Test public void aFileTheGalleryLostIsNotCalledSaved() throws Exception {
        rows = 0;
        assertEquals("save_failed", save(() -> { }).optString("error_code"));
    }

    @Test public void anAndroid9FileThatFailsAtItsEndIsTakenBack() throws Exception {
        ProviderInfo info = new ProviderInfo();
        info.authority = "com.example.files";
        Gallery place = new Gallery();
        place.attachInfo(TestApp.app(), info);
        ShadowContentResolver.registerProviderInternal(info.authority, place);
        Uri doc = Uri.parse("content://com.example.files/document/1");
        into(doc, () -> {
            throw new IllegalStateException("disk gone");
        });
        FileTransfer.Window w = new FileTransfer.Window(ID, "a.pdf", "application/pdf", 0, AI, TURN);
        ReflectionHelpers.setStaticField(FileTransfer.class, "window", w);
        FileTransfer.chosen(TestApp.app(), w, doc, () -> { });
        assertEquals("save_failed", picked().optString("error_code"));
        assertEquals(1, deleted);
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
