package dev.sweetheart.secondphone;

import android.app.ActivityManager;
import android.app.ApplicationExitInfo;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.ServiceInfo;
import android.content.res.Configuration;
import android.net.ConnectivityManager;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.text.TextUtils;
import android.util.Log;
import java.io.IOException;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Collections;
import java.util.List;
import java.util.Set;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import org.json.JSONObject;

public class BridgeService extends Service {
    private static final String TAG = "SecondPhone";
    public static final String PACKAGE = "dev.sweetheart.secondphone";
    private static final String ACTION_PAUSE = "dev.sweetheart.secondphone.PAUSE";
    public static final String CHANNEL_ID = "droidpod_channel";
    public static final String ALERT_CHANNEL_ID = "droidpod_alerts";
    /** For the notification that is added while paused: makes no sound, but is not folded away with the silent ones. */
    static final String PAUSED_CHANNEL_ID = "droidpod_paused";
    private static final int ALERT_NOTIFICATION_ID = 2;
    private static final int PAIRING_NOTIFICATION_ID = 4;
    private static final int RESUME_NOTIFICATION_ID = 5;
    static final int CONNECTION_NOTIFICATION_ID = 6;
    static final int CONNECTIONS_OFFER_NOTIFICATION_ID = 7;
    /** Not the status notification in another channel: with one of the two channels off, the old state would stay. */
    private static final int PAUSED_NOTIFICATION_ID = 8;
    static final int FILE_NOTIFICATION_ID = 9;
    /** Held while looking at the pause and showing it, so that the later look is also the later notification. */
    private static final Object NOTICES = new Object();
    static final int LOCAL_RPC_PORT = 19787;
    /** tsfunnel's loopback control API (connected clients, revoke, pause). */
    static final int LOCAL_CONTROL_PORT = 19788;

    // What the activity and the accessibility service read about this service
    // lives in BridgeState, as one value that is replaced as a whole.

    /** Tracks the last posted alert key so we don't re-buzz the user for the same condition. */
    private static volatile String lastAlertKey = "";
    private static volatile BridgeService instance;
    /**
     * Shared by this process and the tsfunnel child it launches, and new on
     * every app start. It keys both directions of the loopback link and is
     * never sent over it: see {@link LocalLink}.
     */
    static final String localSecret = randomHex(24);
    static final LocalLink localLink = new LocalLink(localSecret);

