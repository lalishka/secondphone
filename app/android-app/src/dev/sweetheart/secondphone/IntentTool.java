package dev.sweetheart.secondphone;

import android.app.admin.DevicePolicyManager;
import android.content.ActivityNotFoundException;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.SystemClock;

import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * phone_intent: starts one intent that {@link IntentPolicy} accepted, built
 * here from fixed parts. Never Intent.parseUri, a selector, ClipData, caller
 * flags or categories; the activity is one Android lists as taking that very
 * intent in the named package, exported and needing no permission.
 */
final class IntentTool {
    static final Set<String> KEYS = new HashSet<>(Arrays.asList(
            "action", "package", "component", "type", "data", "text", "subject", "recipe",
            "timeout_ms", "return_tree", "settle"));
    /** Owner-only switches, written by the app's own settings screen and nothing else. */
    static final String KEY_UNLOCKS = "intent_unlocks";

    interface ScreenCheck {
        void require() throws BridgeException;
    }

    private IntentTool() {}

    static JSONObject start(Context ctx, JSONObject p, ScreenCheck screen, long waitEnd) throws Exception {
        PhoneAccessibilityService.parseSettle(p, true);
        for (Iterator<String> it = p.keys(); it.hasNext(); ) {
            String k = it.next();
            // Every call carries the caller's id, a script's intent() too.
            if (!KEYS.contains(k) && !RpcDispatcher.PARAM_CALLER_ID.equals(k)) {
                throw BridgeException.notSent("invalid_args", "Unknown argument: " + k);
            }
        }
        IntentPolicy.Request r = new IntentPolicy.Request();
        r.action = str(p, "action");
        r.pkg = str(p, "package");
        r.component = str(p, "component");
        r.type = str(p, "type");
        r.data = str(p, "data");
        r.recipe = str(p, "recipe");
        String text = str(p, "text");
        String subject = str(p, "subject");
        if (text != null) r.extras.put(IntentPolicy.EXTRA_TEXT, text);
        if (subject != null) r.extras.put(IntentPolicy.EXTRA_SUBJECT, subject);
        Set<String> admins = deviceAdmins(ctx);
        Set<String> unlocked = unlocks(ctx);
        r.targetIsDeviceAdmin = r.pkg != null && admins.contains(r.pkg);

        boolean guard = Prefs.sensitiveGuardEnabled(ctx);
        SensitiveApps protectedApps = guard ? Prefs.sensitiveApps(ctx) : SensitiveApps.of("");
        IntentPolicy.Verdict v = IntentPolicy.check(r, unlocked, protectedApps);
        if (!v.ok) {
            if ("blocked_app".equals(v.code)) throw BridgeException.blockedApp(r.pkg);
            throw BridgeException.notSent(v.code, v.message);
        }

        Intent intent = new Intent(r.action);
        if (r.data != null) {
            String data = r.data.trim();
            Uri uri = Uri.parse(data).normalizeScheme();
            // The policy read the scheme from the text; Android must read the same one.
            if (!String.valueOf(IntentPolicy.scheme(data)).equals(uri.getScheme())) {
                throw BridgeException.notSent("invalid_url", "The URL does not parse the same way on the phone.");
            }
            String scheme = uri.getScheme();
            if (("http".equals(scheme) || "https".equals(scheme))
                    && (uri.getHost() == null || uri.getHost().isEmpty())) {
                throw BridgeException.notSent("invalid_url", "The URL has no host.");
            }
            String ownUrl = BridgeState.get().mcpUrl;
            if (IntentPolicy.pointsAtOwnHost(data, uri.getHost(), ownUrl)) {
                throw BridgeException.guarded("protected_ui",
                        "SecondPhone's own pages cannot be opened on the phone by an agent.");
            }
            intent.setData(uri);
            // As open_url: only activities that say a web link may start them.
            if (IntentPolicy.VIEW.equals(r.action)) intent.addCategory(Intent.CATEGORY_BROWSABLE);
        }
        if (r.type != null) intent.setType(r.type.toLowerCase(java.util.Locale.ROOT));
        if (text != null) intent.putExtra(Intent.EXTRA_TEXT, text);
        if (subject != null) intent.putExtra(Intent.EXTRA_SUBJECT, subject);
        intent.setPackage(r.pkg);

        PackageManager pm = ctx.getPackageManager();
        List<String> candidates = new ArrayList<>();
        for (ResolveInfo ri : pm.queryIntentActivities(intent, PackageManager.MATCH_DEFAULT_ONLY)) {
            ActivityInfo ai = ri.activityInfo;
            if (ai == null || !r.pkg.equals(ai.packageName) || !ai.exported || !ai.enabled || ai.permission != null) continue;
            if (!candidates.contains(ai.name)) candidates.add(ai.name);
        }
        IntentPolicy.Verdict chosen = IntentPolicy.choose(
                r.component == null ? null : IntentPolicy.className(r.pkg, r.component), candidates);
        if (!chosen.ok) throw BridgeException.notSent(chosen.code, chosen.message);
        intent.setComponent(new ComponentName(r.pkg, chosen.component));
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        boolean fresh = IntentPolicy.freshTask(r.action);
        if (fresh) intent.addFlags(Intent.FLAG_ACTIVITY_CLEAR_TASK);

        screen.require();
        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        if (ax == null) {
            throw BridgeException.notSent("accessibility_disabled",
                    "phone_intent needs SecondPhone's accessibility service to be on.");
        }
        PhoneAccessibilityService.Snapshot before = ax.snapshot();
        String previous = ax.foregroundPackage();
        long started = SystemClock.uptimeMillis();
        try {
            ctx.startActivity(intent);
        } catch (ActivityNotFoundException e) {
            throw BridgeException.notSent("no_handler", "No activity in this app takes that intent.");
        } catch (RuntimeException e) {
            throw BridgeException.notSent("launch_failed", String.valueOf(e.getMessage()));
        }

        JSONObject out = new JSONObject();
        out.put("outcome", BridgeException.SENT);
        out.put("package", r.pkg);
        out.put("component", chosen.component);
        // A recipe sends only from a share screen known to be new.
        if (fresh) out.put("fresh_task", true);
        boolean launched = ax.waitForForeground(r.pkg, Math.max(0, waitEnd - SystemClock.uptimeMillis()));
        String after = landed(ax, previous, r.pkg, r.recipe, unlocked, protectedApps, admins, started + LAND_WATCH_MS);
        out.put("launched", launched);
        if ("left_target".equals(after)) out.put("left_target", true);
        ax.finishAction(out, before, SystemClock.uptimeMillis(), p);
        // Again once the screen settled: a page or app may hand on a moment later (F-05).
        if ("left_target".equals(landed(ax, previous, r.pkg, r.recipe, unlocked, protectedApps, admins, 0))) {
            out.put("left_target", true);
        }
        return out;
    }

