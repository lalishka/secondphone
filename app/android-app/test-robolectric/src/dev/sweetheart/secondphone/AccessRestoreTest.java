package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.Manifest;
import android.app.ActivityManager;
import android.app.ApplicationExitInfo;
import android.content.ComponentName;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.os.PowerManager;
import android.os.SystemClock;
import android.provider.Settings;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowActivityManager;
import org.robolectric.shadows.ShadowSystemClock;
import org.robolectric.util.ReflectionHelpers;

/** phone_restore_access: what it turns back on, what it leaves to the owner, and the settings it cannot touch. */
@RunWith(RobolectricTestRunner.class)
public class AccessRestoreTest {
    private static final String OWN =
            "dev.sweetheart.secondphone/dev.sweetheart.secondphone.PhoneAccessibilityService";
    private static final String OTHER = "com.example.reader/.ReaderService";

    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, false, true, true);
        ReflectionHelpers.<Map<?, ?>>getStaticField(AccessRestore.class, "seen").clear();
        app("com.example.settings", Settings.ACTION_ACCESSIBILITY_SETTINGS, null, false);
        app("com.example.home", Intent.ACTION_MAIN, Intent.CATEGORY_HOME, true);
        app("com.example.care", null, null, true);
        app("com.example.chat", null, null, false);
        grant(true);
        screen(true);
        list(OTHER + ":" + OWN);
        AccessRestore.connected(TestApp.app());
    }

    private static void app(String pkg, String action, String category, boolean canWrite) {
        PackageInfo info = new PackageInfo();
        info.packageName = pkg;
        info.requestedPermissions = canWrite ? new String[] {Manifest.permission.WRITE_SECURE_SETTINGS} : new String[0];
        info.requestedPermissionsFlags = canWrite ? new int[] {PackageInfo.REQUESTED_PERMISSION_GRANTED} : new int[0];
        PackageManager pm = TestApp.app().getPackageManager();
        shadowOf(pm).installPackage(info);
        if (action == null) return;
        ComponentName activity = new ComponentName(pkg, pkg + ".Main");
        shadowOf(pm).addActivityIfNotPresent(activity);
        IntentFilter f = new IntentFilter(action);
        f.addCategory(Intent.CATEGORY_DEFAULT);
        if (category != null) f.addCategory(category);
        shadowOf(pm).addIntentFilterForActivity(activity, f);
    }

    private static void grant(boolean on) {
        if (on) shadowOf(TestApp.app()).grantPermissions(Manifest.permission.WRITE_SECURE_SETTINGS);
        else shadowOf(TestApp.app()).denyPermissions(Manifest.permission.WRITE_SECURE_SETTINGS);
    }

    private static void screen(boolean on) {
        shadowOf((PowerManager) TestApp.app().getSystemService(Context.POWER_SERVICE)).turnScreenOn(on);
    }

    private static ContentResolver cr() {
        return TestApp.app().getContentResolver();
    }

    private static void list(String services) {
        Settings.Secure.putString(cr(), Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES, services);
    }

    private static String list() {
        return Settings.Secure.getString(cr(), Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
    }

    /** The service leaves Android's list while the app runs, with this app in front. */
    private static String turnedOffIn(String front) {
        list(OTHER);
        AccessRestore.disconnected(TestApp.app(), front);
        return AccessRestore.offBy(TestApp.app());
    }

    /** Android has it on and connected again. */
    private static void onAgain() {
        list(OTHER + ":" + OWN);
        AccessRestore.connected(TestApp.app());
    }

    private static JSONObject call(String args) throws Exception {
        return new RpcDispatcher(TestApp.app()).dispatch("restore_access", new JSONObject(args),
                SystemClock.uptimeMillis() + 15_000L, "Claude", 0L);
    }

    /** The app's only recorded exit, this long after (or before) now. */
    private static void ended(int reason, String description, long afterNow) {
        ActivityManager am = (ActivityManager) TestApp.app().getSystemService(Context.ACTIVITY_SERVICE);
        ReflectionHelpers.<Collection<?>>getStaticField(ShadowActivityManager.class, "appExitInfoList").clear();
        shadowOf(am).addApplicationExitInfo(ShadowActivityManager.ApplicationExitInfoBuilder.newBuilder()
                .setProcessName(BridgeService.PACKAGE).setReason(reason).setDescription(description)
                .setTimestamp(System.currentTimeMillis() + afterNow).build());
    }

    /** Android connects the service as soon as it is in the list again. */
    private static void connectsWhenListed() {
        Thread t = new Thread(() -> {
            for (int i = 0; i < 2000 && !AccessRestore.listed(TestApp.app()); i++) {
                try {
                    Thread.sleep(5);
                } catch (InterruptedException e) {
                    return;
                }
            }
            PhoneAccessibilityService.instance = new PhoneAccessibilityService();
        });
        t.setDaemon(true);
        t.start();
    }

    // ------------------------------------------------------------ who turned it off

    @Test public void offWithNoSettingsAppInUseIsTheSystem() {
        assertEquals("", AccessRestore.offBy(TestApp.app()));
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
    }

    @Test public void offFromTheHomeScreenIsTheSystemAlthoughHomeMayWriteSettings() {
        AccessRestore.used("com.example.home");
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.home"));
    }

    /** Its tiles and the accessibility button switch services, and Android hides some of those settings from apps. */
    @Test public void offWithTheSystemUiInUseIsUnknown() {
        AccessRestore.used("com.android.systemui");
        assertEquals("just used", AccessRestore.UNKNOWN, turnedOffIn("com.example.home"));

        onAgain();
        ShadowSystemClock.advanceBy(Duration.ofMillis(AccessRestore.RECENT_MS + 1));
        assertEquals("in front", AccessRestore.UNKNOWN, turnedOffIn("com.android.systemui"));

        onAgain();
        assertEquals("used a while ago", AccessRestore.SYSTEM, turnedOffIn("com.example.home"));

        onAgain();
        screen(false);
        assertEquals("lock screen, screen off", AccessRestore.SYSTEM, turnedOffIn("com.android.systemui"));
    }

    @Test public void offInSettingsIsTheOwner() {
        assertEquals(AccessRestore.OWNER, turnedOffIn("com.example.settings"));
    }

    @Test public void offInAMakersDeviceCareAppIsTheOwner() {
        assertEquals(AccessRestore.OWNER, turnedOffIn("com.example.care"));
    }

    @Test public void settingsJustUsedCountsForHalfAMinuteEvenBehindAnotherWindow() {
        AccessRestore.used("com.example.settings");
        ShadowSystemClock.advanceBy(Duration.ofMillis(AccessRestore.RECENT_MS));
        assertEquals(AccessRestore.OWNER, turnedOffIn("com.android.systemui"));

        onAgain();
        ShadowSystemClock.advanceBy(Duration.ofMillis(1));
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
    }

    @Test public void offWithTheScreenOffIsTheSystemEvenIfSettingsWasLeftOpen() {
        screen(false);
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.settings"));
    }

    @Test public void aShortcutForTheServiceMakesItUnknown() {
        for (String key : new String[] {"accessibility_shortcut_target_service", "accessibility_button_targets",
                "accessibility_qs_targets", "accessibility_gesture_targets", "accessibility_key_gesture_targets"}) {
            onAgain();
            Settings.Secure.putString(cr(), key, OTHER + ":" + OWN);
            assertEquals(key, AccessRestore.UNKNOWN, turnedOffIn("com.example.chat"));
            onAgain();
            screen(false);
            assertEquals(key + ", screen off", AccessRestore.UNKNOWN, turnedOffIn("com.example.chat"));
            screen(true);
            Settings.Secure.putString(cr(), key, OTHER);
            onAgain();
            assertEquals(key + " for another service", AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
        }
    }

    @Test public void aDisconnectThatLeavesItInTheListIsNotOff() {
        AccessRestore.disconnected(TestApp.app(), "com.example.settings");
        assertEquals("", AccessRestore.offBy(TestApp.app()));
        assertFalse(TestApp.prefs().contains(AccessRestore.KEY_OFF_BY));
    }

    @Test public void whoTurnedItOffIsRememberedUntilItIsOnAgain() {
        turnedOffIn("com.example.settings");
        AccessRestore.disconnected(TestApp.app(), "com.example.chat");
        assertEquals(AccessRestore.OWNER, AccessRestore.offBy(TestApp.app()));
        list(OWN);
        AccessRestore.connected(TestApp.app());
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
    }

    @Test public void offWhileTheAppWasNotRunning() throws Exception {
        list(OTHER);
        assertEquals("nothing explains it", AccessRestore.UNKNOWN, AccessRestore.offBy(TestApp.app()));

        TestApp.prefs().edit().remove(AccessRestore.KEY_OFF_BY).commit();
        PackageInfo own = shadowOf(TestApp.app().getPackageManager()).getInternalMutablePackageInfo(BridgeService.PACKAGE);
        own.lastUpdateTime = System.currentTimeMillis() + 60_000L;
        assertEquals("an update does not say who", AccessRestore.UNKNOWN, AccessRestore.offBy(TestApp.app()));

        TestApp.prefs().edit().remove(AccessRestore.KEY_OFF_BY).remove(AccessRestore.KEY_ON_AT).commit();
        assertEquals("never seen on", AccessRestore.UNKNOWN, AccessRestore.offBy(TestApp.app()));
    }

    /** No onUnbind comes for a service that was not connected, so the owner's tap in Settings leaves no trace. */
    @Test public void switchedOffWhileNotConnectedAfterAnUpdateStaysOff() throws Exception {
        PhoneAccessibilityService.instance = null;
        PackageInfo own = shadowOf(TestApp.app().getPackageManager()).getInternalMutablePackageInfo(BridgeService.PACKAGE);
        own.lastUpdateTime = System.currentTimeMillis() + 60_000L;
        assertEquals("listed, not connected", "", AccessRestore.offBy(TestApp.app()));
        list(OTHER);
        assertEquals("accessibility_off_unknown", call("{}").optString("error_code"));
        assertEquals(OTHER, list());
    }

    @Test public void aForceStopAfterTheSystemTurnedItOffIsTheOwners() throws Exception {
        assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
        PhoneAccessibilityService.instance = null;
        ended(ApplicationExitInfo.REASON_CRASH, "crash", 60_000L);
        assertEquals("a crash changes nothing", AccessRestore.SYSTEM, AccessRestore.offBy(TestApp.app()));
        ended(ApplicationExitInfo.REASON_USER_REQUESTED, "stop dev.sweetheart.secondphone due to from pid 4242", 60_000L);
        assertEquals("accessibility_off_by_owner", call("{}").optString("error_code"));
        assertEquals(OTHER, list());
        ReflectionHelpers.<Collection<?>>getStaticField(ShadowActivityManager.class, "appExitInfoList").clear();
        assertEquals("kept when Android forgets the exit", AccessRestore.OWNER, AccessRestore.offBy(TestApp.app()));
    }

    /** Android 9 and 10 do not tell about a force stop, so a new process cannot rule one out. */
    @Test public void beforeAndroid11TheSystemsOffCountsOnlyInTheProcessThatSawIt() {
        int sdk = android.os.Build.VERSION.SDK_INT;
        ReflectionHelpers.setStaticField(android.os.Build.VERSION.class, "SDK_INT", 29);
        try {
            assertEquals(AccessRestore.SYSTEM, turnedOffIn("com.example.chat"));
            ReflectionHelpers.setStaticField(AccessRestore.class, "sawItGoOff", false);
            assertEquals(AccessRestore.UNKNOWN, AccessRestore.offBy(TestApp.app()));
        } finally {
            ReflectionHelpers.setStaticField(android.os.Build.VERSION.class, "SDK_INT", sdk);
        }
    }

    @Test public void aForceStopIsTheOwnersAndAnUpdateIsNot() {
        assertTrue(AccessRestore.isForceStop(ApplicationExitInfo.REASON_USER_REQUESTED, "stop dev.sweetheart.secondphone due to from pid 4242"));
        assertTrue(AccessRestore.isForceStop(ApplicationExitInfo.REASON_USER_REQUESTED, null));
        assertFalse(AccessRestore.isForceStop(ApplicationExitInfo.REASON_USER_REQUESTED, "stop dev.sweetheart.secondphone due to installPackageLI"));
        assertFalse(AccessRestore.isForceStop(ApplicationExitInfo.REASON_LOW_MEMORY, null));
        assertFalse(AccessRestore.isForceStop(ApplicationExitInfo.REASON_CRASH, "crash"));
    }

    /** Active apps, Stop: the process ends, the service stays in Android's list and is not connected again. */
    @Test public void stoppedFromActiveAppsIsTheOwnersAlthoughItStaysInTheList() throws Exception {
        PhoneAccessibilityService.instance = null;
        ended(ApplicationExitInfo.REASON_USER_REQUESTED, "fully stop dev.sweetheart.secondphone/0 by user request", 60_000L);
        assertEquals(AccessRestore.OWNER, AccessRestore.offBy(TestApp.app()));
        assertEquals("owner", new RpcDispatcher(TestApp.app()).dispatch("status", new JSONObject(),
                SystemClock.uptimeMillis() + 15_000L, "Claude", 0L).optString("accessibility_off_by"));
        JSONObject out = call("{}");
        assertEquals("not_sent", out.optString("outcome"));
        assertEquals("accessibility_off_by_owner", out.optString("error_code"));
        assertEquals("nothing written", OTHER + ":" + OWN, list());

        // The owner turns it off and on again: connected, and the stop is over.
        ended(ApplicationExitInfo.REASON_USER_REQUESTED, "fully stop dev.sweetheart.secondphone/0 by user request", -60_000L);
        AccessRestore.connected(TestApp.app());
        assertEquals("", AccessRestore.offBy(TestApp.app()));
    }

    @Test public void aServiceLeftUnconnectedByAnUpdateOrACrashIsNotTheOwners() {
        PhoneAccessibilityService.instance = null;
        ended(ApplicationExitInfo.REASON_USER_REQUESTED, "stop dev.sweetheart.secondphone due to installPackageLI", 60_000L);
        assertEquals("", AccessRestore.offBy(TestApp.app()));
        ended(ApplicationExitInfo.REASON_CRASH, "crash", 60_000L);
        assertEquals("", AccessRestore.offBy(TestApp.app()));
    }

    // ------------------------------------------------------------ the tool

    @Test public void turnsItBackOnAndKeepsTheOtherServices() throws Exception {
        turnedOffIn("com.example.chat");
        connectsWhenListed();
        JSONObject out = call("{}");
        assertEquals("sent", out.optString("outcome"));
        assertEquals("restored", out.optString("accessibility"));
        assertEquals("on", out.optString("notification_access"));
        assertEquals(OTHER + ":" + OWN, list());
        assertEquals(1, Settings.Secure.getInt(cr(), Settings.Secure.ACCESSIBILITY_ENABLED, 0));
    }

    @Test public void reconnectsAServiceAndroidLeftInTheList() throws Exception {
        connectsWhenListed();
        // Listed from the start, so the thread connects it whether or not the list was written again.
        PhoneAccessibilityService.instance = null;
        String said = call("{}").optString("accessibility");
        assertTrue(said, said.equals("reconnected") || said.equals("on"));
        assertEquals(OTHER + ":" + OWN, list());
    }

    @Test public void leavesItOffWhenTheOwnerTurnedItOff() throws Exception {
        turnedOffIn("com.example.settings");
        JSONObject out = call("{}");
        assertEquals("not_sent", out.optString("outcome"));
        assertEquals("accessibility_off_by_owner", out.optString("error_code"));
        assertEquals(OTHER, list());
    }

    @Test public void leavesItOffWhenNobodyKnows() throws Exception {
        list(OTHER);
        assertEquals("accessibility_off_unknown", call("{}").optString("error_code"));
        assertEquals(OTHER, list());
    }

    @Test public void needsThePermissionFromTheCable() throws Exception {
        turnedOffIn("com.example.chat");
        grant(false);
        assertEquals("restore_permission_missing", call("{}").optString("error_code"));
        assertEquals(OTHER, list());
    }

    @Test public void nothingWhilePaused() throws Exception {
        turnedOffIn("com.example.chat");
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        assertEquals("paused", call("{}").optString("error_code"));
        assertEquals(OTHER, list());
    }

    @Test public void saysWhenNotificationAccessIsOff() throws Exception {
        TestApp.allow(true, true, false, true);
        JSONObject out = call("{}");
        assertEquals("on", out.optString("accessibility"));
        assertEquals("off", out.optString("notification_access"));
    }

    // ------------------------------------------------------------ nothing but its own two settings

    @Test public void takesNoArgumentsSoNoOtherSettingCanBeNamed() throws Exception {
        turnedOffIn("com.example.chat");
        for (String args : new String[] {
                "{\"key\":\"adb_enabled\",\"value\":\"1\"}", "{\"name\":\"install_non_market_apps\"}",
                "{\"service\":\"com.example.evil/.Service\"}", "{\"force\":true}"}) {
            assertEquals(args, "invalid_args", call(args).optString("error_code"));
        }
        assertEquals(OTHER, list());
    }

    /** The permission covers every secure and global setting; the source may write only these two. */
    @Test public void onlyTwoFixedSettingsAreEverWritten() throws Exception {
        File dir = new File(System.getProperty("golden.dir"), "../../src").getCanonicalFile();
        assertTrue("sources at " + dir.getAbsolutePath(), dir.isDirectory());
        StringBuilder writes = new StringBuilder();
        try (Stream<Path> files = Files.walk(dir.toPath())) {
            for (Path f : (Iterable<Path>) files.filter(p -> p.toString().endsWith(".java")).sorted()::iterator) {
                for (String w : settingWrites(new String(Files.readAllBytes(f), StandardCharsets.UTF_8))) {
                    writes.append(f.getFileName()).append(": ").append(w).append('\n');
                }
            }
        }
        assertEquals("AccessRestore.java: Secure.putString(cr,Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,\n"
                + "AccessRestore.java: Secure.putInt(cr,Settings.Secure.ACCESSIBILITY_ENABLED,\n", writes.toString());
    }

    @Test public void theScanFindsOtherWaysToWriteASetting() {
        for (String code : new String[] {
                "import static android.provider.Settings.Secure.putString;", "import static android.provider.Settings.Global.*;",
                "Settings.Global\n    .putInt(cr, \"adb_enabled\", 1);", "cr.insert(Settings.Secure.CONTENT_URI, v);",
                "Uri.parse(\"content://settings/secure\")", "import android.provider.Settings.Secure;"}) {
            assertEquals(code, 1, settingWrites(code).size());
        }
        assertEquals(0, settingWrites("Settings.Secure.getString(cr, \"x\"); prefs.edit().putString(\"x\", v);").size());
    }

    /** Every place in the source that writes a setting, or that would let a write look like something else. */
    private static List<String> settingWrites(String source) {
        Matcher m = Pattern.compile("(Secure|Global|System)\\.put[A-Z]\\w*\\([^,]*,[^,]*,"
                + "|importstaticandroid\\.provider\\.Settings|importandroid\\.provider\\.Settings\\.(Secure|Global|System|\\*)"
                + "|(Secure|Global|System)\\.CONTENT_URI|content://settings").matcher(source.replaceAll("\\s+", ""));
        List<String> found = new ArrayList<>();
        while (m.find()) found.add(m.group());
        return found;
    }
}