    private volatile String controlOwner = "";
    volatile boolean running = false;
    private volatile ServerSocket rpcServer;
    private final ExecutorService rpcPool = Executors.newCachedThreadPool();
    final ScheduledExecutorService monitorScheduler = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "droidpod-monitor");
        t.setDaemon(true);
        return t;
    });
    private BroadcastReceiver powerReceiver;
    /** Launches tsfunnel, reads what it prints and tells it when the network changes. */
    final TsSupervisor supervisor = new TsSupervisor(this);
    /** Runs what tsfunnel asks for over the local RPC link. */
    final RpcDispatcher rpc = new RpcDispatcher(this);

    /** Longest a single RPC may run. tsfunnel's HTTP timeout is this plus 5 seconds. */
    private static final long MAX_BUDGET_MS = 15000;
    /** read_list scrolls a whole list in one call; tsfunnel gives it the same longer budget. */
    private static final long LONG_BUDGET_MS = 45000;

    /** Starts the service if needed. Safe to call repeatedly; a running bridge is left untouched. */
    public static void ensureStarted(Context ctx) {
        Intent svc = new Intent(ctx, BridgeService.class);
        try {
            if (Build.VERSION.SDK_INT >= 26) {
                ctx.startForegroundService(svc);
            } else {
                ctx.startService(svc);
            }
        } catch (RuntimeException e) {
            // Background-start restrictions; the next foreground entry point retries.
            Log.w(TAG, "Could not start BridgeService: " + e);
        }
    }

    /** Change relay endpoint without changing the device identity or pairing state. */
    static boolean setRelayAddress(Context ctx, String address) {
        return setRelayAddress(ctx, address, 0L);
    }

    /** The address is saved at once; the connection moves to it after delayMs. */
    static boolean setRelayAddress(Context ctx, String address, long delayMs) {
        Context app = ctx.getApplicationContext();
        String want = RelayAddress.normalize(address);
        if (want.isEmpty()) return false;
        if (want.equals(Prefs.relayAddress(app))) return true;
        if (!Prefs.saveRelay(app, want)) return false;
        if (delayMs > 0L) new Handler(Looper.getMainLooper()).postDelayed(() -> restartOnRelay(app), delayMs);
        else restartOnRelay(app);
        return true;
    }

    /**
     * The owner takes a relay off the list AIs choose from. tsfunnel gets the list when it starts, so it starts
     * again: until then an AI could still try that relay, and a trial already on it would go on.
     */
    static boolean forgetRelay(Context ctx, String address) {
        Context app = ctx.getApplicationContext();
        if (!Prefs.forgetRelay(app, address)) return false;
        restartOnRelay(app);
        return true;
    }

    private static void restartOnRelay(Context app) {
        BridgeState.update(bs -> {
            bs.funnelReady = false;
            bs.tsOnline = false;
            bs.mcpUrl = "";
            bs.certProvisioning = false;
        });
        BridgeService svc = instance;
        if (svc != null) {
            svc.updateStatus(svc.getString(R.string.relay_connecting));
            svc.supervisor.restartTsProcess();
        } else ensureStarted(app);
    }

    /** Saves pauses one after the other. A storage that hangs holds up this thread and not the owner's screen. */
    private static final ExecutorService pauseSaver = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "droidpod-pause-save");
        t.setDaemon(true);
        return t;
    });
    /** How long a press waits to be saved. Android takes an app for hung after 5 seconds. */
    private static final long PAUSE_SAVE_MS = 4000L;
    /** The save that took longer, if any. While it is not over, nobody waits again. */
    private static volatile Future<?> lateSave;

    /**
     * Changes pause state. The preference is the source of truth: it gates
     * the local RPC at once, is pushed to the running tsfunnel, and is handed
     * to every tsfunnel started later.
     */
    public static void setPaused(Context ctx, boolean paused) {
        switchPause(ctx, paused);
        settlePause(ctx, paused);
    }

    /**
     * What stops or frees the AI: the state in memory and the word to tsfunnel. Nothing here waits for the storage,
     * which can take long on a full or old phone. {@link #settlePause} must follow, outside this class's lock, so a
     * press never waits for an earlier one to be saved.
     */
    private static synchronized void switchPause(Context ctx, boolean paused) {
        Context app = ctx.getApplicationContext();
        Prefs.setPaused(app, paused);
        ControlClient.tellPause(app, paused);
        Log.i(TAG, "paused=" + paused);
    }

    /** Waits for the save, but not for long; one that comes through later takes the warning back. */
    private static void savePause(Context app) {
        Future<?> save = pauseSaver.submit(() -> {
            boolean saved = Prefs.savePause(app);
            if (!warnUnsaved(app, !saved)) return;
            refreshNotification();
            PauseActivity.refreshWarning();
        });
        Future<?> before = lateSave;
        try {
            save.get(before == null || before.isDone() ? PAUSE_SAVE_MS : 0L, TimeUnit.MILLISECONDS);
            return;
        } catch (TimeoutException e) {
            lateSave = save;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (ExecutionException e) {
            Log.w(TAG, "could not save the pause: " + e.getCause().getClass().getSimpleName());
        }
        warnUnsaved(app, true);
    }

    /**
     * Sets or takes back the warning that a restart may end this pause. It is about the latest pause only: a save
     * that came through does not take it back when another pause has begun since and waits for its own.
     *
     * @return whether that changed anything
     */
    private static boolean warnUnsaved(Context app, boolean late) {
        synchronized (NOTICES) {
            boolean before = BridgeState.get().pauseUnsaved;
            boolean now = Prefs.pauseUnsaved() && Prefs.isPaused(app) && (late || before);
            if (now != before) BridgeState.update(bs -> bs.pauseUnsaved = now);
            return now != before;
        }
    }

    /** Saves the pause or its end, then clears up and shows it. */
    private static void settlePause(Context ctx, boolean paused) {
        Context app = ctx.getApplicationContext();
        savePause(app);
        if (paused) {
            PhoneAccessibilityService.releaseScreenHold();
            PhoneAccessibilityService.hideOverlayNow();
            LegacyScreenCapture.release(app);
            PhoneAccessibilityService.clearScreenshotsNow();
            Updater.cancelAgentUpdate(null);
        }
        BridgeService svc = instance;
        if (svc != null) {
            if (paused) svc.controlOwner = "";
            svc.postStatus();
        }
        if (!paused) clearPausedNotice(app);
    }

    /** Takes down what says that SecondPhone is paused, unless it is. An earlier run of the app can have left it. */
    static void clearPausedNotice(Context ctx) {
        synchronized (NOTICES) {
            if (!Prefs.isPaused(ctx)) ctx.getSystemService(NotificationManager.class).cancel(PAUSED_NOTIFICATION_ID);
        }
    }

    /**
     * The owner pressed Pause. Everything stops and it is saved first; the question that follows
     * ({@link PauseActivity}) can only take it back.
     */
    static void pauseByOwner(Context ctx) {
        Object press = new Object();
        try {
            synchronized (BridgeService.class) {
                // Before the pause can be seen: an AI that may resume must not get in between.
                PauseActivity.willAsk(press);
                switchPause(ctx, true);
            }
            settlePause(ctx, true);
        } finally {
            PauseActivity.ask(ctx, press);
        }
    }

    /** Ends the pause with this number; false when that one is over, whether or not another has begun. */
    static boolean endPause(Context ctx, long number) {
        synchronized (BridgeService.class) {
            if (!Prefs.isPaused(ctx) || Prefs.pauseNumber(ctx) != number) return false;
            switchPause(ctx, false);
        }
        settlePause(ctx, false);
        return true;
    }

    /** phone_resume. The owner's switch is read here too: tsfunnel may not have heard that it is off. */
    static void resumeByAi(Context ctx, String name) throws BridgeException {
        synchronized (BridgeService.class) {
            if (!Prefs.remoteResumeEnabled(ctx)) {
                throw BridgeException.guarded("resume_on_phone", "Only the owner resumes this phone. Do not retry.");
            }
            if (PauseActivity.isAsking()) {
                throw BridgeException.guarded("paused",
                        "The owner just pressed Pause and is being asked on the phone whether to stay paused.");
            }
            if (!Prefs.isPaused(ctx)) return;
            switchPause(ctx, false);
        }
        resumed(ctx, name);
    }

    /** Shows the notification with the button that fits now. */
    static void refreshNotification() {
        BridgeService svc = instance;
        if (svc != null) svc.postStatus();
    }

    /** Only a state change posts a notice, even if adb and an MCP client race. */
    static void resume(Context ctx, String name) {
        synchronized (BridgeService.class) {
            if (!Prefs.isPaused(ctx)) return;
            switchPause(ctx, false);
        }
        resumed(ctx, name);
    }

    private static void resumed(Context ctx, String name) {
        settlePause(ctx, false);
        try {
            Notification notice = new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                    .setContentTitle(ctx.getString(R.string.app_name))
                    .setContentText(ctx.getString(R.string.remote_resume, AgentOverlay.sanitizeOwner(ctx, name)))
                    .setSmallIcon(R.drawable.ic_stat_secondphone)
                    .setContentIntent(launchMainIntent(ctx))
                    .setVisibility(Notification.VISIBILITY_PRIVATE)
                    .setAutoCancel(true).build();
            ctx.getSystemService(NotificationManager.class).notify(RESUME_NOTIFICATION_ID, notice);
        } catch (SecurityException e) {
            Log.w(TAG, "Resume notification permission unavailable");
        }
    }

    /** One line on the phone for each connection an AI approved or revoked; the activity log has it too. */
    static void noticeConnection(Context ctx, String text) {
        // A tag for each text: a second change does not hide the first.
        noticeConnection(ctx, ctx.getString(R.string.app_name), Collections.singletonList(text), text);
    }

    /** The first line shows when the notification is folded, all of them when it is open. */
    static void noticeConnection(Context ctx, String title, List<String> lines, String tag) {
        try {
            Notification notice = new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                    .setContentTitle(title)
                    .setContentText(lines.get(0))
                    .setStyle(new Notification.BigTextStyle().bigText(TextUtils.join("\n", lines)))
                    .setSmallIcon(R.drawable.ic_stat_secondphone)
                    .setContentIntent(launchMainIntent(ctx))
                    .setVisibility(Notification.VISIBILITY_PRIVATE)
                    .setAutoCancel(true).build();
            ctx.getSystemService(NotificationManager.class).notify(tag, CONNECTION_NOTIFICATION_ID, notice);
        } catch (SecurityException e) {
            Log.w(TAG, "Connection notification permission unavailable");
        }
    }

    /** Whether a notice from here would show: a file leaves the phone only with one. */
    static boolean canNotice(Context ctx) {
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        NotificationChannel alerts = nm.getNotificationChannel(ALERT_CHANNEL_ID);
        return nm.areNotificationsEnabled() && (alerts == null || alerts.getImportance() != NotificationManager.IMPORTANCE_NONE);
    }

    /** An AI begins to take a file. The lock screen says so without the file's name. False when it cannot show. */
    static boolean noticeFile(Context ctx, String file, String by) {
        if (!canNotice(ctx)) return false;
        String title = ctx.getString(R.string.file_notice_title);
        String body = ctx.getString(R.string.file_notice_body, by, DisplayText.name(file));
        Notification locked = new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                .setContentTitle(title)
                .setContentText(by)
                .setSmallIcon(R.drawable.ic_stat_secondphone).build();
        Notification notice = new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                .setContentTitle(title)
                .setContentText(body)
                .setStyle(new Notification.BigTextStyle().bigText(body))
                .setSmallIcon(R.drawable.ic_stat_secondphone)
                .setContentIntent(launchMainIntent(ctx))
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setPublicVersion(locked)
                .setAutoCancel(true).build();
        try {
            // A tag for each: a second file does not hide the first.
            ctx.getSystemService(NotificationManager.class).notify("file-" + SystemClock.elapsedRealtimeNanos(), FILE_NOTIFICATION_ID, notice);
            return true;
        } catch (RuntimeException e) {
            Log.w(TAG, "File notification: " + e.getClass().getSimpleName());
            return false;
        }
    }

    /**
     * Once, on a phone that updated: AIs can connect other AIs now, if the owner wants. It only opens the app.
     * An AI can read and tap notifications, so a button here would let it turn the switch on by itself.
     */
    static void offerConnections(Context ctx) {
        SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, MODE_PRIVATE);
        if (!Prefs.connectionsOffered(ctx) || sp.getBoolean(Prefs.KEY_CONNECTIONS_OFFER_NOTIFIED, false)) return;
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        // Not allowed yet: Home asks meanwhile, and the next start tries again.
        if (!nm.areNotificationsEnabled()) return;
        String body = ctx.getString(R.string.connections_offer_desc);
        nm.notify(CONNECTIONS_OFFER_NOTIFICATION_ID, new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                .setContentTitle(ctx.getString(R.string.connections_offer_title))
                .setContentText(body)
                .setStyle(new Notification.BigTextStyle().bigText(body))
                .setSmallIcon(R.drawable.ic_stat_secondphone)
                .setContentIntent(launchMainIntent(ctx))
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setAutoCancel(true).build());
        sp.edit().putBoolean(Prefs.KEY_CONNECTIONS_OFFER_NOTIFIED, true).commit();
    }

    /** Clears the background-kill notice after the user acknowledges it in the UI. */
    public static void dismissBackgroundKillNotice(Context ctx) {
        BridgeState.update(bs -> bs.recentBackgroundKillNotice = "");
        refreshAlertNotification(ctx);
    }

    /**
     * Reads Android's current Battery Saver and Data Saver flags. They are
     * reported in phone_status for reference only: a foreground service is
     * exempt from Data Saver, and the battery optimization exemption also keeps
     * Battery Saver's network restriction off SecondPhone (verified on device), so
     * neither one raises an alert. A missing battery exemption has its own.
     */
    public static void refreshPowerAndDataState(Context ctx) {
        if (ctx == null) return;
        try {
            PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
            boolean saving = pm != null && pm.isPowerSaveMode();
            BridgeState.update(bs -> bs.powerSaveMode = saving);
        } catch (Exception ignored) {
        }
        try {
            ConnectivityManager cm = (ConnectivityManager) ctx.getSystemService(Context.CONNECTIVITY_SERVICE);
            boolean restricted = cm != null
                    && cm.getRestrictBackgroundStatus() == ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED;
            BridgeState.update(bs -> bs.backgroundDataRestricted = restricted);
        } catch (Exception ignored) {
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        ControlClient.prepare();
        createChannel();
        Notification notif = buildNotification(CHANNEL_ID, getString(R.string.status_standalone_starting));
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(1, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        } else {
            startForeground(1, notif);
        }
        running = true;
        BridgeState.update(bs -> bs.serviceRunning = true);
        instance = this;
        Prefs.getPairingCode(this);
        Prefs.webhookUrl(this);
        refreshPowerAndDataState(this);
        checkRecentBackgroundKill();
        if (Prefs.isPaused(this)) postStatus();
        supervisor.registerNetworkCallback();
        registerPowerReceivers();
        startLocalRpcServer();
        supervisor.startTsFunnelSupervisor();
        Updater.onServiceStart(this);
        offerConnections(this);
        // Periodically sync the server's state & battery/data restrictions in the
        // background so alerts surface even when the user hasn't opened the app.
        monitorScheduler.scheduleWithFixedDelay(() -> {
            if (!running) return;
            ControlClient.syncControl(getApplicationContext());
            Updater.checkIfDue(getApplicationContext());
            Updater.autoIfDue(getApplicationContext());
        }, 1, 5, TimeUnit.MINUTES);
        refreshAlertNotification(this);
    }

    private void registerPowerReceivers() {
        try {
            powerReceiver = new BroadcastReceiver() {
                @Override
                public void onReceive(Context context, Intent intent) {
                    if (Intent.ACTION_SCREEN_OFF.equals(intent.getAction())) {
                        PhoneAccessibilityService.releaseScreenHold();
                        PhoneAccessibilityService.clearScreenshotsNow();
                        return;
                    }
                    refreshPowerAndDataState(context);
                    refreshAlertNotification(context);
                }
            };
            IntentFilter filter = new IntentFilter();
            filter.addAction(Intent.ACTION_SCREEN_OFF);
            filter.addAction(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED);
            filter.addAction(ConnectivityManager.ACTION_RESTRICT_BACKGROUND_CHANGED);
            if (Build.VERSION.SDK_INT >= 33) {
                registerReceiver(powerReceiver, filter, Context.RECEIVER_NOT_EXPORTED);
            } else {
                registerReceiver(powerReceiver, filter);
            }
        } catch (Exception e) {
            Log.w(TAG, "Could not register power receiver: " + e);
            powerReceiver = null;
        }
    }

    /**
     * Checks Android's process exit history (API 30+) to detect when the OS or
     * OEM battery manager killed SecondPhone in the background.
     */
    private void checkRecentBackgroundKill() {
        if (Build.VERSION.SDK_INT < 30) return;
        try {
            ActivityManager am = (ActivityManager) getSystemService(ACTIVITY_SERVICE);
            if (am == null) return;
            List<ApplicationExitInfo> exits = am.getHistoricalProcessExitReasons(getPackageName(), 0, 5);
            if (exits == null || exits.isEmpty()) return;
            ApplicationExitInfo latest = exits.get(0);
            long ts = latest.getTimestamp();
            SharedPreferences sp = getSharedPreferences(Prefs.PREFS, MODE_PRIVATE);
            long seen = sp.getLong(Prefs.KEY_LAST_EXIT_TS, 0L);
            if (ts <= seen) return;
            sp.edit().putLong(Prefs.KEY_LAST_EXIT_TS, ts).apply();
            // Do not warn before the user has finished initial setup once.
            if (!sp.getBoolean(Prefs.KEY_SETUP_COMPLETED, false)) return;

            int reason = latest.getReason();
            // Android 11 ends the app itself when the owner lets it install its updates.
            String why = latest.getDescription();
            if (why != null && why.startsWith("REQUEST_INSTALL_PACKAGES")) return;
            if (reason == ApplicationExitInfo.REASON_LOW_MEMORY) {
                BridgeState.update(bs -> bs.recentBackgroundKillNotice = BridgeState.BG_KILL_LOW_MEMORY);
            } else if (reason == ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE
                    || reason == ApplicationExitInfo.REASON_FREEZER
                    || reason == ApplicationExitInfo.REASON_OTHER) {
                BridgeState.update(bs -> bs.recentBackgroundKillNotice = BridgeState.BG_KILL_GENERIC);
            }
        } catch (Exception e) {
            Log.w(TAG, "checkRecentBackgroundKill failed: " + e.getClass().getSimpleName());
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        // The notification targets this non-exported service, which pauses on a locked phone too. A stale tap
        // can only pause, never resume: that is another button, with another target (PauseActivity).
        if (intent != null && ACTION_PAUSE.equals(intent.getAction())) {
            if (!Prefs.isPaused(this)) pauseByOwner(this);
            return START_STICKY;
        }
        return START_STICKY;
    }

    /**
     * Keeps the RPC server up for the life of the service. Another app can
     * hold the port, by accident or to pose as this server, so a failed bind
     * is retried until the port is free again; tsfunnel sends nothing to a
     * listener that cannot prove it holds this launch's secret.
     */
    private void startLocalRpcServer() {
        Thread t = new Thread(() -> {
            boolean reported = false;
            while (running) {
                try (ServerSocket server = new ServerSocket(LOCAL_RPC_PORT, 16, InetAddress.getByName("127.0.0.1"))) {
                    rpcServer = server;
                    reported = false;
                    Log.i(TAG, "Local RPC server listening on 127.0.0.1:" + LOCAL_RPC_PORT);
                    while (running) {
                        Socket sock = server.accept();
                        try {
                            rpcPool.execute(() -> handleLocalHttp(sock));
                        } catch (RuntimeException e) {
                            try {
                                sock.close();
                            } catch (IOException ignored) {
                            }
                        }
                    }
                } catch (Exception e) {
                    if (!running) break;
                    if (!reported) {
                        reported = true;
                        Log.e(TAG, "Local RPC server cannot listen on 127.0.0.1:" + LOCAL_RPC_PORT
                                + " (is another app using the port?); retrying", e);
                    }
                    sleepMs(2000);
                }
            }
        }, "droidpod-rpc");
        t.setDaemon(true);
        t.start();
    }

    private void handleLocalHttp(Socket sock) {
        try {
            sock.setSoTimeout(15000);
            localLink.serve(sock, (method, path, body) -> {
                if (!"POST".equals(method) || !"/rpc".equals(path)) {
                    return new LocalLink.Answer(404, "{\"ok\":false,\"error\":\"not_found\"}".getBytes(StandardCharsets.UTF_8));
                }
                JSONObject resp = new JSONObject();
                try {
                    JSONObject req = new JSONObject(new String(body, StandardCharsets.UTF_8));
                    String action = req.optString("action", "");
                    JSONObject params = req.optJSONObject("params");
                    if (params == null) params = new JSONObject();
                    long cap = "read_list".equals(action) ? LONG_BUDGET_MS : MAX_BUDGET_MS;
                    // A step of phone_script does not begin an input after its own time limit, however near that is.
                    long budget = Math.max(params.optBoolean("careful", false) ? 1 : 1000, Math.min(req.optLong("deadline_ms", MAX_BUDGET_MS), cap));
                    String callerName = req.optString("caller_name", "");
                    // Set here on every request, so a client cannot name another one in its arguments.
                    params.put(RpcDispatcher.PARAM_CALLER_ID, req.optString("caller_id", ""));
                    params.put(RpcDispatcher.PARAM_SCREEN_TURN, req.optLong("screen_turn", 0L));
                    long leaseTtlMs = Math.max(0L, req.optLong("lease_ttl_ms", 0L));
                    JSONObject result = rpc.dispatch(action, params, SystemClock.uptimeMillis() + budget, callerName, leaseTtlMs);
                    resp.put("ok", true);
                    resp.put("result", result);
                    // tsfunnel passes it on to the client, next to a result.
                    JSONObject update = Updater.noticeJson(this);
                    if (update != null) resp.put("update_notice", update);
                } catch (Exception e) {
                    resp.put("ok", false);
                    resp.put("error_code", "bad_request");
                    resp.put("error", e.getMessage() != null ? e.getMessage() : e.toString());
                }
                return new LocalLink.Answer(200, resp.toString().getBytes(StandardCharsets.UTF_8));
            });
        } catch (Exception e) {
            // The class name only: the message could quote the request.
            Log.e(TAG, "handleLocalHttp error: " + e.getClass().getSimpleName());
            try {
                sock.close();
            } catch (IOException ignored) {
            }
        }
    }

    /**
     * Applies one of tsfunnel's events: {@link TsEvents} says what it does to
     * the state, and the status and the alert follow from that.
     */
    void handleTsEvent(String event) {
        if ("CLIENT_APPROVED".equals(event)) {
            try {
                Notification notice = new Notification.Builder(this, ALERT_CHANNEL_ID)
                        .setContentTitle(getString(R.string.client_approved_title))
                        .setContentText(getString(R.string.client_approved_body))
                        .setSmallIcon(R.drawable.ic_stat_secondphone)
                        .setContentIntent(launchMainIntent(this))
                        .setVisibility(Notification.VISIBILITY_PRIVATE)
                        .setAutoCancel(true).build();
                getSystemService(NotificationManager.class).notify(PAIRING_NOTIFICATION_ID, notice);
            } catch (SecurityException e) {
                Log.w(TAG, "Client approval notification permission unavailable");
            }
            return;
        }
        long elapsedNow = SystemClock.elapsedRealtime();
        TsEvents.Outcome[] out = new TsEvents.Outcome[1];
        UiStrings strings = AndroidStrings.of(this);
        BridgeState.update(bs -> out[0] = TsEvents.apply(bs, event, elapsedNow, strings));
        if (out[0].status != null) updateStatus(out[0].status);
        if (out[0].refreshAlert) refreshAlertNotification(this);
    }

    private void createChannel() {
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
            if (nm == null) return;
            NotificationChannel ch = new NotificationChannel(
                    CHANNEL_ID, getString(R.string.app_name), NotificationManager.IMPORTANCE_LOW);
            nm.createNotificationChannel(ch);
            NotificationChannel alerts = new NotificationChannel(
                    ALERT_CHANNEL_ID, getString(R.string.channel_alerts_name), NotificationManager.IMPORTANCE_DEFAULT);
            alerts.setDescription(getString(R.string.channel_alerts_desc));
            nm.createNotificationChannel(alerts);
            // Android decides by the importance where a notification goes, whether or not it has a sound.
            NotificationChannel paused = new NotificationChannel(
                    PAUSED_CHANNEL_ID, getString(R.string.channel_paused_name), NotificationManager.IMPORTANCE_DEFAULT);
            paused.setDescription(getString(R.string.channel_paused_desc));
            paused.setSound(null, null);
            paused.enableVibration(false);
            nm.createNotificationChannel(paused);
            Updater.createChannel(this, nm);
        }
    }

    static PendingIntent launchMainIntent(Context ctx) {
        Intent open = new Intent(ctx, MainActivity.class);
        open.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return PendingIntent.getActivity(ctx, 0, open,
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** Opens Home, where Resume is. It ends no pause by itself. */
    private static PendingIntent showResumeIntent(Context ctx) {
        return PendingIntent.getActivity(ctx, 0, new Intent(ctx, MainActivity.class).setAction(MainActivity.ACTION_HOME)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** Only the screen lease reports an owner. A paired client can be idle. */
    static void showControlOwner(String name) {
        BridgeService svc = instance;
        if (svc == null || svc.controlOwner.equals(name) || Prefs.isPaused(svc)) return;
        svc.controlOwner = name;
        svc.postStatus();
    }

    private Notification buildNotification(String channel, String text) {
        boolean paused = Prefs.isPaused(this);
        Notification.Builder b = Build.VERSION.SDK_INT >= 26
                ? new Notification.Builder(this, channel)
                : new Notification.Builder(this);
        if (paused && BridgeState.get().pauseUnsaved) text += "\n" + getString(R.string.pause_not_saved);
        String owner = controlOwner;
        String title = paused || owner.isEmpty() ? getString(R.string.app_name)
                : getString(R.string.overlay_controlling, owner);
        if (PAUSED_CHANNEL_ID.equals(channel)) {
            title = getString(R.string.paused_notice_title);
            // In a group of its own. Android folds the ungrouped notifications of an app into one, which hides Resume.
            b.setGroup(PAUSED_CHANNEL_ID);
        }
        if (!paused) {
            Intent stop = new Intent(this, BridgeService.class).setAction(ACTION_PAUSE);
            PendingIntent pause = PendingIntent.getService(this, 0, stop,
                    PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
            b.addAction(new Notification.Action.Builder(null, getString(R.string.action_pause), pause).build());
        } else {
            b.addAction(new Notification.Action.Builder(null, getString(R.string.action_resume),
                    PauseActivity.resumeIntent(this)).build());
        }
        return b.setContentTitle(title)
                .setOnlyAlertOnce(true)
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setSmallIcon(R.drawable.ic_stat_secondphone)
                .setContentIntent(paused ? showResumeIntent(this) : launchMainIntent(this))
                .setOngoing(true)
                .build();
    }

    /**
     * Posts or clears a heads-up alert notification when a condition can cut
     * off SecondPhone while the app is not open on screen.
     */
    public static void refreshAlertNotification(Context ctx) {
        if (ctx == null) return;
        try {
            NotificationManager nm = (NotificationManager) ctx.getSystemService(Context.NOTIFICATION_SERVICE);
            if (nm == null) return;

            SharedPreferences sp = ctx.getSharedPreferences(Prefs.PREFS, MODE_PRIVATE);
            boolean setupDone = sp.getBoolean(Prefs.KEY_SETUP_COMPLETED, false);
            PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
            boolean batteryOk = pm != null && pm.isIgnoringBatteryOptimizations(ctx.getPackageName());

            Alerts.Alert alert = Alerts.pick(BridgeState.get(), setupDone, batteryOk, AndroidStrings.of(ctx));
            if (alert == null) {
                if (!lastAlertKey.isEmpty()) {
                    lastAlertKey = "";
                    nm.cancel(ALERT_NOTIFICATION_ID);
                }
                return;
            }
            if (alert.key.equals(lastAlertKey)) return;
            lastAlertKey = alert.key;

            Notification.Builder b = Build.VERSION.SDK_INT >= 26
                    ? new Notification.Builder(ctx, ALERT_CHANNEL_ID)
                    : new Notification.Builder(ctx);
            Notification notification = b.setContentTitle(alert.title)
                    .setContentText(alert.body)
                    .setStyle(new Notification.BigTextStyle().bigText(alert.body))
                    .setSmallIcon(R.drawable.ic_stat_secondphone)
                    .setContentIntent(launchMainIntent(ctx))
                    .setAutoCancel(true)
                    .build();
            nm.notify(ALERT_NOTIFICATION_ID, notification);
        } catch (Exception e) {
            Log.w(TAG, "refreshAlertNotification failed: " + e.getClass().getSimpleName());
        }
    }

    void updateStatus(String status) {
        if (status.equals(BridgeState.get().lastStatus)) return;
        BridgeState.update(bs -> bs.lastStatus = status);
        postStatus();
    }

    /**
     * Shows the current status in the ongoing notification, and while paused also the one that stands out. Both can
     * resume, because the owner may have turned off either channel.
     */
    private void postStatus() {
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm != null) {
            String status = BridgeState.get().lastStatus;
            if ("Starting…".equals(status)) status = getString(R.string.status_starting);
            synchronized (NOTICES) {
                if (!Prefs.isPaused(this)) {
                    nm.notify(1, buildNotification(CHANNEL_ID, status));
                } else {
                    nm.notify(1, buildNotification(CHANNEL_ID, getString(R.string.status_paused)));
                    nm.notify(PAUSED_NOTIFICATION_ID, buildNotification(PAUSED_CHANNEL_ID, getString(R.string.paused_notice_text)));
                }
            }
        }
    }

    private static String randomHex(int bytes) {
        byte[] b = new byte[bytes];
        new SecureRandom().nextBytes(b);
        StringBuilder sb = new StringBuilder(bytes * 2);
        for (byte x : b) sb.append(String.format("%02x", x));
        return sb.toString();
    }

    static void sleepMs(long ms) {
        try {
            Thread.sleep(ms);
        } catch (InterruptedException ignored) {
        }
    }

    @Override
    public void onConfigurationChanged(Configuration newConfig) {
        super.onConfigurationChanged(newConfig);
        // Re-post channels, status and alert notifications in the new locale.
        createChannel();
        lastAlertKey = "";
        ControlClient.resetWebhookLocaleCache();
        postStatus();
        refreshAlertNotification(this);
    }

    @Override
    public void onDestroy() {
        Prefs.closePairing(this);
        running = false;
        if (instance == this) instance = null;
        BridgeState.update(bs -> {
            bs.serviceRunning = false;
            bs.clientCount = -1;
            bs.funnelReady = false;
        });
        PhoneAccessibilityService.releaseScreenHold();
        LegacyScreenCapture.release(this);
        PhoneAccessibilityService.clearScreenshotsNow();
        supervisor.unregisterNetworkCallback();
        if (powerReceiver != null) {
            try {
                unregisterReceiver(powerReceiver);
            } catch (Exception ignored) {
            }
            powerReceiver = null;
        }
        monitorScheduler.shutdownNow();
        supervisor.restartTsProcess();
        try {
            if (rpcServer != null) rpcServer.close();
        } catch (Exception ignored) {
        }
        rpcPool.shutdownNow();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
