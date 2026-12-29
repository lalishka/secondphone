package dev.sweetheart.secondphone;

import android.app.NotificationManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.net.Uri;
import android.os.SystemClock;
import android.text.TextUtils;
import android.util.Log;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.regex.Pattern;

/**
 * What the user has set, as it is kept in SharedPreferences, and the values
 * among it that must never be read off SecondPhone's own screen.
 */
final class Prefs {
    private static final String TAG = "SecondPhone";

    public static final String PREFS = "droidpod_prefs";
    /** Only a version from before the relay saved one; it is still never handed out (ClipboardActivity). */
    public static final String KEY_AUTHKEY = "ts_authkey";
    public static final String KEY_PAIRING_CODE = "pairing_code";
    /** Persistent pause. A control grant can resume, never change protection or restore a grant. */
    public static final String KEY_PAUSED = "paused";
    /** Goes up by one with each pause. */
    static final String KEY_PAUSE_NUMBER = "pause_number";
    /** Sensitive App Guard, on unless the user turns it off. */
    public static final String KEY_SENSITIVE_GUARD = "sensitive_guard";
    /** The owner's protected apps, as {@link SensitiveApps#of} reads them. */
    static final String KEY_GUARD_APPS = "guard_apps";
    /** On-screen edge glow, status label and agent cursor while an agent controls the phone, on by default. */
    public static final String KEY_SHOW_OVERLAY = "show_overlay";
    private static final String KEY_KEEP_SCREEN_ON = "keep_screen_on";
    /** Set by a version from before the relay; such a phone starts paused (DroidPodApplication). */
    static final String KEY_LEGACY_NETWORK = "legacy_network_enabled";
    static final String KEY_RELAY_ADDR = "relay_addr";
    private static final String KEY_OWNER_RELAYS = "owner_relays";
    private static final int MAX_OWNER_RELAYS = 8;
    /** Where new notifications are pushed. Empty means the webhook is off. */
    public static final String KEY_WEBHOOK_URL = "webhook_url";
    /** Optional HMAC-SHA256 signing secret for webhook bodies. */
    public static final String KEY_WEBHOOK_SECRET = "webhook_secret";
    /** Optional comma-separated package filter; empty pushes every app the guard allows. */
    public static final String KEY_WEBHOOK_PACKAGES = "webhook_packages";
    /** Set by MainActivity once the initial 5-step setup has completed at least once. */
    public static final String KEY_SETUP_COMPLETED = "setup_completed_once";
    static final String KEY_LAST_EXIT_TS = "last_seen_exit_ts";
    /** Whether the app asks GitHub once a day for a newer release, on by default. */
    static final String KEY_UPDATE_CHECKS = "update_checks";
    /** Whether a paired client with control access may start an update, on by default. */
    static final String KEY_AGENT_UPDATES = "agent_updates";
    /** What the last check found: a version newer than the app had then, or empty. */
    static final String KEY_UPDATE_LATEST = "update_latest";
    static final String KEY_UPDATE_CHECKED_AT = "update_checked_at";
    /** The version the user was last notified about, so each is announced once. */
    static final String KEY_UPDATE_NOTIFIED = "update_notified";
    /** The version that handed an update to Android's installer, so the next start can say that it worked. */
    static final String KEY_UPDATE_FROM = "update_from";
    /** off, notify or auto (UpdateRules.MODE_*). Unset: what update_checks said before 0.4.0. */
    static final String KEY_UPDATE_MODE = "update_mode";
    /** The owner's approval of the latest release, as GitHub served it (Approval). */
    static final String KEY_UPDATE_APPROVAL = "update_approval";
    /** The highest approval serial seen, and the SHA-256 of its payload: approvals never go back. */
    static final String KEY_APPROVAL_SERIAL = "update_approval_serial";
    static final String KEY_APPROVAL_PAYLOAD = "update_approval_payload";
    /** When an automatic update first waited for an idle phone, for the 72-hour limit. */
    static final String KEY_UPDATE_WAITING_SINCE = "update_waiting_since";
    /** The approval's notes for the version being installed, shown once it runs. */
    static final String KEY_UPDATE_NOTES = "update_notes";
    /** When this phone last moved to a newer version, and which, for Home. */
    static final String KEY_UPDATE_LAST_AT = "update_last_at";
    /** Whether the hub may start this phone's update (phone_update through the hub). On by default since 0.4.4. */
    static final String KEY_HUB_UPDATES = "hub_updates";
    private static volatile Pattern pairingCodePattern;
    /** The saved webhook URL and signing secret, blanked out of SecondPhone's own screen like the code. */
    private static volatile String[] webhookRedactions = new String[0];

