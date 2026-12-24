package dev.sweetheart.secondphone;

import java.util.Arrays;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * What phone_intent, open_app and open_url may start (owner decision
 * 2026-12-22: block only the protected app list). Plain Java, so every rule
 * is tested on a plain JVM.
 *
 * <p>Refused: SecondPhone itself, apps on the owner's protected app list, and
 * URLs of the schemes that read local files or run code (javascript:, file:,
 * content:, intent:, android-app:, data:). Everything else starts: any action
 * (CALL, SET_ALARM, INSERT, settings, installers, stores), any app link.
 */
final class IntentPolicy {
    static final String SEND = "android.intent.action.SEND";
    static final String SEND_MULTIPLE = "android.intent.action.SEND_MULTIPLE";
    static final String VIEW = "android.intent.action.VIEW";
    static final String DIAL = "android.intent.action.DIAL";
    static final String CALL = "android.intent.action.CALL";
    static final String EXTRA_TEXT = "android.intent.extra.TEXT";
    static final String EXTRA_SUBJECT = "android.intent.extra.SUBJECT";
    static final String OWN_PACKAGE = "dev.sweetheart.secondphone";
    static final String SYSTEM_UI = "com.android.systemui";
    static final int MAX_DATA = 2048;
    static final int MAX_EXTRAS = 32;
    static final String BLOCKED_SCHEME_MESSAGE = "이 주소 형식은 열 수 없습니다";
    static final String BLOCKED_APP_MESSAGE =
            "금지 앱 목록에 있는 앱입니다. 폰의 SecondPhone → 보호하는 앱에서 뺄 수 있습니다.";

    /**
     * Whether the target app's task is cleared first, so a share screen is
     * always new: KakaoTalk kept a share sheet left open with its old text and
     * sent that instead (2026-12-22).
     */
    static boolean freshTask(String action) {
        return SEND.equals(action) || SEND_MULTIPLE.equals(action);
    }

    /** Schemes that read the phone's own files or run code; never opened. */
    private static final Set<String> BLOCKED_SCHEMES = new HashSet<>(Arrays.asList(
            "javascript", "file", "content", "intent", "android-app", "data"));

    private static final Pattern PACKAGE = Pattern.compile("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+");
    private static final Pattern CLASS = Pattern.compile("[A-Za-z_$][A-Za-z0-9_$]*(\\.[A-Za-z_$][A-Za-z0-9_$]*)*");
    private static final Pattern SCHEME = Pattern.compile("[A-Za-z][A-Za-z0-9+.\\-]*");
    private static final Pattern ACTION = Pattern.compile("[A-Za-z_][A-Za-z0-9_.]*");

    static final class Request {
        String action;
        /** Optional: without it Android picks the app. */
        String pkg;
        String component;
        String type;
        String data;
        /** String, Boolean, Integer or Long values. */
        final Map<String, Object> extras = new LinkedHashMap<>();
    }

    static final class Verdict {
        final boolean ok;
        final String code;
        final String message;
        final String component;

        private Verdict(boolean ok, String code, String message, String component) {
            this.ok = ok;
            this.code = code;
            this.message = message;
            this.component = component;
        }

        static Verdict yes(String component) {
            return new Verdict(true, null, null, component);
        }

        static Verdict no(String code, String message) {
            return new Verdict(false, code, message, null);
        }
    }

    private IntentPolicy() {}

    static Verdict check(Request r, SensitiveApps protectedApps) {
        return check(r, protectedApps, false);
    }

    static Verdict check(Request r, SensitiveApps protectedApps, boolean ownOpen) {
        if (r.action == null || !ACTION.matcher(r.action).matches()) {
            return Verdict.no("invalid_args", "action is required, such as android.intent.action.VIEW.");
        }
        if (r.pkg != null) {
            if (!PACKAGE.matcher(r.pkg).matches()) return Verdict.no("invalid_args", "package is not a package name.");
            Verdict target = target(r.pkg, protectedApps, ownOpen);
            if (target != null) return target;
            if (r.component != null && className(r.pkg, r.component) == null) {
                return Verdict.no("invalid_args", "component must be a class of the same package.");
            }
        } else if (r.component != null) {
            return Verdict.no("invalid_args", "component needs package.");
        }
        if (r.extras.size() > MAX_EXTRAS) return Verdict.no("invalid_args", "At most " + MAX_EXTRAS + " extras.");
        for (Map.Entry<String, Object> e : r.extras.entrySet()) {
            Object v = e.getValue();
            if (!(v instanceof String || v instanceof Boolean || v instanceof Integer || v instanceof Long)) {
                return Verdict.no("invalid_args", "extras." + e.getKey() + " must be a string, an integer or a boolean.");
            }
        }
        return r.data == null ? Verdict.yes(null) : uri(r.data);
    }

    /**
     * The one rule on which app may be started, for open_app (the app),
     * open_url (the app that takes the link, and wait_package), phone_intent
     * and the app Android landed in. null when it may be started.
     */
    static Verdict target(String pkg, SensitiveApps protectedApps) {
        return target(pkg, protectedApps, false);
    }

    /** @param ownOpen the owner opened SecondPhone's own screen to AIs (Prefs.ownScreenOpen) */
    static Verdict target(String pkg, SensitiveApps protectedApps, boolean ownOpen) {
        if (pkg == null || pkg.isEmpty()) return Verdict.no("invalid_args", "package is required.");
        if ((OWN_PACKAGE.equals(pkg) && !ownOpen) || protectedApps.covers(pkg)) {
            return Verdict.no("blocked_app", BLOCKED_APP_MESSAGE);
        }
        return null;
    }

