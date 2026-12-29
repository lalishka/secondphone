package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageInstaller;
import android.content.pm.Signature;
import android.content.pm.SigningInfo;
import android.os.Build;
import java.io.File;
import java.io.InputStream;
import java.nio.file.Files;
import java.nio.file.StandardOpenOption;
import java.security.cert.CertificateFactory;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import org.json.JSONObject;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.shadow.api.Shadow;
import org.robolectric.shadows.ShadowPackageManager;
import org.robolectric.shadows.ShadowSigningInfo;
import org.robolectric.util.ReflectionHelpers;

/**
 * What SecondPhone installs over itself, and what it refuses: the app's own
 * certificate is the real one of the releases, GitHub is {@link FakeReleases},
 * and a package is handed to Android's installer when a session is left.
 */
@RunWith(RobolectricTestRunner.class)
public class UpdaterTest {
    private static final String NEW = "99.0.0";
    private static final byte[] APK = new byte[200_000];

    private FakeReleases github;
    private ShadowPackageManager packages;
    private PackageInfo own;
    private Context ctx;

    @Before
    public void installedFromARelease() throws Exception {
        TestApp.reset();
        ctx = TestApp.app();
        github = new FakeReleases();
        ReflectionHelpers.setStaticField(Updater.class, "net", github);
        ReflectionHelpers.setStaticField(Updater.class, "approvalKeys", FakeReleases.KEYS);
        packages = shadowOf(ctx.getPackageManager());
        own = packages.getInternalMutablePackageInfo(ctx.getPackageName());
        sign(own, releaseCert());
        // Tests of agent-initiated updates explicitly model owner opt-in.
        Prefs.setAgentUpdates(ctx, true);
        packages.setCanRequestPackageInstalls(true);
        ReflectionHelpers.setStaticField(android.os.Build.class, "SUPPORTED_ABIS", new String[] {"arm64-v8a"});
        downloadedApkIs(candidate());
        github.versionCode = own.versionCode + 1;
        // Notify: the mode in which the app tells the owner of a new version.
        Prefs.setUpdateMode(ctx, UpdateRules.MODE_NOTIFY);
        github.publish(NEW, APK);
    }

    // ---- Finding out ------------------------------------------------------------

    @Test
    public void theAppSaysOnceThatThereIsANewVersion() {
        check();
        assertEquals(NEW, BridgeState.get().updateLatest);
        assertEquals("SecondPhone " + NEW + " is available", notification());
        assertTrue(BridgeState.get().updateCheckedAt > 0L);

        notifications().cancelAll();
        check();
        assertNull("the same version is not announced twice", notification());
        github.publish("99.0.1", APK);
        check();
        assertEquals("SecondPhone 99.0.1 is available", notification());
        assertEquals("only the latest release and its approval are asked for", 1,
                github.asked.stream().filter(u -> !u.endsWith(UpdateRules.APPROVAL_FILE)).distinct().count());
    }

    @Test
    public void nothingIsAnnouncedWithoutANewerVersion() {
        for (String version : new String[] {Updater.currentVersion(ctx), "0.0.1"}) {
            github.location = UpdateRules.RELEASES + "/tag/v" + version;
            check();
            assertEquals("", BridgeState.get().updateLatest);
            assertFalse(BridgeState.get().updateCheckFailed);
        }
        assertNull(notification());
    }

    @Test
    public void aFailedCheckIsNotAnAnswer() {
        check();
        for (String location : new String[] {null, UpdateRules.RELEASES, "https://evil.example/tag/v100.0.0"}) {
            github.location = location;
            check();
            assertTrue(BridgeState.get().updateCheckFailed);
            assertEquals("what was known stays", NEW, BridgeState.get().updateLatest);
        }
    }

    // ---- Installing -------------------------------------------------------------