    /** The window belongs to this process. No read, including an RPC, can open it. */
    public static synchronized String getPairingCode(Context ctx) {
        DroidPodApplication app = (DroidPodApplication) ctx.getApplicationContext();
        SharedPreferences sp = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        if (sp.contains(KEY_PAIRING_CODE)) sp.edit().remove(KEY_PAIRING_CODE).apply();
        if (SystemClock.elapsedRealtime() >= app.pairingExpiresAt) app.pairingCode = "";
        return app.pairingCode;
    }

    /** Called only by the owner's Connect a new AI button, and by UsbApprovalProvider for the adb shell. */
    public static synchronized String rotatePairingCode(Context ctx) {
        DroidPodApplication app = (DroidPodApplication) ctx.getApplicationContext();
        String old = getPairingCode(ctx);
        String code;
        do {
            code = newPairingCode();
        } while (code.equals(old));
        rememberForRedaction(code);
        app.pairingCode = code;
        app.pairingExpiresAt = SystemClock.elapsedRealtime() + 10 * 60_000L;
        return code;
    }

    static synchronized void closePairing(Context ctx) {
        DroidPodApplication app = (DroidPodApplication) ctx.getApplicationContext();
        app.pairingCode = "";
        app.pairingExpiresAt = 0;
        // Keep redacting the last value while a stale view or clip may still contain it.
    }

    private static String newPairingCode() {
        return String.format(Locale.US, "%06d", new SecureRandom().nextInt(1_000_000));
    }

    /**
     * Every caller that can put the code on screen gets it from the two
     * methods above, so the pattern is always in place before the code is.
     */
    private static void rememberForRedaction(String code) {
        StringBuilder re = new StringBuilder();
        for (int i = 0; i < code.length(); i++) {
            // Digits may be grouped or spaced out on screen ("123 456").
            if (i > 0) re.append("[\\s\\p{Z}\\p{Pd}._]*");
            re.append(code.charAt(i));
        }
        pairingCodePattern = Pattern.compile(re.toString());
    }

    /**
     * Blanks the pairing code out of text read from SecondPhone's own screen. A
     * remote client that could read the code could pass it on and let someone
     * else pair, so no tool result may ever contain it.
     */
    public static String redactPairingCode(String s) {
        Pattern p = pairingCodePattern;
        if (p == null || s == null || s.isEmpty()) return s;
        return p.matcher(s).replaceAll("[hidden]");
    }

    /**
     * Everything that must not be read off SecondPhone's own screen: the pairing
     * code, and the webhook URL and signing secret. A webhook URL often carries
     * a token of its own, and the secret lets its holder forge deliveries.
     */
    public static String redactOwnSecrets(String s) {
        if (s == null || s.isEmpty()) return s;
        for (String secret : webhookRedactions) {
            if (s.contains(secret)) s = s.replace(secret, "[hidden]");
        }
        return redactPairingCode(s);
    }