    /** A URI to start: data of phone_intent, or a link phone_open_url opens. */
    static Verdict uri(String raw) {
        String data = raw.trim();
        if (data.isEmpty()) return Verdict.no("invalid_url", "The URL is empty.");
        if (data.length() > MAX_DATA || hasControl(data)) return Verdict.no("invalid_url", "The URL is not usable.");
        String scheme = scheme(data);
        if (scheme == null) return Verdict.no("invalid_url", "The URL needs a scheme, such as https:// or tel:.");
        if (BLOCKED_SCHEMES.contains(scheme)) return Verdict.no("blocked_scheme", BLOCKED_SCHEME_MESSAGE);
        if ("http".equals(scheme) || "https".equals(scheme)) {
            String rest = data.substring(scheme.length() + 1);
            if (!rest.startsWith("//")) return Verdict.no("invalid_url", "The URL has no host.");
            String authority = rest.substring(2).split("[/?#]", 2)[0];
            String host = authority.substring(authority.lastIndexOf('@') + 1);
            if (host.isEmpty() || host.startsWith(":")) return Verdict.no("invalid_url", "The URL has no host.");
        }
        // Some mail apps have read attach= as a local file to add: the file: rule.
        // Decoded first, and again, so %61ttach or %2561ttach is read as attach too.
        if ("mailto".equals(scheme) && decodeAll(data).toLowerCase(Locale.ROOT).contains("attach")) {
            return Verdict.no("blocked_scheme", BLOCKED_SCHEME_MESSAGE);
        }
        return Verdict.yes(null);
    }

    /** Lowercase scheme as android.net.Uri finds it: before the first ':' that comes before any / ? #. */
    static String scheme(String url) {
        int end = -1;
        for (int i = 0; i < url.length(); i++) {
            char c = url.charAt(i);
            if (c == ':') {
                end = i;
                break;
            }
            if (c == '/' || c == '?' || c == '#') return null;
        }
        if (end <= 0) return null;
        String s = url.substring(0, end);
        return SCHEME.matcher(s).matches() ? s.toLowerCase(Locale.ROOT) : null;
    }

    /**
     * F8: whether a VIEW URL reaches SecondPhone's own pages, by the same two
     * readings open_url uses: the text as a browser reads it, and the host
     * android.net.Uri found (uriHost, null when there is none).
     */
    static boolean pointsAtOwnHost(String data, String uriHost, String ownUrl) {
        return SafeUrls.isOwnHost(data, ownUrl)
                || (uriHost != null && !uriHost.isEmpty() && SafeUrls.isOwnHost("https://" + uriHost, ownUrl));
    }

    /** %XX decoded until nothing changes (at most four rounds). */
    private static String decodeAll(String s) {
        for (int round = 0; round < 4 && s.indexOf('%') >= 0; round++) {
            StringBuilder sb = new StringBuilder(s.length());
            for (int i = 0; i < s.length(); i++) {
                char c = s.charAt(i);
                if (c == '%' && i + 2 < s.length()) {
                    int hi = Character.digit(s.charAt(i + 1), 16);
                    int lo = Character.digit(s.charAt(i + 2), 16);
                    if (hi >= 0 && lo >= 0) {
                        sb.append((char) (hi * 16 + lo));
                        i += 2;
                        continue;
                    }
                }
                sb.append(c);
            }
            String next = sb.toString();
            if (next.equals(s)) break;
            s = next;
        }
        return s;
    }

    private static boolean hasControl(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c == 0x7f) return true;
        }
        return false;
    }

    /** The full class name a component argument names inside pkg, or null when it names none or another package. */
    static String className(String pkg, String component) {
        if (component == null) return null;
        String c = component;
        int slash = c.indexOf('/');
        if (slash >= 0) {
            if (!pkg.equals(c.substring(0, slash))) return null;
            c = c.substring(slash + 1);
        }
        if (c.startsWith(".")) c = pkg + c;
        return CLASS.matcher(c).matches() && c.contains(".") ? c : null;
    }

    /**
     * Picks the activity to start among those Android says take this intent:
     * exported, enabled, with a matching filter. Candidates are class names in
     * the named package, or package/class when Android picks the app.
     */
    static Verdict choose(String className, List<String> candidates) {
        if (candidates.isEmpty()) return Verdict.no("no_handler", "No app takes that intent.");
        if (className != null) {
            return candidates.contains(className) ? Verdict.yes(className)
                    : Verdict.no("component_not_allowed", "That activity does not take this intent. Candidates: "
                            + String.join(", ", candidates));
        }
        if (candidates.size() == 1) return Verdict.yes(candidates.get(0));
        return Verdict.no("ambiguous_target", "Several activities take this intent; pass component. Candidates: "
                + String.join(", ", candidates));
    }

    /** What to say about the app in front after the start: null when it is the target or unknown. */
    static String afterLaunch(String target, String foreground, SensitiveApps protectedApps) {
        return afterLaunch(target, foreground, protectedApps, false);
    }

    static String afterLaunch(String target, String foreground, SensitiveApps protectedApps, boolean ownOpen) {
        if (foreground == null || foreground.equals(target)) return null;
        // The lock screen (open_url wakes it first) and the shade belong to System UI, which nobody started.
        if (SYSTEM_UI.equals(foreground)) return "left_target";
        // As if the agent had asked to open the app it landed in (F-05).
        return target(foreground, protectedApps, ownOpen) != null ? "blocked_app" : "left_target";
    }
}