    @Test
    @Config(sdk = {26, 27, 28, 35})
    public void theOwnerInstallsTheNewVersion() throws Exception {
        check();
        Updater.start(ctx);
        TestApp.settle();
        assertHandedOver();
        assertEquals("the file is gone once the installer has its copy", 0, downloads().length);
        assertEquals(Updater.currentVersion(ctx), TestApp.prefs().getString(Prefs.KEY_UPDATE_FROM, ""));
        try {
            Updater.start(ctx);
            throw new AssertionError("two updates at once");
        } catch (BridgeException e) {
            assertEquals(UpdateRules.RUNNING, e.code);
        }
    }

    @Test
    @Config(sdk = {26, 27, 28, 35})
    public void whatIsNotANewerDroidPodFromTheSameSignerIsRefused() throws Exception {
        PackageInfo p = candidate();
        sign(p, new Signature(new byte[] {1, 2, 3}));
        refuses("another signer", p);
        p = candidate();
        sign(p, releaseCert(), new Signature(new byte[] {1, 2, 3}));
        refuses("one signer more", p);
        p = candidate();
        sign(p, releaseCert(), releaseCert());
        refuses("duplicate signers", p);
        p = candidate();
        sign(p);
        refuses("no certificates", p);
        p = candidate();
        if (Build.VERSION.SDK_INT >= 28) {
            p.signingInfo = null;
            p.signatures = new Signature[] {releaseCert()}; // never fall back on Android 9+
        } else {
            p.signatures = null;
        }
        refuses("no signer", p);
        p = candidate();
        p.packageName = "com.example.other";
        refuses("another app", p);
        p = candidate();
        p.versionCode = own.versionCode;
        refuses("the same version code", p);
        p = candidate();
        p.versionCode = own.versionCode - 1;
        refuses("a lower version code", p);
        p = candidate();
        p.versionName = "98.0.0";
        refuses("another version than the release says", p);
        refuses("no app at all", null);
    }

    @Test
    public void aDamagedOrExchangedFileIsRefused() throws Exception {
        String apk = UpdateRules.downloadUrl(NEW, "secondphone-v" + NEW + ".apk");
        github.files.put(apk, new byte[200_000 + 1]);
        assertEquals("not what the checksum says", UpdateRules.VERIFY_FAILED, updateFails());

        github.publish(NEW, APK);
        github.afterwards = () -> {
            try {
                Files.write(downloads()[0].toPath(), new byte[] {7}, StandardOpenOption.APPEND);
            } catch (Exception e) {
                throw new RuntimeException(e);
            }
        };
        assertEquals("changed between the check and the installer", UpdateRules.VERIFY_FAILED, updateFails());
    }

    // ---- Key 2: the owner's approval ------------------------------------------------

    @Test
    public void aReleaseTheOwnerHasNotApprovedIsNotOffered() throws Exception {
        github.files.remove(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE));
        check();
        assertEquals("no approval yet", "", BridgeState.get().updateLatest);
        assertFalse(BridgeState.get().updateCheckFailed);
        assertNull(notification());
        assertEquals(UpdateRules.RUNNING, refusal());
        assertEquals("nor to a client", "not_sent", call().optString("outcome"));
        assertEquals(0, sessions().size());