    /**
     * Where the start ended up. If it went on into an app the agent may not
     * start, it goes home and refuses, showing nothing of that app. This is a
     * second line only: Protected apps (the screen guard) is the boundary.
     */
    static String landed(PhoneAccessibilityService ax, String previous, String target, String recipe,
            Set<String> unlocked, SensitiveApps protectedApps, Set<String> admins, long watchUntil) throws BridgeException {
        String now = ax.foregroundPackage();
        // A caller's short timeout must not let the check run before the start shows:
        // until watchUntil (uptime), watch for the screen to leave the app that was in front.
        // Bounded by wall time too: a stopped clock (as in tests) never ends the watch on its own.
        long wallEnd = System.nanoTime() + Math.max(0, watchUntil - SystemClock.uptimeMillis()) * 1_000_000L;
        while ((now == null || now.equals(previous)) && !String.valueOf(previous).equals(target)
                && SystemClock.uptimeMillis() < watchUntil && System.nanoTime() < wallEnd) {
            try {
                Thread.sleep(Math.min(60, Math.max(1, watchUntil - SystemClock.uptimeMillis())));
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            }
            now = ax.foregroundPackage();
        }
        // Still the app that was in front before: the start went nowhere new.
        if (now != null && now.equals(previous)) return null;
        String after = IntentPolicy.afterLaunch(target, now, recipe, unlocked, protectedApps, admins);
        if ("blocked_app".equals(after)) {
            ax.performGlobalAction(android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_HOME);
            throw BridgeException.guarded("blocked_app",
                    "It went on into an app that agents may not open; SecondPhone went home.")
                    .put("outcome_detail", "sent_then_left");
        }
        return after;
    }

    /** How long the after-launch check waits for the start to show. */
    static final long LAND_WATCH_MS = 500;

    static Set<String> unlocks(Context ctx) {
        String saved = ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE).getString(KEY_UNLOCKS, "");
        Set<String> out = new LinkedHashSet<>();
        for (String s : saved.split(",")) {
            if (IntentPolicy.UNLOCKABLE.contains(s.trim())) out.add(s.trim());
        }
        return out;
    }

    static Set<String> deviceAdmins(Context ctx) {
        Set<String> out = new HashSet<>();
        DevicePolicyManager dpm = ctx.getSystemService(DevicePolicyManager.class);
        List<ComponentName> admins = dpm == null ? null : dpm.getActiveAdmins();
        if (admins != null) for (ComponentName c : admins) out.add(c.getPackageName());
        return out;
    }

    private static String str(JSONObject p, String key) throws BridgeException {
        if (!p.has(key) || p.isNull(key)) return null;
        Object v = p.opt(key);
        if (!(v instanceof String)) throw BridgeException.notSent("invalid_args", key + " must be a string.");
        return (String) v;
    }
}
