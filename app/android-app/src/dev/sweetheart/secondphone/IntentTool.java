package dev.sweetheart.secondphone;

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
import java.util.List;
import java.util.Set;

/**
 * phone_intent: starts one intent that {@link IntentPolicy} accepted. Never
 * Intent.parseUri, a selector, ClipData, caller flags or categories; the
 * activity is one Android lists as taking that very intent, exported, and
 * needing no permission SecondPhone lacks.
 */
final class IntentTool {
    static final Set<String> KEYS = new HashSet<>(Arrays.asList(
            "action", "package", "component", "type", "data", "text", "subject", "extras",
            "timeout_ms", "return_tree", "settle"));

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
        JSONObject extras = p.optJSONObject("extras");
        if (p.has("extras") && !p.isNull("extras") && extras == null) {
            throw BridgeException.notSent("invalid_args", "extras must be an object.");
        }
        if (extras != null) {
            for (Iterator<String> it = extras.keys(); it.hasNext(); ) {
                String k = it.next();
                Object v = extras.get(k);
                // JSON numbers come as Integer, Long or Double; a whole Double is a long.
                if (v instanceof Double && ((Double) v) == Math.rint((Double) v)) v = ((Double) v).longValue();
                r.extras.put(k, v);
            }
        }
        String text = str(p, "text");
        String subject = str(p, "subject");
        if (text != null) r.extras.put(IntentPolicy.EXTRA_TEXT, text);
        if (subject != null) r.extras.put(IntentPolicy.EXTRA_SUBJECT, subject);

        SensitiveApps protectedApps = protectedApps(ctx);
        IntentPolicy.Verdict v = IntentPolicy.check(r, protectedApps, Prefs.ownScreenOpen(ctx));
        if (!v.ok) {
            if ("blocked_app".equals(v.code)) throw refused(ctx, r.pkg);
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
        }
        String type = r.type == null ? null : r.type.toLowerCase(java.util.Locale.ROOT);
        if (r.data != null && type != null) {
            intent.setDataAndType(Uri.parse(r.data.trim()).normalizeScheme(), type);
        } else if (r.data != null) {
            intent.setData(Uri.parse(r.data.trim()).normalizeScheme());
        } else if (type != null) {
            intent.setType(type);
        }
        for (java.util.Map.Entry<String, Object> e : r.extras.entrySet()) {
            Object x = e.getValue();
            if (x instanceof String) intent.putExtra(e.getKey(), (String) x);
            else if (x instanceof Boolean) intent.putExtra(e.getKey(), (Boolean) x);
            else if (x instanceof Integer) intent.putExtra(e.getKey(), (Integer) x);
            else intent.putExtra(e.getKey(), (Long) x);
        }
        if (r.pkg != null) intent.setPackage(r.pkg);

