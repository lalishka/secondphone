package dev.sweetheart.secondphone;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.content.pm.PackageInstaller;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.os.BatteryManager;
import android.os.Build;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Finds out that a newer release exists and installs it over this app.
 *
 * <p>Two keys: the APK is signed in CI (key 1, which Android checks), and the
 * owner approves each release on their Mac (key 2, {@link Approval}). Every
 * way in, the owner's button, phone_update, the automatic update and setup
 * over adb, needs both: a release without a valid approval is not offered.
 *
 * <p>The owner starts an update on SecondPhone's own screen, or a paired client
 * with control access starts one with phone_update while the owner allows it.
 * Neither can choose what is installed: it is always the latest release of
 * the project, for this package, with a higher version code and the very
 * certificate this app is signed with. {@link #verify} checks that before a
 * byte reaches Android's installer, and Android checks it again. That is what
 * makes it safe to hold REQUEST_INSTALL_PACKAGES: never hand the installer
 * anything that did not come through {@link #install}.
 */
final class Updater {
    private static final String TAG = "SecondPhone";
    static final String CHANNEL_ID = "droidpod_updates";
    private static final int NOTIFICATION_ID = 3;
    private static final long CHECK_EVERY_MS = TimeUnit.HOURS.toMillis(24);
    private static final long RETRY_AFTER_MS = TimeUnit.HOURS.toMillis(1);
    private static final long MAX_JOB_MS = TimeUnit.MINUTES.toMillis(20);
    /** Longest an install may hold back other inputs. Android normally restarts the app well before. */
    private static final long MAX_INSTALL_MS = TimeUnit.MINUTES.toMillis(3);
    private static final long MAX_APK_BYTES = 300L << 20;
    /** Past this, an automatic update no longer waits for a client that only watches the screen. */
    private static final long MAX_WAIT_MS = TimeUnit.HOURS.toMillis(72);
    /** The keys an approval may be signed with. A field, so that tests can sign with their own. */
    private static volatile String[][] approvalKeys = UpdateRules.APPROVAL_KEYS;

    /** GitHub, or what stands in for it in a test. */
    interface Net {
        /** Where the address of the latest release redirects to. */
        String latestRelease() throws IOException;

        /** Opens a file of a release, or returns null when the release does not have it. */
        Download open(String url) throws IOException;
    }

    static final class Download implements AutoCloseable {
        final InputStream in;
        /** In bytes, or -1 when the server does not say. */
        final long length;
        private final Runnable close;

        Download(InputStream in, long length, Runnable close) {
            this.in = in;
            this.length = length;
            this.close = close;
        }

        @Override
        public void close() {
            close.run();
        }
    }

    /** Why an update ended, as one of the codes in {@link UpdateRules}. */
    private static final class Failure extends Exception {
        final String code;

        Failure(String code) {
            super(code);
            this.code = code;
        }
    }

    /** One run from the download to the installer's answer. */
    private static final class Job {
        final Context ctx;
        final String version;
        /** The client that asked for it, or null when the owner did. */
        final String clientId;
        final Approval approval;
        /** Started by the phone itself (automatic updates), not by a person or a client. */
        final boolean auto;
        final boolean ignoreReads;
        volatile boolean cancelled;
        volatile int session = -1;
        volatile Intent confirm;
        volatile long installingSince;
        /** Whether tsfunnel stopped taking screen work for this job. */
        volatile boolean gated;

        Job(Context ctx, String version, String clientId, Approval approval, boolean auto, boolean ignoreReads) {
            this.ctx = ctx;
            this.version = version;
            this.clientId = clientId;
            this.approval = approval;
            this.auto = auto;
            this.ignoreReads = ignoreReads;
        }
    }

    /**
     * A client's call that still waits for GitHub. There is no job yet that
     * taking its access away could stop, so this is what remembers it.
     */
    private static final class Asking {
        final String clientId;
        boolean cancelled;

        Asking(String clientId) {
            this.clientId = clientId;
        }
    }

    private static volatile Net net = new GitHub();
    /** Checks and downloads, one at a time. */
    static final ExecutorService updatePool = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "droidpod-update");
        t.setDaemon(true);
        return t;
    });
    private static final Object LOCK = new Object();
    /** The update in progress, or null. */
    private static volatile Job job;
    /** Guarded by LOCK. Null unless a client's call is asking GitHub. */
    private static Asking asking;
    private static volatile long lastTryElapsed = -1L;

    private Updater() {
    }

    // ---- What is known ------------------------------------------------------

    static String currentVersion(Context ctx) {
        try {
            String v = ctx.getPackageManager().getPackageInfo(ctx.getPackageName(), 0).versionName;
            return v == null ? "" : v;
        } catch (PackageManager.NameNotFoundException e) {
            return "";
        }
    }

    /** Whether this copy is signed like the releases, which is what lets one be installed over it. */
    static boolean isOfficial(Context ctx) {
        return UpdateRules.RELEASE_CERT.equals(ownCert(ctx));
    }

    /** Whether this copy was built for a test: signed with a debug key, not with anyone's own. */
    static boolean isDebugSigned(Context ctx) {
        try {
            PackageInfo own = ctx.getPackageManager()
                    .getPackageInfo(ctx.getPackageName(), signerFlag());
            Signature certBytes = singleSigner(own);
            if (certBytes == null) return false;
            java.security.cert.X509Certificate cert = (java.security.cert.X509Certificate)
                    java.security.cert.CertificateFactory.getInstance("X.509")
                            .generateCertificate(new java.io.ByteArrayInputStream(certBytes.toByteArray()));
            return UpdateRules.isDebugSubject(cert.getSubjectX500Principal().getName());
        } catch (Exception e) {
            return false;
        }
    }

    /** The SHA-256 of the one certificate this copy is signed with, in hex, or "" when there is not exactly one. */
    static String ownCert(Context ctx) {
        try {
            PackageInfo own = ctx.getPackageManager()
                    .getPackageInfo(ctx.getPackageName(), signerFlag());
            Signature signer = singleSigner(own);
            return signer == null ? "" : hex(MessageDigest.getInstance("SHA-256").digest(signer.toByteArray()));
        } catch (Exception e) {
            return "";
        }
    }

    /** Why an update cannot start now, as a code, or "". */
    static String blocker(Context ctx, boolean byAgent) {
        if (!isOfficial(ctx)) return UpdateRules.NOT_OFFICIAL;
        if (byAgent && !Prefs.agentUpdatesEnabled(ctx)) return UpdateRules.AGENTS_OFF;
        if (!ctx.getPackageManager().canRequestPackageInstalls()) return UpdateRules.PERMISSION_MISSING;
        return "";
    }

    /**
     * Whether the app is about to be replaced. Inputs are turned away then, so
     * that none is cut off half way and left with an unknown outcome.
     */
    static boolean installing() {
        Job j = job;
        return j != null && j.installingSince > 0L && j.confirm == null
                && SystemClock.elapsedRealtime() - j.installingSince < MAX_INSTALL_MS;
    }

    /** The update part of phone_status. */
    static JSONObject statusJson(Context ctx) throws JSONException {
        BridgeState st = BridgeState.get();
        JSONObject o = new JSONObject();
        o.put("current", currentVersion(ctx));
        boolean available = !st.updateLatest.isEmpty();
        o.put("available", available);
        if (available) o.put("latest", st.updateLatest);
        o.put("state", st.updatePhase);
        if (UpdateRules.DOWNLOADING.equals(st.updatePhase)) o.put("progress_percent", st.updatePercent);
        if (!st.updateError.isEmpty()) o.put("error_code", st.updateError);
        String blocked = available ? blocker(ctx, true) : "";
        if (!blocked.isEmpty()) o.put("blocked_by", blocked);
        if (st.updateCheckedAt > 0L) o.put("checked_at", st.updateCheckedAt);
        if (!Prefs.updateChecksEnabled(ctx)) o.put("auto_check", false);
        o.put("mode", Prefs.updateMode(ctx));
        long last = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE).getLong(Prefs.KEY_UPDATE_LAST_AT, 0L);
        if (last > 0L) o.put("last_updated_at", last);
        return o;
    }

    /**
     * What tsfunnel tells a client about a new version, or null when there is
     * none, or none that a client may install.
     */
    static JSONObject noticeJson(Context ctx) {
        String latest = BridgeState.get().updateLatest;
        if (latest.isEmpty() || job != null) return null;
        String blocked = blocker(ctx, true);
        if (!blocked.isEmpty() && !UpdateRules.PERMISSION_MISSING.equals(blocked)) return null;
        try {
            return new JSONObject().put("current", currentVersion(ctx)).put("latest", latest).put("blocked_by", blocked);
        } catch (JSONException e) {
            return null;
        }
    }

    // ---- Start of the process ------------------------------------------------

    /** Called when the service starts, so also right after an update. */
    static void onServiceStart(Context context) {
        Context ctx = context.getApplicationContext();
        SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE);
        String current = currentVersion(ctx);
        String latest = sp.getString(Prefs.KEY_UPDATE_LATEST, "");
        boolean newer = UpdateRules.newer(latest, current);
        long checkedAt = sp.getLong(Prefs.KEY_UPDATE_CHECKED_AT, 0L);
        BridgeState.update(bs -> {
            bs.updateLatest = newer ? latest : "";
            bs.updateCheckedAt = checkedAt;
        });
        String from = sp.getString(Prefs.KEY_UPDATE_FROM, "");
        if (!from.isEmpty() && job == null) {
            sp.edit().remove(Prefs.KEY_UPDATE_FROM).apply();
            if (!from.equals(current)) {
                Log.i(TAG, "updated from " + from + " to " + current);
                String notes = sp.getString(Prefs.KEY_UPDATE_NOTES, "");
                sp.edit().putLong(Prefs.KEY_UPDATE_LAST_AT, System.currentTimeMillis())
                        .remove(Prefs.KEY_UPDATE_NOTES).remove(Prefs.KEY_UPDATE_WAITING_SINCE).apply();
                String body = ctx.getString(R.string.update_done_body);
                // The approval carries the notes in English only.
                boolean english = "en".equals(ctx.getResources().getConfiguration().getLocales().get(0).getLanguage());
                String changes = notes.isEmpty() || english ? notes : ctx.getString(R.string.update_done_changes);
                notify(ctx, ctx.getString(R.string.update_done_title, current), changes.isEmpty() ? body : changes + "\n" + body);
            }
        }
        updatePool.execute(() -> {
            if (job != null) return;
            deleteDownloads(ctx);
            abandonSessions(ctx);
        });
    }

    // ---- Checking --------------------------------------------------------------

    /** Once a day, while the owner leaves the checks on. Called every few minutes by the service. */
    static void checkIfDue(Context context) {
        Context ctx = context.getApplicationContext();
        if (!Prefs.updateChecksEnabled(ctx)) return;
        long age = System.currentTimeMillis() - BridgeState.get().updateCheckedAt;
        // A negative age is a clock that was set back.
        if (age >= 0 && age < CHECK_EVERY_MS) return;
        long tried = lastTryElapsed;
        if (tried >= 0 && SystemClock.elapsedRealtime() - tried < RETRY_AFTER_MS) return;
        updatePool.execute(() -> check(ctx));
    }

    /** The owner's "Check now". */
    static void checkNow(Context context) {
        Context ctx = context.getApplicationContext();
        if (BridgeState.get().updateChecking) return;
        BridgeState.update(bs -> bs.updateChecking = true);
        updatePool.execute(() -> check(ctx));
    }

    /** Asks GitHub for the latest release. Returns whether it answered. Runs on {@link #updatePool}. */
    private static boolean check(Context ctx) {
        lastTryElapsed = SystemClock.elapsedRealtime();
        BridgeState.update(bs -> bs.updateChecking = true);
        String version = "";
        try {
            version = UpdateRules.versionOfRelease(net.latestRelease());
        } catch (IOException | RuntimeException e) {
            Log.w(TAG, "update check failed: " + e.getClass().getSimpleName());
        }
        if (version.isEmpty()) {
            BridgeState.update(bs -> {
                bs.updateChecking = false;
                bs.updateCheckFailed = true;
            });
            return false;
        }
        long now = System.currentTimeMillis();
        String latest = "";
        String approvalText = "";
        if (UpdateRules.newer(version, currentVersion(ctx))) {
            byte[] bytes;
            try {
                bytes = fetchApproval(version);
            } catch (IOException | RuntimeException e) {
                Log.w(TAG, "update check failed: approval " + e.getClass().getSimpleName());
                BridgeState.update(bs -> {
                    bs.updateChecking = false;
                    bs.updateCheckFailed = true;
                });
                return false;
            }
            Approval a = approvalOf(ctx, bytes, version, true);
            if (a != null && a.holds(now)) {
                latest = version;
                approvalText = new String(bytes, StandardCharsets.UTF_8);
            } else {
                // Not approved yet, halted or expired: as if there were none.
                Log.i(TAG, "update check: " + version + " has no approval that holds");
            }
        }
        final String found = latest;
        SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE);
        sp.edit().putString(Prefs.KEY_UPDATE_LATEST, found).putString(Prefs.KEY_UPDATE_APPROVAL, approvalText)
                .putLong(Prefs.KEY_UPDATE_CHECKED_AT, now).apply();
        BridgeState.update(bs -> {
            bs.updateChecking = false;
            bs.updateCheckFailed = false;
            bs.updateCheckedAt = now;
            if (!found.equals(bs.updateLatest)) {
                bs.updateLatest = found;
                bs.updateError = "";
            }
        });
        Log.i(TAG, "update check: latest=" + version + " newer and approved=" + !found.isEmpty());
        // In the automatic mode the owner hears of it once it is installed.
        if (!found.isEmpty() && UpdateRules.MODE_NOTIFY.equals(Prefs.updateMode(ctx))
                && !found.equals(sp.getString(Prefs.KEY_UPDATE_NOTIFIED, ""))) {
            sp.edit().putString(Prefs.KEY_UPDATE_NOTIFIED, found).apply();
            notify(ctx, ctx.getString(R.string.update_available_title, found),
                    ctx.getString(R.string.update_available_body));
        }
        return true;
    }

    /** The approval file of a release as GitHub serves it, or null when the release has none. */
    private static byte[] fetchApproval(String version) throws IOException {
        try (Download d = net.open(UpdateRules.downloadUrl(version, UpdateRules.APPROVAL_FILE))) {
            if (d == null) return null;
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            try {
                copy(d.in, out, Approval.MAX_BYTES, null);
            } catch (IOException e) {
                throw e;
            } catch (Exception e) {
                throw new IOException(e.getClass().getSimpleName());
            }
            return out.toByteArray();
        }
    }

    /**
     * The approval in bytes when it is a valid one for version and not older
     * than one already seen, or null. record keeps its serial as the highest
     * seen, so that an older approval (one from before a halt) never counts again.
     */
    static Approval approvalOf(Context ctx, byte[] bytes, String version, boolean record) {
        if (bytes == null) return null;
        Approval a;
        try {
            a = Approval.read(bytes, approvalKeys, Build.SUPPORTED_ABIS);
        } catch (Approval.Invalid e) {
            Log.w(TAG, "approval refused: " + e.getMessage());
            return null;
        }
        if (!a.version.equals(version)) return null;
        SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE);
        synchronized (LOCK) {
            long max = sp.getLong(Prefs.KEY_APPROVAL_SERIAL, 0L);
            if (a.serial < max) return null;
            if (a.serial == max && !a.payloadSha256.equals(sp.getString(Prefs.KEY_APPROVAL_PAYLOAD, ""))) return null;
            if (record && a.serial > max) {
                sp.edit().putLong(Prefs.KEY_APPROVAL_SERIAL, a.serial)
                        .putString(Prefs.KEY_APPROVAL_PAYLOAD, a.payloadSha256).commit();
            }
        }
        return a;
    }

    /** The approval kept by the last check for version, when it still holds; else null. */
    private static Approval keptApproval(Context ctx, String version) {
        String text = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE).getString(Prefs.KEY_UPDATE_APPROVAL, "");
        if (text.isEmpty()) return null;
        Approval a = approvalOf(ctx, text.getBytes(StandardCharsets.UTF_8), version, false);
        return a != null && a.holds(System.currentTimeMillis()) ? a : null;
    }

    // ---- Automatic updates ------------------------------------------------------------

    /**
     * In the automatic mode, starts the approved update once its not_before
     * has passed, SecondPhone is not paused, and the phone is idle: screen off
     * or charging. tsfunnel then waits until no client holds the screen, no
     * script runs and no approval waits ({@link ControlClient#beginUpdate}).
     * After 72 hours of waiting, a client that only watches the screen
     * (phone_wait, screenshots) no longer holds it back.
     */
    static void autoIfDue(Context context) {
        Context ctx = context.getApplicationContext();
        if (!UpdateRules.MODE_AUTO.equals(Prefs.updateMode(ctx)) || job != null) return;
        String latest = BridgeState.get().updateLatest;
        if (latest.isEmpty() || !blocker(ctx, false).isEmpty()) return;
        Approval a = keptApproval(ctx, latest);
        long now = System.currentTimeMillis();
        if (a == null || now < a.notBeforeMs) return;
        SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE);
        long since = sp.getLong(Prefs.KEY_UPDATE_WAITING_SINCE, 0L);
        if (since <= 0L || since > now) {
            since = now;
            sp.edit().putLong(Prefs.KEY_UPDATE_WAITING_SINCE, now).apply();
        }
        if (Prefs.isPaused(ctx) || !idle(ctx)) return;
        try {
            start(ctx, null, true, now - since >= MAX_WAIT_MS);
        } catch (BridgeException e) {
            Log.i(TAG, "automatic update not started: " + e.code);
        }
    }

    /** Screen off, or charging: nobody is likely to be using the phone by hand. */
    static boolean idle(Context ctx) {
        PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
        if (pm != null && !pm.isInteractive()) return true;
        Intent battery = ctx.registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        int plugged = battery == null ? 0 : battery.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0);
        return plugged != 0;
    }

    // ---- Starting ----------------------------------------------------------------

    /** phone_update: looks for a newer release and starts installing it. It takes no argument that says which. */
    static JSONObject fromAgent(Context context, String clientId, long budgetMs) throws Exception {
        Context ctx = context.getApplicationContext();
        Asking me = new Asking(clientId);
        // Comes before the checks below: what is taken away after them finds it here.
        synchronized (LOCK) {
            asking = me;
        }
        try {
            return askAndStart(ctx, me, budgetMs);
        } finally {
            synchronized (LOCK) {
                if (asking == me) asking = null;
            }
        }
    }

    private static JSONObject askAndStart(Context ctx, Asking me, long budgetMs) throws Exception {
        if (Prefs.isPaused(ctx)) throw BridgeException.guarded("paused", "SecondPhone is paused on the phone.");
        String blocked = blocker(ctx, true);
        // Without the permission it can still be said that there is nothing to install.
        if (!blocked.isEmpty() && !UpdateRules.PERMISSION_MISSING.equals(blocked)) throw refusal(blocked);
        if (job != null) {
            // Someone may have closed Android's question; this brings it back.
            showConfirmation();
            throw BridgeException.notSent(UpdateRules.RUNNING, "An update is already in progress.")
                    .put("update", statusJson(ctx));
        }
        boolean answered = false;
        try {
            answered = updatePool.submit(() -> check(ctx)).get(budgetMs, TimeUnit.MILLISECONDS);
        } catch (TimeoutException e) {
            Log.w(TAG, "update check did not finish in time");
        }
        if (!answered) {
            throw BridgeException.notSent(UpdateRules.CHECK_FAILED,
                    "GitHub did not answer, so it is not known whether there is a newer version.");
        }
        String current = currentVersion(ctx);
        String latest = BridgeState.get().updateLatest;
        if (latest.isEmpty()) {
            return new JSONObject().put("outcome", BridgeException.NOT_SENT).put("up_to_date", true).put("current", current);
        }
        start(ctx, me, false, false);
        return new JSONObject().put("outcome", BridgeException.SENT)
                .put("from", current).put("to", latest).put("state", UpdateRules.DOWNLOADING);
    }

    private static BridgeException refusal(String blocked) {
        return BridgeException.notSent(blocked,
                UpdateRules.NOT_OFFICIAL.equals(blocked)
                        ? "This copy of SecondPhone is not signed like the releases, so Android would refuse them as an update."
                : UpdateRules.AGENTS_OFF.equals(blocked)
                        ? "The owner does not let clients update SecondPhone."
                : "Android does not let SecondPhone install apps yet.");
    }

    /** The owner's "Update": starts the update to the version last found. */
    static void start(Context context) throws BridgeException {
        start(context.getApplicationContext(), null, false, false);
    }

    /** by is the client's call that asks for it, or null when the owner does. */
    private static void start(Context ctx, Asking by, boolean auto, boolean ignoreReads) throws BridgeException {
        String clientId = by == null ? null : by.clientId;
        String blocked = blocker(ctx, by != null);
        Job next;
        synchronized (LOCK) {
            // Told before the reason it was taken away, which the client may not know about.
            if (by != null && by.cancelled) {
                throw BridgeException.notSent(UpdateRules.CANCELLED,
                        "The owner paused SecondPhone or took this access away in the meantime.");
            }
            if (!blocked.isEmpty()) throw refusal(blocked);
            String version = BridgeState.get().updateLatest;
            if (job != null || version.isEmpty()) {
                throw BridgeException.notSent(UpdateRules.RUNNING, "An update is already in progress, or there is none.");
            }
            Approval approval = keptApproval(ctx, version);
            if (approval == null) {
                throw BridgeException.notSent(UpdateRules.NOT_APPROVED,
                        "The owner has not approved this release, or halted it.");
            }
            // It may be another release than the one whose time autoIfDue looked at.
            if (auto && System.currentTimeMillis() < approval.notBeforeMs) {
                throw BridgeException.notSent(UpdateRules.NOT_APPROVED, "The time for installing this release by itself has not come.");
            }
            next = new Job(ctx, version, clientId, approval, auto, ignoreReads);
            job = next;
            BridgeState.update(bs -> {
                bs.updatePhase = UpdateRules.DOWNLOADING;
                bs.updatePercent = 0;
                bs.updateError = "";
            });
        }
        Log.i(TAG, "update to " + next.version + " started by "
                + (auto ? "the phone" : clientId == null ? "the owner" : "a client"));
        updatePool.execute(() -> run(next));
    }

    /**
     * Stops an update a client started, unless Android is already installing
     * it: pausing, revoking and switching agent updates off all end what
     * clients have under way. clientId null means any client.
     */
    static void cancelAgentUpdate(String clientId) {
        synchronized (LOCK) {
            if (asking != null && (clientId == null || clientId.equals(asking.clientId))) asking.cancelled = true;
        }
        // Read after that: a job that starts meanwhile is either seen here, or sees it.
        Job j = job;
        if (j == null || j.clientId == null || (clientId != null && !clientId.equals(j.clientId))) return;
        // Not while install() hands the file to Android: it either sees this, or was first.
        synchronized (j) {
            j.cancelled = true;
        }
        if (j.confirm != null) {
            abandon(j.ctx.getPackageManager().getPackageInstaller(), j.session);
            finish(j, UpdateRules.CANCELLED);
        }
    }

    // ---- Download, check, install --------------------------------------------------

    private static void run(Job j) {
        Context ctx = j.ctx;
        PowerManager.WakeLock awake = null;
        String code = UpdateRules.DOWNLOAD_FAILED;
        try {
            PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
            if (pm != null) {
                awake = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "SecondPhone:Update");
                awake.acquire(MAX_JOB_MS);
            }
            // Before a byte is fetched: a busy phone costs nothing and is tried again later.
            code = UpdateRules.BUSY;
            if (!ControlClient.beginUpdate(j.clientId, j.ignoreReads)) throw new Failure(UpdateRules.BUSY);
            j.gated = true;
            if (j.auto) lookAgain(j);
            code = UpdateRules.DOWNLOAD_FAILED;
            File apk = new File(downloadDir(ctx), "droidpod.apk");
            String sha256 = download(j, apk);
            code = UpdateRules.VERIFY_FAILED;
            verify(j, apk);
            code = UpdateRules.INSTALL_FAILED;
            install(j, apk, sha256);
            // The installer's answer arrives in onInstallStatus, unless it replaces this process first.
        } catch (Failure e) {
            finish(j, e.code);
        } catch (Exception e) {
            // The class name only: messages of the network classes quote the address.
            Log.w(TAG, "update failed: " + e.getClass().getSimpleName());
            finish(j, code);
        } finally {
            deleteDownloads(ctx);
            if (awake != null && awake.isHeld()) awake.release();
        }
    }

    /**
     * What the phone installs by itself was found up to a day ago. It has to be the latest release still, and its time
     * must have come; if not, the job ends without an error and what was found now waits for its own time.
     */
    private static void lookAgain(Job j) throws Failure {
        if (!check(j.ctx)) throw new Failure(UpdateRules.CHECK_FAILED);
        Approval now = j.version.equals(BridgeState.get().updateLatest) ? keptApproval(j.ctx, j.version) : null;
        if (now == null || System.currentTimeMillis() < now.notBeforeMs) throw new Failure("");
    }

    /** Fetches the APK into the app's private storage and returns its SHA-256, which matches the release's list. */
    private static String download(Job j, File apk) throws Exception {
        String name = UpdateRules.apkName(j.version, new String[] {j.approval.abi});
        if (name.isEmpty()) throw new Failure(UpdateRules.NO_APK);
        // What the owner approved, not what the release page lists next to the file.
        String want = j.approval.apkSha256;

        deleteDownloads(j.ctx);
        File dir = apk.getParentFile();
        if (!dir.isDirectory() && !dir.mkdirs()) throw new IOException("no download directory");
        String got;
        try (Download d = net.open(UpdateRules.downloadUrl(j.version, name))) {
            if (d == null) throw new Failure(UpdateRules.NO_APK);
            // The file, the installer's copy of it, and the installed app with its unpacked library.
            if (d.length > 0 && dir.getUsableSpace() < 4 * d.length) throw new Failure(UpdateRules.STORAGE_FULL);
            try (FileOutputStream out = new FileOutputStream(apk)) {
                got = copy(d.in, out, MAX_APK_BYTES, total -> {
                    if (j.cancelled) throw new Failure(UpdateRules.CANCELLED);
                    if (d.length > 0) progress((int) Math.min(100, total * 100 / d.length));
                });
            }
        }
        if (!got.equals(want)) throw new Failure(UpdateRules.VERIFY_FAILED);
        return got;
    }

    private static void progress(int percent) {
        if (BridgeState.get().updatePercent != percent) BridgeState.update(bs -> bs.updatePercent = percent);
    }

    /**
     * Refuses a file that is not this app, newer, from the same signer, with
     * the version code the owner approved. The checksum came from the owner's
     * approval (key 2); the certificate proves the build (key 1).
     */
    @SuppressWarnings("deprecation")
    private static void verify(Job j, File apk) throws Exception {
        PackageManager pm = j.ctx.getPackageManager();
        // Android 9 reads the certificates of a file only when the old flag is there too.
        int flags = signerFlag() | PackageManager.GET_SIGNATURES;
        PackageInfo next = pm.getPackageArchiveInfo(apk.getPath(), flags);
        PackageInfo own = pm.getPackageInfo(j.ctx.getPackageName(), signerFlag());
        Signature signer = singleSigner(own);
        String problem = next == null ? "unreadable"
                : !own.packageName.equals(next.packageName) ? "another package"
                : versionCode(next) <= versionCode(own) ? "not a newer version code"
                : !j.version.equals(next.versionName) ? "not the version of the release"
                : versionCode(next) != j.approval.versionCode ? "not the approved version code"
                : signer == null || !signer.equals(singleSigner(next)) ? "another signer"
                : null;
        if (problem != null) {
            Log.w(TAG, "update refused: " + problem);
            throw new Failure(UpdateRules.VERIFY_FAILED);
        }
    }

    @SuppressWarnings("deprecation")
    private static int signerFlag() {
        return Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES;
    }

    /** Exactly one current signer. Never use history or fall back to the old field on Android 9+. */
    @SuppressWarnings("deprecation")
    private static Signature singleSigner(PackageInfo info) {
        Signature[] certs;
        if (Build.VERSION.SDK_INT >= 28) {
            if (info.signingInfo == null) return null;
            certs = info.signingInfo.getApkContentsSigners();
        } else {
            certs = info.signatures;
        }
        return certs != null && certs.length == 1 ? certs[0] : null;
    }

    @SuppressWarnings("deprecation")
    private static long versionCode(PackageInfo info) {
        return Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
    }

    /** Whether the one who started it, or the owner by a pause or a switch, has ended it since. */
    private static boolean calledOff(Job j) {
        Context ctx = j.ctx;
        return j.cancelled || (j.clientId != null && (Prefs.isPaused(ctx) || !Prefs.agentUpdatesEnabled(ctx)))
                || (j.auto && (Prefs.isPaused(ctx) || !UpdateRules.MODE_AUTO.equals(Prefs.updateMode(ctx))));
    }

    private static void install(Job j, File apk, String sha256) throws Exception {
        Context ctx = j.ctx;
        PackageInstaller installer = ctx.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams params =
                new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        params.setAppPackageName(ctx.getPackageName());
        params.setSize(apk.length());
        // An app that updates itself may ask to skip the system's question. Android
        // decides; when it wants an answer, onInstallStatus hears about it.
        if (Build.VERSION.SDK_INT >= 31) {
            params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED);
        }
        // "Downloaded file" would put the app back under Android's restricted settings.
        if (Build.VERSION.SDK_INT >= 33) params.setPackageSource(PackageInstaller.PACKAGE_SOURCE_OTHER);
        int id = installer.createSession(params);
        boolean committed = false;
        try (PackageInstaller.Session session = installer.openSession(id)) {
            String written;
            try (InputStream in = new FileInputStream(apk);
                    OutputStream out = session.openWrite("droidpod.apk", 0, apk.length())) {
                written = copy(in, out, MAX_APK_BYTES, null);
                session.fsync(out);
            }
            if (!written.equals(sha256)) throw new Failure(UpdateRules.VERIFY_FAILED);
            j.session = id;
            if (j.auto) lookAgain(j);
            // Waits for the input that is running, so it can still report what it did.
            RpcDispatcher.betweenInputs(() -> {
                j.installingSince = SystemClock.elapsedRealtime();
                BridgeState.update(bs -> bs.updatePhase = UpdateRules.INSTALLING);
            });
            if (calledOff(j)) throw new Failure(UpdateRules.CANCELLED);
            // The approval is read again: a halt signed since the check stops it here.
            Approval still;
            try {
                still = approvalOf(ctx, fetchApproval(j.version), j.version, true);
            } catch (IOException e) {
                still = null;
            }
            long now = System.currentTimeMillis();
            if (still == null || !still.holds(now) || !still.apkSha256.equals(sha256) || j.auto && now < still.notBeforeMs) {
                throw new Failure(UpdateRules.NOT_APPROVED);
            }
            ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE).edit()
                    .putString(Prefs.KEY_UPDATE_FROM, currentVersion(ctx))
                    .putString(Prefs.KEY_UPDATE_NOTES, String.join("\n", still.notes)).commit();
            Intent result = new Intent(ctx, UpdateReceiver.class).setPackage(ctx.getPackageName());
            // Android fills in the result, which an immutable one would not let it do.
            int mutable = Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0;
            PendingIntent answer = PendingIntent.getBroadcast(ctx, id, result, PendingIntent.FLAG_UPDATE_CURRENT | mutable);
            // The last look before the point of no return. The approval above can have taken its time.
            synchronized (j) {
                if (calledOff(j)) throw new Failure(UpdateRules.CANCELLED);
                session.commit(answer.getIntentSender());
            }
            committed = true;
        } finally {
            if (!committed) abandon(installer, id);
        }
    }

    /** What Android's installer says about the session, through {@link UpdateReceiver}. */
    static void onInstallStatus(Context context, Intent result) {
        Context ctx = context.getApplicationContext();
        int status = result.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        int session = result.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1);
        Log.i(TAG, "update installer status=" + status);
        Job j = job;
        // After a successful update this is the new version, which knows of no job.
        if (j == null || j.session != session) return;
        if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent confirm = result.getParcelableExtra(Intent.EXTRA_INTENT);
            if (confirm == null) {
                finish(j, UpdateRules.INSTALL_FAILED);
                return;
            }
            j.confirm = confirm;
            BridgeState.update(bs -> bs.updatePhase = UpdateRules.CONFIRM);
            // Waiting for a person can take hours: agents get the screen back meanwhile.
            if (j.gated) {
                j.gated = false;
                ControlClient.endUpdate();
            }
            if (j.cancelled) {
                cancelAgentUpdate(j.clientId);
                return;
            }
            // The owner may not be looking at the phone when a client or the phone itself started the update.
            if (j.clientId != null || j.auto) {
                notify(ctx, ctx.getString(R.string.update_confirm_title),
                        ctx.getString(R.string.update_confirm_body));
            }
            showConfirmation();
            return;
        }
        if (status == PackageInstaller.STATUS_SUCCESS) return;
        finish(j, status == PackageInstaller.STATUS_FAILURE_ABORTED ? UpdateRules.DECLINED
                : status == PackageInstaller.STATUS_FAILURE_STORAGE ? UpdateRules.STORAGE_FULL
                : UpdateRules.INSTALL_FAILED);
    }

    /** Opens the system's question again, for an owner who left it. */
    static void showConfirmation() {
        Job j = job;
        Intent confirm = j == null ? null : j.confirm;
        if (confirm == null) return;
        try {
            j.ctx.startActivity(new Intent(confirm).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } catch (RuntimeException e) {
            Log.w(TAG, "could not open the install confirmation: " + e.getClass().getSimpleName());
        }
    }

    /** Ends a job that did not replace the app. */
    private static void finish(Job j, String code) {
        synchronized (LOCK) {
            if (job != j) return;
            job = null;
            BridgeState.update(bs -> {
                bs.updatePhase = UpdateRules.IDLE;
                bs.updatePercent = 0;
                bs.updateError = code;
            });
        }
        if (j.gated) ControlClient.endUpdate();
        j.ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE).edit()
                .remove(Prefs.KEY_UPDATE_FROM).remove(Prefs.KEY_UPDATE_NOTES).apply();
        NotificationManager nm = (NotificationManager) j.ctx.getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm != null) nm.cancel(NOTIFICATION_ID);
        Log.w(TAG, "update to " + j.version + " ended: " + (code.isEmpty() ? "no longer due" : code));
    }

    private static void abandon(PackageInstaller installer, int session) {
        try {
            installer.abandonSession(session);
        } catch (RuntimeException ignored) {
            // Already gone.
        }
    }

    /** Sessions of an earlier process: nobody is waiting for them any more. */
    private static void abandonSessions(Context ctx) {
        try {
            PackageInstaller installer = ctx.getPackageManager().getPackageInstaller();
            for (PackageInstaller.SessionInfo s : installer.getMySessions()) abandon(installer, s.getSessionId());
        } catch (RuntimeException e) {
            Log.w(TAG, "could not clear old install sessions: " + e.getClass().getSimpleName());
        }
    }

    // ---- Files and network ------------------------------------------------------------

    /** Inside the app's private storage, where no other app can read or replace a file. */
    private static File downloadDir(Context ctx) {
        return new File(ctx.getNoBackupFilesDir(), "update");
    }

    private static void deleteDownloads(Context ctx) {
        File[] files = downloadDir(ctx).listFiles();
        if (files == null) return;
        for (File f : files) {
            if (!f.delete()) Log.w(TAG, "could not delete a downloaded update");
        }
    }

    private interface Progress {
        void at(long total) throws Failure;
    }

    /** Copies everything, up to limit bytes, and returns its SHA-256. */
    private static String copy(InputStream in, OutputStream out, long limit, Progress progress) throws Exception {
        MessageDigest sha = MessageDigest.getInstance("SHA-256");
        byte[] buf = new byte[64 << 10];
        long total = 0;
        int n;
        while ((n = in.read(buf)) > 0) {
            total += n;
            if (total > limit) throw new IOException("too large");
            sha.update(buf, 0, n);
            out.write(buf, 0, n);
            if (progress != null) progress.at(total);
        }
        out.flush();
        return hex(sha.digest());
    }

    private static String hex(byte[] bytes) {
        StringBuilder sb = new StringBuilder(bytes.length * 2);
        for (byte b : bytes) sb.append(String.format("%02x", b));
        return sb.toString();
    }

    private static final class GitHub implements Net {
        @Override
        public String latestRelease() throws IOException {
            HttpURLConnection c = connect(UpdateRules.LATEST, 8_000);
            try {
                c.setInstanceFollowRedirects(false);
                c.setRequestMethod("HEAD");
                int status = c.getResponseCode();
                if (status / 100 != 3) throw new IOException("status " + status);
                return c.getHeaderField("Location");
            } finally {
                c.disconnect();
            }
        }

        @Override
        public Download open(String url) throws IOException {
            // Follows GitHub's redirect to its file host. Java never follows one from https to http.
            HttpURLConnection c = connect(url, 30_000);
            boolean opened = false;
            try {
                int status = c.getResponseCode();
                if (status == HttpURLConnection.HTTP_NOT_FOUND) return null;
                if (status != HttpURLConnection.HTTP_OK) throw new IOException("status " + status);
                Download d = new Download(c.getInputStream(), c.getContentLengthLong(), c::disconnect);
                opened = true;
                return d;
            } finally {
                if (!opened) c.disconnect();
            }
        }

        private static HttpURLConnection connect(String url, int readTimeoutMs) throws IOException {
            HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
            c.setConnectTimeout(8_000);
            c.setReadTimeout(readTimeoutMs);
            c.setUseCaches(false);
            // The default one names the phone's model and Android version.
            c.setRequestProperty("User-Agent", "SecondPhone");
            return c;
        }
    }

    // ---- Notifications --------------------------------------------------------------------

    /** Tapping it opens the app. It never installs anything: an agent can tap a notification too. */
    private static void notify(Context ctx, String title, String body) {
        try {
            NotificationManager nm = (NotificationManager) ctx.getSystemService(Context.NOTIFICATION_SERVICE);
            if (nm == null) return;
            createChannel(ctx, nm);
            nm.notify(NOTIFICATION_ID, new Notification.Builder(ctx, CHANNEL_ID)
                    .setContentTitle(title)
                    .setContentText(body)
                    .setStyle(new Notification.BigTextStyle().bigText(body))
                    .setSmallIcon(R.drawable.ic_stat_secondphone)
                    .setContentIntent(BridgeService.launchMainIntent(ctx))
                    .setAutoCancel(true)
                    .build());
        } catch (RuntimeException e) {
            Log.w(TAG, "update notification failed: " + e.getClass().getSimpleName());
        }
    }

    static void createChannel(Context ctx, NotificationManager nm) {
        NotificationChannel ch = new NotificationChannel(CHANNEL_ID,
                ctx.getString(R.string.channel_updates_name), NotificationManager.IMPORTANCE_LOW);
        ch.setDescription(ctx.getString(R.string.channel_updates_desc));
        nm.createNotificationChannel(ch);
    }
}