    static String relayAddress(Context ctx) {
        String saved = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY_RELAY_ADDR, RelayAddress.DEFAULT);
        String checked = RelayAddress.normalize(saved);
        return checked.isEmpty() ? RelayAddress.DEFAULT : checked;
    }

    /**
     * The relays the owner has set on this phone, newest first, separated by commas: with the public one, all that
     * an AI may choose from (RpcDispatcher.applySetting, tsfunnel's relay_trial.go). Whoever runs a relay can read
     * what passes, so an AI never adds one.
     */
    static String ownerRelays(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY_OWNER_RELAYS, "");
    }

    /** @param address normalized */
    static boolean relayKnown(Context ctx, String address) {
        return RelayAddress.DEFAULT.equals(address) || address.equals(relayAddress(ctx))
                || Arrays.asList(ownerRelays(ctx).split(",")).contains(address);
    }

    /**
     * Saves the relay and keeps the one it was on as a choice: only the owner could have put the phone there, or an
     * AI from this same list.
     */
    static boolean saveRelay(Context ctx, String address) {
        LinkedHashSet<String> known = new LinkedHashSet<>(Arrays.asList(address, relayAddress(ctx)));
        known.addAll(Arrays.asList(ownerRelays(ctx).split(",")));
        known.remove("");
        known.remove(RelayAddress.DEFAULT);
        List<String> keep = new ArrayList<>(known);
        if (keep.size() > MAX_OWNER_RELAYS) keep = keep.subList(0, MAX_OWNER_RELAYS);
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY_RELAY_ADDR, address)
                .putString(KEY_OWNER_RELAYS, TextUtils.join(",", keep)).commit();
    }

    /** Takes a relay off the list. The one in use stays a choice (relayKnown). */
    static boolean forgetRelay(Context ctx, String address) {
        List<String> keep = new ArrayList<>(Arrays.asList(ownerRelays(ctx).split(",")));
        if (address.equals(relayAddress(ctx)) || !keep.remove(address)) return false;
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY_OWNER_RELAYS, TextUtils.join(",", keep)).commit();
    }

    /** Whether everything changed so far is on disk; writes what is not. */
    static boolean flush(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().commit();
    }

    /**
     * The latest pause or its end, from the press until it is on disk; null when the file says the same. Kept apart
     * from the file, because Android holds up the screen's thread for every apply() that is not written yet.
     */
    private static volatile Pause unsavedPause;

    private static final class Pause {
        final boolean on;
        final long number;

        Pause(boolean on, long number) {
            this.on = on;
            this.number = number;
        }
    }

    public static boolean isPaused(Context ctx) {
        Pause now = unsavedPause;
        return now != null ? now.on : ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_PAUSED, false);
    }

    /** The number of the latest pause, over or not. */
    static long pauseNumber(Context ctx) {
        Pause now = unsavedPause;
        return now != null ? now.number : ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getLong(KEY_PAUSE_NUMBER, 0L);
    }

    /** Counts at once for every reader in the app. {@link #savePause} must follow, on a thread that may wait. */
    static synchronized void setPaused(Context ctx, boolean paused) {
        long number = pauseNumber(ctx);
        unsavedPause = new Pause(paused, paused && !isPaused(ctx) ? number + 1 : number);
    }

    /** Whether the latest pause or its end holds only until the app's process ends. */
    static boolean pauseUnsaved() {
        return unsavedPause != null;
    }

    /**
     * Writes the latest pause or its end, also one that comes while an earlier one is being written.
     *
     * @return false when the storage took neither try
     */
    static boolean savePause(Context ctx) {
        for (Pause p; (p = unsavedPause) != null; ) {
            boolean saved = write(ctx, p) || write(ctx, p);
            synchronized (Prefs.class) {
                if (unsavedPause != p) continue;
                if (!saved) return false;
                unsavedPause = null;
            }
        }
        return true;
    }

    private static boolean write(Context ctx, Pause p) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
                .putBoolean(KEY_PAUSED, p.on).putLong(KEY_PAUSE_NUMBER, p.number).commit();
    }

    public static boolean sensitiveGuardEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_SENSITIVE_GUARD, true);
    }

    public static void setSensitiveGuard(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_SENSITIVE_GUARD, enabled).apply();
        Log.i(TAG, "sensitive_guard=" + enabled);
    }

    /**
     * The protected apps: only the owner's saved rules. Read for
     * every check and never kept by a caller for longer than one pass, so a
     * change counts at once and a fresh process cannot check without it.
     */
    static SensitiveApps sensitiveApps(Context ctx) {
        return SensitiveApps.of(ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY_GUARD_APPS, ""));
    }

    /** Saves the list and brings what was worked out from the old one up to date. Only the app's own screen calls this. */
    static void saveSensitiveApps(Context ctx, SensitiveApps list) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY_GUARD_APPS, list.saved).commit();
        NotificationBridgeService.protectedAppsChanged(ctx);
        PhoneAccessibilityService.clearScreenshotsNow();
        // Numbers only: which apps someone protects says a lot about them.
        Log.i(TAG, "guard_apps added=" + list.added().size() + " allowed=" + list.allowed().size());
    }

    public static final String KEY_HUB_WINDOW = "hub_window";
    public static final String KEY_REMOTE_RESUME = "remote_resume";

    /** A directly connected AI may call phone_resume. Off by default: a Pause ends on the phone or over USB. */
    public static boolean remoteResumeEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_REMOTE_RESUME, false);
    }

    public static void setRemoteResume(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_REMOTE_RESUME, enabled).apply();
    }

    /** AIs may use SecondPhone's own screen like any other app's. Set once on a fresh install only. */
    static final String KEY_OWN_SCREEN = "own_screen_ai";

    /**
     * Whether SecondPhone's own screen is open to AIs. What stays closed all the same: the pairing code and the
     * webhook's values (redactOwnSecrets, SecretText), everything while paused, and the two switches that only the
     * owner's hand turns on, this one and Resume by an AI (OwnerTap).
     */
    static boolean ownScreenOpen(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_OWN_SCREEN, false);
    }

    /**
     * After initialization, on only from the app's own screen (MainActivity.askOwnScreen), off also by an AI (AgentSwitches).
     *
     * @return false if it could not be written down; an on is then taken back
     */
    static boolean setOwnScreenOpen(Context ctx, boolean open) {
        SharedPreferences sp = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        boolean saved = sp.edit().putBoolean(KEY_OWN_SCREEN, open).commit();
        if (!saved && open) sp.edit().putBoolean(KEY_OWN_SCREEN, false).commit();
        Log.i(TAG, "own_screen_ai=" + open + " saved=" + saved);
        return saved;
    }

    public static final String KEY_AGENT_CONNECTIONS = "agent_connections";
    /** A phone that updated: Home asks whether to turn it on, until the owner answers. */
    static final String KEY_CONNECTIONS_OFFER = "agent_connections_offer";
    /** The one notification about it was shown. */
    static final String KEY_CONNECTIONS_OFFER_NOTIFIED = "agent_connections_offer_notified";

    /**
     * A connected AI may approve, decline and revoke connections (phone_connections). On for a new install, off on
     * a phone that updated (DroidPodApplication.initializeConnections). After that only the owner on the Home tab
     * and the adb shell (UsbApprovalProvider, by_ai) change it. Unset reads as off.
     */
    static boolean agentConnectionsEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_AGENT_CONNECTIONS, false);
    }

    /**
     * @return false if it could not be written down: off then holds until the app restarts, and on is taken back,
     * so the caller must not call it done
     */
    static boolean setAgentConnections(Context ctx, boolean enabled) {
        SharedPreferences sp = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        boolean before = sp.getBoolean(KEY_AGENT_CONNECTIONS, false);
        boolean saved = sp.edit().putBoolean(KEY_AGENT_CONNECTIONS, enabled).commit();
        // A failed commit still changes what this process reads.
        if (!saved && enabled && !before) sp.edit().putBoolean(KEY_AGENT_CONNECTIONS, false).commit();
        Log.i(TAG, "agent_connections=" + enabled + " saved=" + saved);
        if (saved) closeConnectionsOffer(ctx);
        ControlClient.pollControl(ctx);
        return saved;
    }

    static boolean connectionsOffered(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_CONNECTIONS_OFFER, false);
    }

    /** The owner answered, here, with the switch or over the cable: nobody asks again. */
    static void closeConnectionsOffer(Context ctx) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
                .remove(KEY_CONNECTIONS_OFFER).remove(KEY_CONNECTIONS_OFFER_NOTIFIED).commit();
        ctx.getSystemService(NotificationManager.class).cancel(BridgeService.CONNECTIONS_OFFER_NOTIFICATION_ID);
    }

    /** Hub calls only for an hour after the owner taps SecondPhone. Off by default. */
    public static boolean hubWindowEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_HUB_WINDOW, false);
    }

    public static void setHubWindow(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_HUB_WINDOW, enabled).apply();
    }

    public static boolean showOverlayEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_SHOW_OVERLAY, true);
    }

    public static void setShowOverlay(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_SHOW_OVERLAY, enabled).apply();
        Log.i(TAG, "show_overlay=" + enabled);
        if (!enabled) PhoneAccessibilityService.hideOverlayNow();
    }

    static boolean keepScreenOn(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_KEEP_SCREEN_ON, true);
    }

    static void setKeepScreenOn(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_KEEP_SCREEN_ON, enabled).apply();
        if (!enabled) PhoneAccessibilityService.releaseScreenHold();
    }

    /** Whether the app asks GitHub about new versions at all: any mode but off. */
    static boolean updateChecksEnabled(Context ctx) {
        return !UpdateRules.MODE_OFF.equals(updateMode(ctx));
    }

    /** The switch of 0.3.x: on is notify, off is off. */
    static void setUpdateChecks(Context ctx, boolean enabled) {
        setUpdateMode(ctx, enabled ? UpdateRules.MODE_NOTIFY : UpdateRules.MODE_OFF);
    }

    /** off (a fresh install), notify, or auto (what setup turns on). */
    static String updateMode(Context ctx) {
        SharedPreferences sp = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        String mode = sp.getString(KEY_UPDATE_MODE, null);
        if (mode != null) return UpdateRules.mode(mode);
        return sp.getBoolean(KEY_UPDATE_CHECKS, false) ? UpdateRules.MODE_NOTIFY : UpdateRules.MODE_OFF;
    }

    /** From the app's screen, setup over adb (UpdateProvider) and a client's phone_settings. */
    static boolean setUpdateMode(Context ctx, String mode) {
        String m = UpdateRules.mode(mode);
        boolean saved = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY_UPDATE_MODE, m)
                .putBoolean(KEY_UPDATE_CHECKS, !UpdateRules.MODE_OFF.equals(m)).commit();
        Log.i(TAG, "update_mode=" + m);
        return saved;
    }

    /** On unless the owner turned it off (owner decision 2026-12-22: updates without a cable). */
    static boolean hubUpdatesEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_HUB_UPDATES, true);
    }

    /**
     * On over adb only (UpdateProvider): which phone may be updated through the hub is the owner's call at the cable.
     * An AI can turn it off (AgentSwitches).
     */
    static void setHubUpdates(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_HUB_UPDATES, enabled).commit();
        Log.i(TAG, "hub_updates=" + enabled);
    }

    /** On unless the owner turned it off (owner decision 2026-12-22: updates without a cable). */
    static boolean agentUpdatesEnabled(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_AGENT_UPDATES, true);
    }

    /** On only from the app's own screen, so no client can give itself the right. An AI can turn it off (AgentSwitches). */
    static void setAgentUpdates(Context ctx, boolean enabled) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_AGENT_UPDATES, enabled).commit();
        Log.i(TAG, "agent_updates=" + enabled);
        if (!enabled) Updater.cancelAgentUpdate(null);
    }

    public static String webhookUrl(Context ctx) {
        return webhookPref(ctx, KEY_WEBHOOK_URL);
    }

    public static String webhookSecret(Context ctx) {
        return webhookPref(ctx, KEY_WEBHOOK_SECRET);
    }

    public static String webhookPackages(Context ctx) {
        return webhookPref(ctx, KEY_WEBHOOK_PACKAGES);
    }

    /** Every read refreshes the redaction list, so it is in place before a value can reach the screen. */
    private static String webhookPref(Context ctx, String key) {
        SharedPreferences sp = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        rememberWebhookForRedaction(sp.getString(KEY_WEBHOOK_URL, ""), sp.getString(KEY_WEBHOOK_SECRET, ""));
        return sp.getString(key, "");
    }

    private static void rememberWebhookForRedaction(String url, String secret) {
        List<String> out = new ArrayList<>();
        // Anything shorter would blank ordinary words out of the tree.
        if (url.length() >= 4) out.add(url);
        if (secret.length() >= 4) out.add(secret);
        webhookRedactions = out.toArray(new String[0]);
    }

    /** Whether url is something the webhook can be pointed at. The real checks run in tsfunnel. */
    public static boolean looksLikeWebhookUrl(String url) {
        Uri u = Uri.parse(url);
        String scheme = u.getScheme() == null ? "" : u.getScheme().toLowerCase(Locale.US);
        return ("http".equals(scheme) || "https".equals(scheme)) && u.getHost() != null && !u.getHost().isEmpty();
    }

    public static void saveWebhook(Context ctx, String url, String secret, String packages) {
        StringBuilder filter = new StringBuilder();
        for (String pkg : packages.split("[,\\s]+")) {
            if (pkg.isEmpty()) continue;
            if (filter.length() > 0) filter.append(", ");
            filter.append(pkg);
        }
        rememberWebhookForRedaction(url, secret);
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
                .putString(KEY_WEBHOOK_URL, url)
                .putString(KEY_WEBHOOK_SECRET, secret)
                .putString(KEY_WEBHOOK_PACKAGES, filter.toString())
                .commit();
        BridgeState.update(bs -> {
            bs.webhookLast = "";
            bs.webhookLastOk = true;
        });
        // Never the URL or the secret: logcat is readable over adb.
        Log.i(TAG, "webhook " + (url.isEmpty() ? "off" : "saved") + " signed=" + !secret.isEmpty()
                + " filtered=" + (filter.length() > 0));
    }

    private Prefs() {
    }
}