        PackageManager pm = ctx.getPackageManager();
        List<String> candidates = new ArrayList<>();
        String preferred = null;
        String missingPermission = null;
        ResolveInfo def = r.pkg == null ? pm.resolveActivity(intent, PackageManager.MATCH_DEFAULT_ONLY) : null;
        for (ResolveInfo ri : pm.queryIntentActivities(intent, PackageManager.MATCH_DEFAULT_ONLY)) {
            ActivityInfo ai = ri.activityInfo;
            if (ai == null || !ai.exported || !ai.enabled) continue;
            if (r.pkg != null && !r.pkg.equals(ai.packageName)) continue;
            // An activity behind a permission starts only when SecondPhone holds it (CALL: CALL_PHONE).
            if (ai.permission != null && ctx.checkSelfPermission(ai.permission) != PackageManager.PERMISSION_GRANTED) {
                missingPermission = ai.permission;
                continue;
            }
            if (r.pkg == null && IntentPolicy.target(ai.packageName, protectedApps, Prefs.ownScreenOpen(ctx)) != null) continue;
            String name = r.pkg != null ? ai.name : ai.packageName + "/" + ai.name;
            if (!candidates.contains(name)) candidates.add(name);
            if (def != null && def.activityInfo != null && ai.packageName.equals(def.activityInfo.packageName)
                    && ai.name.equals(def.activityInfo.name)) preferred = name;
        }
        if (r.pkg == null && preferred != null) {
            candidates.clear();
            candidates.add(preferred);
        }
        if (candidates.isEmpty() && missingPermission != null) {
            throw BridgeException.notSent("permission_needed", "SecondPhone does not hold " + missingPermission
                    + ". Plug the phone in and run secondphone update, or let the owner allow it in Android settings."
                    + " For a call, DIAL fills the number in without it.");
        }
        IntentPolicy.Verdict chosen = IntentPolicy.choose(
                r.component == null ? null : IntentPolicy.className(r.pkg, r.component), candidates);
        if (!chosen.ok) throw BridgeException.notSent(chosen.code, chosen.message);
        String targetPkg = r.pkg;
        String cls = chosen.component;
        if (targetPkg == null) {
            int slash = cls.indexOf('/');
            targetPkg = cls.substring(0, slash);
            cls = cls.substring(slash + 1);
        }
        intent.setPackage(null);
        intent.setComponent(new ComponentName(targetPkg, cls));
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
            PauseGate.check(ctx);
            ctx.startActivity(intent);
        } catch (ActivityNotFoundException e) {
            throw BridgeException.notSent("no_handler", "No activity in this app takes that intent.");
        } catch (RuntimeException e) {
            throw BridgeException.notSent("launch_failed", String.valueOf(e.getMessage()));
        }

        JSONObject out = new JSONObject();
        out.put("outcome", BridgeException.SENT);
        out.put("package", targetPkg);
        out.put("component", cls);
        // A recipe sends only from a share screen known to be new.
        if (fresh) out.put("fresh_task", true);
        boolean launched = ax.waitForForeground(targetPkg, Math.max(0, waitEnd - SystemClock.uptimeMillis()));
        String after = landed(ax, previous, targetPkg, protectedApps, started + LAND_WATCH_MS);
        out.put("launched", launched);
        if ("left_target".equals(after)) out.put("left_target", true);
        ax.finishAction(out, before, SystemClock.uptimeMillis(), p);
        // Again once the screen settled: a page or app may hand on a moment later (F-05).
        if ("left_target".equals(landed(ax, previous, targetPkg, protectedApps, 0))) {
            out.put("left_target", true);
        }
        return out;
    }

    /**
     * Where the start ended up. If it went on into an app the agent may not
     * start, it goes home and refuses, showing nothing of that app. This is a
     * second line only: Protected apps (the screen guard) is the boundary.
     */
    static String landed(PhoneAccessibilityService ax, String previous, String target,
            SensitiveApps protectedApps, long watchUntil) throws BridgeException {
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
        String after = IntentPolicy.afterLaunch(target, now, protectedApps, Prefs.ownScreenOpen(ax));
        if ("blocked_app".equals(after)) {
            // After a pause the screen is the owner's, whatever shows on it.
            boolean home = !PauseGate.stopped(ax);
            if (home) ax.performGlobalAction(android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_HOME);
            throw BridgeException.guarded("blocked_app",
                    (BridgeService.PACKAGE.equals(now) ? BridgeException.ownScreenClosed(ax)
                            : BridgeException.BLOCKED_APP_MESSAGE) + (home ? " (SecondPhone went home.)" : ""))
                    .put("outcome_detail", "sent_then_left");
        }
        return after;
    }

    /** The refusal of an app that no AI may start now: a protected one, or SecondPhone itself. */
    static BridgeException refused(Context ctx, String pkg) {
        return BridgeService.PACKAGE.equals(pkg) ? BridgeException.ownApp(ctx) : BridgeException.blockedApp(pkg);
    }

    /** How long the after-launch check waits for the start to show. */
    static final long LAND_WATCH_MS = 500;

    /** The owner's protected app list, empty while the guard is off. */
    static SensitiveApps protectedApps(Context ctx) {
        return Prefs.sensitiveGuardEnabled(ctx) ? Prefs.sensitiveApps(ctx) : SensitiveApps.of("");
    }

    private static String str(JSONObject p, String key) throws BridgeException {
        if (!p.has(key) || p.isNull(key)) return null;
        Object v = p.opt(key);
        if (!(v instanceof String)) throw BridgeException.notSent("invalid_args", key + " must be a string.");
        return (String) v;
    }
}