        // Signed by a key the app does not pin, or edited after signing.
        java.security.KeyPair stranger = FakeReleases.keyPair();
        String payload = github.payload(NEW, FakeReleases.sha256(APK), false, 0L, 5000);
        github.files.put(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE), FakeReleases.approval(stranger, "t1", payload));
        check();
        assertEquals("another key", "", BridgeState.get().updateLatest);
        String edited = new String(FakeReleases.approval(FakeReleases.OWNER, "t1", payload)).replace("\"payload\":\"", "\"payload\":\"ew");
        github.files.put(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE), edited.getBytes());
        check();
        assertEquals("an edited one", "", BridgeState.get().updateLatest);
    }

    @Test
    @Config(sdk = {26, 27, 28, 35})
    public void anApprovalForAnotherFileOrVersionCodeIsRefused() throws Exception {
        github.approve(NEW, FakeReleases.sha256(new byte[] {1}), false, 0L);
        assertEquals("the approved checksum is another file's", UpdateRules.VERIFY_FAILED, updateFails());
        github.versionCode += 1;
        github.approve(NEW, FakeReleases.sha256(APK), false, 0L);
        assertEquals("another version code than approved", UpdateRules.VERIFY_FAILED, updateFails());
    }

    @Test
    public void aHaltStopsAnUpdateUpToTheLastMoment() throws Exception {
        github.approve(NEW, FakeReleases.sha256(APK), true, 0L);
        check();
        assertEquals("halted: not offered", "", BridgeState.get().updateLatest);

        github.approve(NEW, FakeReleases.sha256(APK), false, 0L);
        check();
        assertEquals(NEW, BridgeState.get().updateLatest);
        // Signed after the check, seen just before the installer gets the file.
        github.afterwards = () -> github.approve(NEW, FakeReleases.sha256(APK), true, 0L);
        Updater.start(ctx);
        TestApp.settle();
        assertEquals(UpdateRules.NOT_APPROVED, BridgeState.get().updateError);
        assertEquals(0, sessions().size());
    }

    @Test
    public void anOlderApprovalNeverCountsAgain() throws Exception {
        byte[] before = github.files.get(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE));
        github.approve(NEW, FakeReleases.sha256(APK), true, 0L);
        check();
        // Someone puts the approval from before the halt back.
        github.files.put(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE), before);
        check();
        assertEquals("", BridgeState.get().updateLatest);
        // The same serial with another content is refused too.
        String same = github.payload(NEW, FakeReleases.sha256(APK), false, 0L, github.serial);
        github.files.put(UpdateRules.downloadUrl(NEW, UpdateRules.APPROVAL_FILE), FakeReleases.approval(FakeReleases.OWNER, "t1", same));
        check();
        assertEquals("", BridgeState.get().updateLatest);
    }

    // ---- Automatic updates -------------------------------------------------------------

    @Test
    public void theAutomaticModeInstallsWhenThePhoneIsIdle() throws Exception {
        Prefs.setUpdateMode(ctx, UpdateRules.MODE_AUTO);
        check();
        assertNull("no notice before: the owner hears of it once it is installed", notification());
        screenOn(true);
        auto();
        assertEquals("in use and not charging: waits", 0, sessions().size());
        BridgeService.setPaused(ctx, true);
        screenOn(false);
        auto();
        assertEquals("paused: waits", 0, sessions().size());
        BridgeService.setPaused(ctx, false);
        auto();
        assertHandedOver();
    }

    @Test
    public void theAutomaticModeWaitsADayAfterTheApproval() throws Exception {
        Prefs.setUpdateMode(ctx, UpdateRules.MODE_AUTO);
        github.approve(NEW, FakeReleases.sha256(APK), false, System.currentTimeMillis() / 1000 + 86_400);
        check();
        assertEquals("offered", NEW, BridgeState.get().updateLatest);
        screenOn(false);
        auto();
        assertEquals("not before not_before", 0, sessions().size());
        Updater.start(ctx);
        TestApp.settle();
        assertEquals("the owner's button does not wait", 1, sessions().size());
    }

    /** Between the daily check and the moment the phone is idle a newer release, or a later time, may have come. */
    @Test
    public void theAutomaticModeLooksAgainBeforeItInstalls() throws Exception {
        String later = "99.0.1", sha = FakeReleases.sha256(APK);
        long tomorrow = System.currentTimeMillis() / 1000 + 86_400;
        Runnable newer = () -> {
            github.publish(later, APK);
            github.approve(later, sha, false, tomorrow);
        };
        Runnable postponed = () -> github.approve(NEW, sha, false, tomorrow);
        Runnable withdrawn = () -> github.location = UpdateRules.RELEASES + "/tag/v" + Updater.currentVersion(ctx);
        Runnable offline = () -> github.location = null;
        Runnable[] changes = {newer, postponed, withdrawn, offline};
        Prefs.setUpdateMode(ctx, UpdateRules.MODE_AUTO);
        screenOn(false);
        for (boolean whileItDownloads : new boolean[] {false, true}) {
            for (int i = 0; i < changes.length; i++) {
                String which = i + (whileItDownloads ? " while it downloads" : " before it starts");
                github.publish(NEW, APK);
                check();
                assertEquals(which, NEW, BridgeState.get().updateLatest);
                github.asked.clear();
                if (whileItDownloads) github.afterwards = changes[i];
                else changes[i].run();
                auto();
                github.afterwards = () -> { };
                assertEquals(which, 0, sessions().size());
                assertEquals(which, UpdateRules.IDLE, BridgeState.get().updatePhase);
                assertEquals(which, i == 3 ? UpdateRules.CHECK_FAILED : "", BridgeState.get().updateError);
                assertEquals(which, whileItDownloads, github.asked.stream().anyMatch(u -> u.endsWith(".apk")));
                github.asked.clear();
                if (i < 3) auto();
                assertFalse(which + ": not fetched again", github.asked.stream().anyMatch(u -> u.endsWith(".apk")));
                assertEquals(which, i == 0 ? later : i == 2 ? "" : NEW, BridgeState.get().updateLatest);
            }
        }
        github.publish(NEW, APK);
        check();
        auto();
        assertHandedOver();
    }

    /** The version may change between the look at its time and the start. */
    @Test
    public void theAutomaticModeKeepsToTheTimeOfWhatItInstalls() throws Exception {
        Prefs.setUpdateMode(ctx, UpdateRules.MODE_AUTO);
        github.approve(NEW, FakeReleases.sha256(APK), false, System.currentTimeMillis() / 1000 + 86_400);
        check();
        github.asked.clear();
        try {
            ReflectionHelpers.callStaticMethod(Updater.class, "start", ReflectionHelpers.ClassParameter.from(Context.class, ctx),
                    ReflectionHelpers.ClassParameter.from(Class.forName("dev.sweetheart.secondphone.Updater$Asking"), null),
                    ReflectionHelpers.ClassParameter.from(boolean.class, true),
                    ReflectionHelpers.ClassParameter.from(boolean.class, false));
        } catch (RuntimeException refused) {
            assertTrue(String.valueOf(refused.getCause()), refused.getCause() instanceof BridgeException);
        }
        TestApp.settle();
        assertEquals(0, sessions().size());
        assertTrue(github.asked.isEmpty());
    }

    /** The owner's button and an AI that may update take what was found, as before. */
    @Test
    public void onlyTheAutomaticModeWaitsForTheTime() throws Exception {
        check();
        github.afterwards = () -> github.approve(NEW, FakeReleases.sha256(APK), false, System.currentTimeMillis() / 1000 + 86_400);
        Updater.start(ctx);
        TestApp.settle();
        assertHandedOver();
    }

    @Test
    public void onlyTheAutomaticModeInstallsByItself() throws Exception {
        for (String mode : new String[] {UpdateRules.MODE_NOTIFY, UpdateRules.MODE_OFF}) {
            Prefs.setUpdateMode(ctx, mode);
            check();
            screenOn(false);
            auto();
            assertEquals(mode, 0, sessions().size());
        }
    }

    @Test
    public void aBusyPhoneIsNotUpdated() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/update", 200, "{\"ok\":false,\"reason\":\"screen\"}");
            check();
            github.asked.clear();
            Updater.start(ctx);
            TestApp.settle();
            assertEquals(UpdateRules.BUSY, BridgeState.get().updateError);
            assertFalse("nothing fetched for a busy phone", github.asked.stream().anyMatch(u -> u.endsWith(".apk")));
            tsfunnel.answer("/control/update", 200, "{\"ok\":true}");
            Updater.start(ctx);
            TestApp.settle();
            assertHandedOver();
        }
    }

    @Test
    public void aFreshInstallHasUpdatesOffAndOldSwitchesCarryOver() {
        TestApp.prefs().edit().clear().commit();
        assertEquals(UpdateRules.MODE_OFF, Prefs.updateMode(ctx));
        TestApp.prefs().edit().putBoolean(Prefs.KEY_UPDATE_CHECKS, true).commit();
        assertEquals("0.3.x on is notify", UpdateRules.MODE_NOTIFY, Prefs.updateMode(ctx));
    }

    @Test
    @Config(sdk = {26, 27, 28, 35})
    public void aCopyWithAnotherSignatureIsNeverUpdated() {
        sign(own, new Signature(new byte[] {1, 2, 3}));
        check();
        github.asked.clear();
        assertEquals(UpdateRules.NOT_OFFICIAL, refusal());
        assertTrue(github.asked.isEmpty());
        assertNull("agents hear of nothing they cannot do", Updater.noticeJson(ctx));
        sign(own, releaseCert(), releaseCert());
        assertFalse(Updater.isOfficial(ctx));
        sign(own);
        assertFalse(Updater.isOfficial(ctx));
    }

    @Test
    public void androidHasToAllowItFirst() {
        check();
        packages.setCanRequestPackageInstalls(false);
        assertEquals(UpdateRules.PERMISSION_MISSING, refusal());
        assertEquals(UpdateRules.PERMISSION_MISSING, Updater.noticeJson(ctx).optString("blocked_by"));
    }

    // ---- Android's question, and its answer -------------------------------------

    @Test
    public void theOwnerConfirmsWhereAndroidAsks() throws Exception {
        check();
        Updater.start(ctx);
        TestApp.settle();
        androidAsks();
        assertEquals(UpdateRules.CONFIRM, BridgeState.get().updatePhase);
        assertEquals("the question opens", "confirm.install", openedScreen());
        Updater.showConfirmation();
        assertEquals("and can be brought back", "confirm.install", openedScreen());

        answer(PackageInstaller.STATUS_FAILURE_ABORTED);
        assertEquals(UpdateRules.DECLINED, BridgeState.get().updateError);
        assertEquals(UpdateRules.IDLE, BridgeState.get().updatePhase);
        assertEquals("", TestApp.prefs().getString(Prefs.KEY_UPDATE_FROM, ""));
        Updater.start(ctx);
        TestApp.settle();
        assertEquals("it can be tried again", UpdateRules.INSTALLING, BridgeState.get().updatePhase);
        answer(PackageInstaller.STATUS_FAILURE_INCOMPATIBLE);
        assertEquals(UpdateRules.INSTALL_FAILED, BridgeState.get().updateError);
    }

    // ---- Agents -------------------------------------------------------------------

    @Test
    public void anAgentInstallsTheNewVersion() throws Exception {
        JSONObject sent = call();
        assertEquals("sent", sent.optString("outcome"));
        assertEquals(NEW, sent.optString("to"));
        assertEquals(Updater.currentVersion(ctx), sent.optString("from"));
        TestApp.settle();
        assertHandedOver();
        JSONObject again = call();
        assertEquals("not_sent", again.optString("outcome"));
        assertEquals(UpdateRules.RUNNING, again.optString("error_code"));
        assertNull("nothing more to announce", Updater.noticeJson(ctx));
    }

    @Test
    public void anAgentCannotSayWhatIsInstalled() throws Exception {
        for (String args : new String[] {"{\"url\":\"https://evil.example/x.apk\"}", "{\"version\":\"1.0.0\"}"}) {
            JSONObject res = new Bridge(new Transcript()).dispatch("update", args);
            assertEquals("invalid_args", res.optString("error_code"));
        }
        assertTrue(github.asked.isEmpty());
    }

    @Test
    public void theOwnerDecidesWhetherAgentsMayUpdate() throws Exception {
        check();
        assertNotNull(Updater.noticeJson(ctx));
        Prefs.setAgentUpdates(ctx, false);
        github.asked.clear();
        assertEquals(UpdateRules.AGENTS_OFF, call().optString("error_code"));
        assertTrue(github.asked.isEmpty());
        assertNull(Updater.noticeJson(ctx));
        Updater.start(ctx);
        TestApp.settle();
        assertEquals("the owner still can", UpdateRules.INSTALLING, BridgeState.get().updatePhase);
    }

    @Test
    public void pausingOrTheSwitchStopsAnAgentsUpdate() throws Exception {
        stopsAtEveryStage("pause", () -> BridgeService.setPaused(ctx, true));
        stopsAtEveryStage("pause and resume at once", () -> {
            BridgeService.setPaused(ctx, true);
            BridgeService.setPaused(ctx, false);
        });
        stopsAtEveryStage("switch", () -> Prefs.setAgentUpdates(ctx, false));
    }

    @Test
    public void revokingStopsAnAgentsUpdate() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/update", 200, "{\"ok\":true}");
            Object[][] answers = {
                {200, "{\"ok\":true}"},
                // Revoked, but not written to disk.
                {500, "{\"ok\":false,\"error\":\"persist_failed\"}"},
                {404, "{\"ok\":false,\"error\":\"client_not_found\"}"},
            };
            for (Object[] a : answers) {
                tsfunnel.answer("/control/revoke", (Integer) a[0], (String) a[1]);
                tsfunnel.answer("/control/revoke_all", (Integer) a[0], (String) a[1]);
                stopsAtEveryStage("revoke, " + a[0], () -> quietly(() -> ControlClient.revokeClient(TestApp.app(), "client-1")));
                stopsAtEveryStage("revoke all, " + a[0], () -> quietly(() -> ControlClient.revokeAll(TestApp.app())));
            }
        }
    }

    private void stopsAtEveryStage(String how, Runnable takesAccessAway) throws Exception {
        // While GitHub is asked for the latest release, so before there is an update to stop.
        github.asked.clear();
        github.whileAsked = takesAccessAway;
        assertEquals(how, UpdateRules.CANCELLED, call().optString("error_code"));
        TestApp.settle();
        assertEquals(how, UpdateRules.IDLE, BridgeState.get().updatePhase);
        assertEquals(how + ": no APK was fetched", 0, github.asked.stream().filter(u -> u.endsWith(".apk")).count());
        giveAccessBack();

        github.midway = takesAccessAway;
        wasCancelled(how + " during the download");

        github.afterwards = takesAccessAway;
        wasCancelled(how + " after the last byte");

        call();
        TestApp.settle();
        androidAsks();
        assertEquals("Confirm the SecondPhone update", notification());
        takesAccessAway.run();
        assertEquals(how, UpdateRules.CANCELLED, BridgeState.get().updateError);
        assertEquals(how, 0, sessions().size());
        assertNull(notification());
        giveAccessBack();
    }

    private void wasCancelled(String how) throws Exception {
        call();
        TestApp.settle();
        assertEquals(how, UpdateRules.CANCELLED, BridgeState.get().updateError);
        assertEquals(how, 0, sessions().size());
        giveAccessBack();
    }

    private void giveAccessBack() {
        github.whileAsked = () -> { };
        github.midway = () -> { };
        github.afterwards = () -> { };
        BridgeService.setPaused(ctx, false);
        Prefs.setAgentUpdates(ctx, true);
    }

    private static void quietly(java.util.concurrent.Callable<?> c) {
        try {
            c.call();
        } catch (Exception e) {
            // The owner sees an error; the client is cut off all the same.
        }
    }

    /** With the switch off, a client cannot even bring the owner's question to the front. */
    @Test
    public void withTheSwitchOffAnAgentCannotReopenTheOwnersQuestion() throws Exception {
        Prefs.setAgentUpdates(ctx, false);
        check();
        Updater.start(ctx);
        TestApp.settle();
        androidAsks();
        while (shadowOf(TestApp.app()).getNextStartedActivity() != null) { }
        assertEquals(UpdateRules.AGENTS_OFF, call().optString("error_code"));
        assertNull(shadowOf(TestApp.app()).getNextStartedActivity());
        assertEquals("the owner's update is still there", UpdateRules.CONFIRM, BridgeState.get().updatePhase);
    }

    @Test
    public void noInputIsCutOffByTheRestart() throws Exception {
        check();
        Bridge bridge = new Bridge(new Transcript());
        CountDownLatch inputRuns = new CountDownLatch(1);
        CountDownLatch inputEnds = new CountDownLatch(1);
        Thread input = new Thread(() -> RpcDispatcher.betweenInputs(() -> {
            inputRuns.countDown();
            await(inputEnds);
        }));
        input.start();
        await(inputRuns);
        Updater.start(ctx);
        waitFor(() -> !sessions().isEmpty());
        assertEquals("the install waits for the input", UpdateRules.DOWNLOADING, BridgeState.get().updatePhase);
        assertFalse(Updater.installing());
        inputEnds.countDown();
        TestApp.settle();
        JSONObject late = bridge.dispatch("open_app", "{\"app\":\"com.example\"}");
        assertEquals("not_sent", late.optString("outcome"));
        assertEquals(UpdateRules.RUNNING, late.optString("error_code"));
        assertNotNull("reading goes on", bridge.dispatch("status", "{}").optJSONObject("update"));

        // While Android asks, an agent has to be able to answer it.
        androidAsks();
        assertFalse(UpdateRules.RUNNING.equals(
                bridge.dispatch("open_app", "{\"app\":\"com.example\"}").optString("error_code")));
    }

    // ---- Afterwards ------------------------------------------------------------------

    @Test
    public void theNewVersionSaysThatItWorkedAndCleansUp() throws Exception {
        TestApp.prefs().edit().putString(Prefs.KEY_UPDATE_FROM, "0.0.1")
                .putString(Prefs.KEY_UPDATE_LATEST, Updater.currentVersion(ctx)).commit();
        File dir = new File(ctx.getNoBackupFilesDir(), "update");
        assertTrue(dir.mkdirs());
        Files.write(new File(dir, "droidpod.apk").toPath(), APK);
        ctx.getPackageManager().getPackageInstaller()
                .createSession(new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL));
        start();
        assertEquals("SecondPhone is now " + Updater.currentVersion(ctx), notification());
        assertEquals("", BridgeState.get().updateLatest);
        assertEquals(0, downloads().length);
        assertEquals(0, sessions().size());
        notifications().cancelAll();
        start();
        assertNull("said once", notification());
    }

    // ---- Helpers -----------------------------------------------------------------------

    private void check() {
        Updater.checkNow(ctx);
        TestApp.settle();
    }

    private void auto() {
        Updater.autoIfDue(ctx);
        TestApp.settle();
    }

    private void screenOn(boolean on) {
        shadowOf((android.os.PowerManager) ctx.getSystemService(Context.POWER_SERVICE)).setIsInteractive(on);
    }

    private void start() {
        Updater.onServiceStart(ctx);
        TestApp.settle();
    }

    /** phone_update, as client-1. */
    private JSONObject call() throws Exception {
        return new Bridge(new Transcript()).dispatch("update",
                new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "client-1").toString());
    }

    private String refusal() {
        try {
            Updater.start(ctx);
            throw new AssertionError("the update started");
        } catch (BridgeException e) {
            return e.code;
        }
    }

    /** Starts the owner's update, which must not reach the installer, and says why it ended. */
    private String updateFails() throws Exception {
        check();
        Updater.start(ctx);
        TestApp.settle();
        assertEquals("a session was left behind", 0, sessions().size());
        assertEquals("a file was left behind", 0, downloads().length);
        assertEquals(UpdateRules.IDLE, BridgeState.get().updatePhase);
        return BridgeState.get().updateError;
    }

    private void refuses(String what, PackageInfo apk) throws Exception {
        downloadedApkIs(apk);
        assertEquals(what, UpdateRules.VERIFY_FAILED, updateFails());
    }

    private void assertHandedOver() {
        assertEquals(UpdateRules.INSTALLING, BridgeState.get().updatePhase);
        assertEquals("", BridgeState.get().updateError);
        assertEquals(1, sessions().size());
        assertEquals(ctx.getPackageName(), sessions().get(0).getAppPackageName());
    }

    private void androidAsks() {
        Updater.onInstallStatus(ctx, new Intent()
                .putExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_PENDING_USER_ACTION)
                .putExtra(PackageInstaller.EXTRA_SESSION_ID, session())
                .putExtra(Intent.EXTRA_INTENT, new Intent("confirm.install")));
    }

    private void answer(int status) {
        Updater.onInstallStatus(ctx, new Intent().putExtra(PackageInstaller.EXTRA_STATUS, status)
                .putExtra(PackageInstaller.EXTRA_SESSION_ID, session()));
    }

    private String openedScreen() {
        Intent i = shadowOf(TestApp.app()).getNextStartedActivity();
        return i == null ? null : i.getAction();
    }

    private List<PackageInstaller.SessionInfo> sessions() {
        return ctx.getPackageManager().getPackageInstaller().getMySessions();
    }

    private int session() {
        return sessions().get(sessions().size() - 1).getSessionId();
    }

    private File[] downloads() {
        File[] files = new File(ctx.getNoBackupFilesDir(), "update").listFiles();
        return files == null ? new File[0] : files;
    }

    private NotificationManager notifications() {
        return (NotificationManager) ctx.getSystemService(Context.NOTIFICATION_SERVICE);
    }

    private String notification() {
        Notification n = shadowOf(notifications()).getNotification(3);
        return n == null ? null : String.valueOf(n.extras.getCharSequence(Notification.EXTRA_TITLE));
    }

    /** A package as Android reads it from a genuine file of the next release. */
    private PackageInfo candidate() {
        PackageInfo p = new PackageInfo();
        p.packageName = own.packageName;
        p.versionName = NEW;
        p.versionCode = own.versionCode + 1;
        sign(p, releaseCert());
        return p;
    }

    private void downloadedApkIs(PackageInfo p) {
        packages.setPackageArchiveInfo(
                new File(new File(ctx.getNoBackupFilesDir(), "update"), "droidpod.apk").getPath(), p);
    }

    private static void sign(PackageInfo info, Signature... signers) {
        if (Build.VERSION.SDK_INT >= 28) info.signingInfo = signedWith(signers);
        else info.signatures = signers;
    }

    static SigningInfo signedWith(Signature... signers) {
        SigningInfo info = Shadow.newInstanceOf(SigningInfo.class);
        ((ShadowSigningInfo) Shadow.extract(info)).setSignatures(signers);
        return info;
    }

    /** The public certificate of the published releases. */
    static Signature releaseCert() {
        try (InputStream in = UpdaterTest.class.getResourceAsStream("/release-cert.pem")) {
            return new Signature(CertificateFactory.getInstance("X.509").generateCertificate(in).getEncoded());
        } catch (Exception e) {
            throw new RuntimeException(e);
        }
    }

    private static void await(CountDownLatch latch) {
        try {
            assertTrue(latch.await(20, TimeUnit.SECONDS));
        } catch (InterruptedException e) {
            throw new RuntimeException(e);
        }
    }

    private interface Condition {
        boolean holds();
    }

    private static void waitFor(Condition c) throws InterruptedException {
        for (int i = 0; i < 2000 && !c.holds(); i++) Thread.sleep(10);
        assertTrue(c.holds());
    }

    /** The last thing before Android gets the file is a look at the approval, which can take a while. */
    @Test public void aPauseDuringTheLastLookKeepsAnAisUpdateFromAndroid() throws Exception {
        for (boolean cancel : new boolean[] {false, true}) {
            ReflectionHelpers.setStaticField(Updater.class, "net", new Updater.Net() {
                @Override public String latestRelease() throws java.io.IOException { return github.latestRelease(); }
                @Override public Updater.Download open(String url) {
                    if (url.endsWith(UpdateRules.APPROVAL_FILE) && Updater.installing()) {
                        BridgeService.setPaused(ctx, true);
                        if (cancel) BridgeService.setPaused(ctx, false);
                    }
                    return github.open(url);
                }
            });
            assertEquals("sent", call().optString("outcome"));
            TestApp.settle();
            assertEquals(0, sessions().size());
            BridgeService.setPaused(ctx, false);
        }
    }
}
