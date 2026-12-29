package dev.sweetheart.secondphone;

import android.Manifest;
import android.app.ActivityManager;
import android.app.ApplicationExitInfo;
import android.content.ComponentName;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.os.Build;
import android.os.PowerManager;
import android.os.SystemClock;
import android.provider.Settings;
import android.service.notification.NotificationListenerService;
import android.util.Log;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.BooleanSupplier;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Turns SecondPhone's own accessibility service back on when something other
 * than the owner turned it off, and reconnects its notification listener.
 *
 * <p>This is the only code that uses WRITE_SECURE_SETTINGS, which setup grants
 * over the USB cable. That permission covers every secure setting, so what is
 * written here is fixed: {@link #write} takes no key and no value, only
 * whether this app's own service is in the list. Never add a parameter that a
 * caller could fill in.
 *
 * <p>Android does not say who turned a service off. What this class goes by:
 * <ul>
 * <li>while the app runs, the service hears that it is being taken down. An app
 *     that can change the setting (Settings, a maker's device care) in front or
 *     just used means the owner did it there; an accessibility shortcut set for
 *     this service, or the system UI in use, means that cannot be told;
 * <li>a force stop, which also turns the service off, counts as the owner's, and
 *     so does Stop under Active apps, which leaves it in the list, unconnected.
 *     Either one counts also after something else had turned the service off;
 * <li>gone while nothing here saw it go says nothing about who did it, also
 *     after an app update: the owner may have switched off a service that was
 *     not connected.
 * </ul>
 * What cannot be told apart is "unknown" and is not turned back on.
 */
final class AccessRestore {
    private static final String TAG = "SecondPhone";

    static final String OWNER = "owner";
    static final String SYSTEM = "system";
    static final String UNKNOWN = "unknown";

    /** Wall clock of the last time Android connected the service, and who turned it off since. */
    static final String KEY_ON_AT = "accessibility_on_at";
    static final String KEY_OFF_BY = "accessibility_off_by";

    /** An app that can change the setting counts as just used for this long after its last window or click. */
    static final long RECENT_MS = 30_000L;
    private static final int MAX_SEEN = 16;
    private static final long CONNECT_WAIT_MS = 8000L;
    private static final long LISTENER_WAIT_MS = 3000L;

    /** package -> uptime of its last window change or click. Guarded by itself. */
    private static final Map<String, Long> seen = new LinkedHashMap<String, Long>(16, 0.75f, true) {
        @Override
        protected boolean removeEldestEntry(Map.Entry<String, Long> eldest) {
            return size() > MAX_SEEN;
        }
    };

    /** While this class itself takes the service out of the list and puts it back. */
    private static volatile boolean restoring;

    /** This process saw the service go off. Before Android 11 a later one cannot rule out a force stop in between. */
    private static volatile boolean sawItGoOff;

    private static final String LISTENER_OFF_NOTE = "Android lets no app allow notification access for itself, so this tool "
            + "cannot. If the owner wants it on, they can allow it, or you can on their screen: phone_intent with action "
            + "android.settings.ACTION_NOTIFICATION_LISTENER_SETTINGS, then SecondPhone.";

    private AccessRestore() {
    }

    // ---------------------------------------------------------------- what the service reports

    /** Android connected the accessibility service: whatever turned it off before is over. */
    static void connected(Context ctx) {
        prefs(ctx).edit().putLong(KEY_ON_AT, System.currentTimeMillis()).remove(KEY_OFF_BY).commit();
    }

    /** An app opened a window or was tapped. */
    static void used(String pkg) {
        synchronized (seen) {
            seen.put(pkg, SystemClock.uptimeMillis());
        }
    }

    /** Android is taking the service down. Only its removal from the list is somebody turning it off. */
    static void disconnected(Context ctx, String front) {
        if (restoring || listed(ctx) || !prefs(ctx).getString(KEY_OFF_BY, "").isEmpty()) return;
        String by = whoNow(ctx, front);
        sawItGoOff = true;
        // At once: the owner may force stop the app next.
        prefs(ctx).edit().putString(KEY_OFF_BY, by).commit();
        Log.i(TAG, "accessibility turned off by=" + by);
    }

    // ---------------------------------------------------------------- what phone_status says

    /** Whether setup granted WRITE_SECURE_SETTINGS over the cable. */
    static boolean permitted(Context ctx) {
        return ctx.checkSelfPermission(Manifest.permission.WRITE_SECURE_SETTINGS) == PackageManager.PERMISSION_GRANTED;
    }

    /** Who turned the accessibility service off, or empty while Android has it on. */
    static String offBy(Context ctx) {
        if (listed(ctx)) return PhoneAccessibilityService.instance == null && stoppedByOwner(ctx) ? OWNER : "";
        // Never on since this was recorded: turning it on for the first time is the owner's.
        if (prefs(ctx).getLong(KEY_ON_AT, 0L) == 0L) return UNKNOWN;
        String saved = prefs(ctx).getString(KEY_OFF_BY, "");
        if (OWNER.equals(saved)) return OWNER;
        String by = saved;
        if (stoppedByOwner(ctx)) by = OWNER;
        else if (saved.isEmpty() || (Build.VERSION.SDK_INT < 30 && !sawItGoOff)) by = UNKNOWN;
        // Kept: Android forgets why the app ended.
        if (!by.equals(saved)) prefs(ctx).edit().putString(KEY_OFF_BY, by).commit();
        return by;
    }

    // ---------------------------------------------------------------- phone_restore_access

    /** @param deadline uptime by which the call has to be answered */
    static JSONObject restore(Context ctx, long deadline) throws Exception {
        String accessibility = restoreAccessibility(ctx, deadline);
        JSONObject out = new JSONObject();
        out.put("outcome", BridgeException.SENT);
        out.put("accessibility", accessibility);
        reconnectListener(ctx, out, deadline);
        return out;
    }

    /** The code phone_restore_access would be refused with now, or empty. */
    static String blocker(Context ctx) {
        String by = offBy(ctx);
        if (OWNER.equals(by)) return "accessibility_off_by_owner";
        if (UNKNOWN.equals(by)) return "accessibility_off_unknown";
        return permitted(ctx) ? "" : "restore_permission_missing";
    }

    private static synchronized String restoreAccessibility(Context ctx, long deadline) throws Exception {
        if (PhoneAccessibilityService.instance != null) return "on";
        String blocker = blocker(ctx);
        if (!blocker.isEmpty()) throw BridgeException.notSent(blocker, message(blocker));
        boolean wasListed = listed(ctx);
        restoring = true;
        try {
            // In the list but not connected: Android looks again only when the list changes.
            if (wasListed) {
                write(ctx, false);
                SystemClock.sleep(300);
            }
            write(ctx, true);
        } catch (SecurityException e) {
            throw BridgeException.notSent("restore_permission_missing", message("restore_permission_missing"));
        } finally {
            // Never leave the service out of the list because of an error in between.
            if (wasListed && !listed(ctx)) write(ctx, true);
            restoring = false;
        }
        if (!waitFor(() -> PhoneAccessibilityService.instance != null, CONNECT_WAIT_MS, deadline)) {
            throw BridgeException.unknown("restore_unconfirmed",
                    "The accessibility service is switched on again, but Android has not connected it yet.");
        }
        Log.i(TAG, "accessibility restored was_listed=" + wasListed);
        return wasListed ? "reconnected" : "restored";
    }

    static String message(String code) {
        switch (code) {
            case "accessibility_off_by_owner":
                return "The owner turned SecondPhone's accessibility service off or stopped SecondPhone on the phone, so only the owner turns it on again.";
            case "accessibility_off_unknown":
                return "It is not known who turned SecondPhone's accessibility service off, so it stays off until the owner turns it on.";
            default:
                return "SecondPhone may not turn its accessibility service on by itself: setup over the USB cable allows it, once.";
        }
    }

    /**
     * Notification access itself needs MANAGE_NOTIFICATION_LISTENERS, which only
     * the system holds: the app can reconnect a listener the owner allowed, and
     * cannot allow one.
     */
    private static void reconnectListener(Context ctx, JSONObject out, long deadline) throws JSONException {
        if (NotificationBridgeService.instance != null) {
            out.put("notification_access", "on");
            return;
        }
        if (!NotificationBridgeService.isGranted(ctx)) {
            out.put("notification_access", "off");
            out.put("notification_access_note", LISTENER_OFF_NOTE);
            return;
        }
        ComponentName listener = new ComponentName(ctx, NotificationBridgeService.class);
        try {
            if (Build.VERSION.SDK_INT >= 34) {
                NotificationListenerService.requestUnbind(listener);
                SystemClock.sleep(300);
            }
            NotificationListenerService.requestRebind(listener);
        } catch (RuntimeException e) {
            Log.w(TAG, "notification listener rebind: " + e.getClass().getSimpleName());
        }
        boolean back = waitFor(() -> NotificationBridgeService.instance != null, LISTENER_WAIT_MS, deadline);
        out.put("notification_access", back ? "reconnected" : "not_connected");
    }

    /** Waits up to ms, but leaves a second of the call to answer in. */
    private static boolean waitFor(BooleanSupplier ready, long ms, long deadline) {
        long left = Math.min(ms, deadline - 1000L - SystemClock.uptimeMillis());
        while (!ready.getAsBoolean()) {
            if (left <= 0) return false;
            try {
                Thread.sleep(50);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                return false;
            }
            left -= 50;
        }
        return true;
    }

    // ---------------------------------------------------------------- Android's list

    private static ComponentName service(Context ctx) {
        return new ComponentName(ctx, PhoneAccessibilityService.class);
    }

    /** Whether Android's list of enabled accessibility services has this one. */
    static boolean listed(Context ctx) {
        ComponentName own = service(ctx);
        for (String entry : list(ctx).split(":")) {
            if (own.equals(ComponentName.unflattenFromString(entry))) return true;
        }
        return false;
    }

    private static String list(Context ctx) {
        String v = Settings.Secure.getString(ctx.getContentResolver(), Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
        return v == null ? "" : v;
    }

    /** The one place that writes a secure setting. Other services in the list stay as they are. */
    private static void write(Context ctx, boolean on) {
        ComponentName own = service(ctx);
        StringBuilder services = new StringBuilder();
        for (String entry : list(ctx).split(":")) {
            if (entry.isEmpty() || own.equals(ComponentName.unflattenFromString(entry))) continue;
            if (services.length() > 0) services.append(':');
            services.append(entry);
        }
        if (on) {
            if (services.length() > 0) services.append(':');
            services.append(own.flattenToString());
        }
        ContentResolver cr = ctx.getContentResolver();
        Settings.Secure.putString(cr, Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES, services.toString());
        if (on) Settings.Secure.putInt(cr, Settings.Secure.ACCESSIBILITY_ENABLED, 1);
    }

    // ---------------------------------------------------------------- who turned it off

    private static String whoNow(Context ctx, String front) {
        long now = SystemClock.uptimeMillis();
        Map<String, Long> recent;
        synchronized (seen) {
            recent = new LinkedHashMap<>(seen);
        }
        for (Map.Entry<String, Long> e : recent.entrySet()) {
            if (now - e.getValue() <= RECENT_MS && canSwitch(ctx, e.getKey())) return OWNER;
        }
        // Before the screen: a shortcut on the volume keys may work with it off.
        if (onShortcut(ctx)) return UNKNOWN;
        PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
        // Nobody uses a phone whose screen is off.
        if (pm != null && !pm.isInteractive()) return SYSTEM;
        if (canSwitch(ctx, front)) return OWNER;
        // Shortcuts are in the system UI, and Android does not show an app all of their settings.
        Long systemUi = recent.get(IntentPolicy.SYSTEM_UI);
        if (IntentPolicy.SYSTEM_UI.equals(front) || (systemUi != null && now - systemUi <= RECENT_MS)) return UNKNOWN;
        return SYSTEM;
    }

    /** Whether an owner could turn an accessibility service off in this app. */
    private static boolean canSwitch(Context ctx, String pkg) {
        if (pkg == null || pkg.isEmpty() || pkg.equals(ctx.getPackageName())) return false;
        PackageManager pm = ctx.getPackageManager();
        if (pkg.equals(opens(pm, new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)))
                || pkg.equals(opens(pm, new Intent(Settings.ACTION_SETTINGS)))) return true;
        // Home and the system UI hold the permission too, and are in use all the time.
        // Their way to switch a service is a shortcut, which whoNow looks at by itself.
        if (pkg.equals(IntentPolicy.SYSTEM_UI)
                || pkg.equals(opens(pm, new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME)))) return false;
        return pm.checkPermission(Manifest.permission.WRITE_SECURE_SETTINGS, pkg) == PackageManager.PERMISSION_GRANTED;
    }

    private static String opens(PackageManager pm, Intent intent) {
        ResolveInfo r = pm.resolveActivity(intent, PackageManager.MATCH_DEFAULT_ONLY);
        return r == null || r.activityInfo == null ? "" : r.activityInfo.packageName;
    }

    /** Volume keys, the accessibility button, a quick settings tile, a gesture or a key set to switch this service. */
    private static boolean onShortcut(Context ctx) {
        ComponentName own = service(ctx);
        for (String key : new String[] {
                "accessibility_shortcut_target_service", "accessibility_button_targets", "accessibility_qs_targets",
                "accessibility_gesture_targets", "accessibility_key_gesture_targets"}) {
            String targets;
            try {
                targets = Settings.Secure.getString(ctx.getContentResolver(), key);
            } catch (SecurityException e) {
                continue; // Android does not show this one to apps: whoNow goes by the system UI instead.
            }
            if (targets == null) continue;
            for (String t : targets.split(":")) {
                if (own.equals(ComponentName.unflattenFromString(t))) return true;
            }
        }
        return false;
    }

    /** Force stop, or Stop under Active apps, since the service was last connected. Android 8 through 10 do not tell. */
    private static boolean stoppedByOwner(Context ctx) {
        if (Build.VERSION.SDK_INT < 30) return false;
        ActivityManager am = (ActivityManager) ctx.getSystemService(Context.ACTIVITY_SERVICE);
        List<ApplicationExitInfo> exits = am == null ? null
                : am.getHistoricalProcessExitReasons(ctx.getPackageName(), 0, 16);
        if (exits == null) return false;
        long onAt = prefs(ctx).getLong(KEY_ON_AT, 0L);
        for (ApplicationExitInfo e : exits) {
            if (e.getTimestamp() > onAt && isForceStop(e.getReason(), e.getDescription())) return true;
        }
        return false;
    }

    /** Up to Android 13 an update ends the app with the same reason as a force stop; only the description differs. */
    static boolean isForceStop(int reason, String description) {
        if (reason != ApplicationExitInfo.REASON_USER_REQUESTED && reason != ApplicationExitInfo.REASON_USER_STOPPED) {
            return false;
        }
        String d = description == null ? "" : description.toLowerCase(Locale.US);
        return !d.contains("install") && !d.contains("replace") && !d.contains("update");
    }

    private static SharedPreferences prefs(Context ctx) {
        return ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE);
    }
}
