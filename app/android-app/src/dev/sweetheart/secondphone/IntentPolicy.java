package dev.sweetheart.secondphone;

import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * What phone_intent may start. Plain Java, so every rule is tested on a plain
 * JVM; {@code IntentTool} builds the Android intent only from a request this
 * class accepted, and asks it again about what Android resolved.
 *
 * <p>The caller never supplies an Intent, a URI to be parsed as one, flags,
 * categories, a selector, a ClipData or an extra outside the fixed keys. What
 * is not listed here is refused.
 */
final class IntentPolicy {
    static final String SEND = "android.intent.action.SEND";
    static final String SEND_MULTIPLE = "android.intent.action.SEND_MULTIPLE";
    static final String VIEW = "android.intent.action.VIEW";
    static final String DIAL = "android.intent.action.DIAL";

    /**
     * Whether the target app's task is cleared first, so a share screen is
     * always new: KakaoTalk kept a share sheet left open with its old text and
     * sent that instead (2026-12-22).
     */
    static boolean freshTask(String action) {
        return SEND.equals(action) || SEND_MULTIPLE.equals(action);
    }
    static final String CALL = "android.intent.action.CALL";
    static final String EXTRA_TEXT = "android.intent.extra.TEXT";
    static final String EXTRA_SUBJECT = "android.intent.extra.SUBJECT";
    static final String OWN_PACKAGE = "dev.sweetheart.secondphone";
    static final String SYSTEM_UI = "com.android.systemui";
    static final int MAX_TEXT = 4000;
    static final int MAX_DATA = 2048;

    /** What the owner can unlock on the phone, and only there. */
    static final String UNLOCK_CALL = "call";
    static final String UNLOCK_SETTINGS = "settings";
    static final String UNLOCK_PAYMENT = "payment";
    static final String UNLOCK_DEVICE_ADMIN = "device_admin";
    static final String UNLOCK_INSTALLER = "installer";
    static final String UNLOCK_CUSTOM_SCHEME = "custom_scheme";
    static final List<String> UNLOCKABLE = Collections.unmodifiableList(Arrays.asList(
            UNLOCK_CALL, UNLOCK_SETTINGS, UNLOCK_PAYMENT, UNLOCK_DEVICE_ADMIN, UNLOCK_INSTALLER,
            UNLOCK_CUSTOM_SCHEME));

    private static final Set<String> ACTIONS = new HashSet<>(Arrays.asList(SEND, SEND_MULTIPLE, VIEW, DIAL, CALL));

    /** Never a target, whatever the owner unlocked: they grant, install, forward or send without a further tap. */
    private static final Set<String> NEVER = new HashSet<>(Arrays.asList(
            OWN_PACKAGE, "android", "com.android.shell", "com.android.systemui",
            "com.android.intentresolver", "com.google.android.intentresolver",
            "com.android.packageinstaller", "com.google.android.packageinstaller",
            "com.samsung.android.packageinstaller",
            "com.android.permissioncontroller", "com.google.android.permissioncontroller",
            "com.android.bluetooth",
            // Share targets that hand content to another device: Quick Share, Nearby (in Play services), Link to Windows.
            "com.samsung.android.app.sharelive", "com.google.android.gms", "com.microsoft.appmanager",
            // Samsung's links to a PC or another device, and its device-to-device transfer (F-12).
            "com.samsung.android.galaxycontinuity", "com.samsung.android.mdx", "com.samsung.android.privateshare",
            "com.sec.android.easyMover",
            // Certificates, VPN, work profiles, passkeys, the SIM toolkit, account and secure-folder screens.
            "com.android.certinstaller", "com.android.vpndialogs", "com.android.managedprovisioning",
            "com.android.credentialmanager", "com.android.keychain", "com.android.stk", "com.osp.app.signin",
            "com.samsung.android.samsungpass", "com.samsung.android.samsungpassautofill",
            "com.samsung.knox.securefolder", "com.samsung.android.knox.containercore"));
    private static final SensitiveApps SETTINGS = SensitiveApps.of(
            "com.android.settings,com.android.settings.*,com.samsung.android.settings,com.samsung.android.settings.*,"
            // Phone and network settings, find-my-device, routines that change settings, device care.
            + "com.android.phone,com.android.server.telecom,com.samsung.android.fmm,com.google.android.apps.adm,"
            + "com.samsung.android.app.routines,com.samsung.android.lool,com.samsung.android.biometrics.app.setting");
    private static final Set<String> STORES = new HashSet<>(Arrays.asList(
            "com.android.vending", "com.sec.android.app.samsungapps", "com.skt.skaf.A000Z00040",
            "com.skt.skaf.OA00018282", "com.onestore.app", "com.kt.olleh.storefront", "android.lgt.appstore"));
    /** Payment, banking, card, identity (PASS) and crypto apps; prefixes cover the maker's other apps. */
    private static final SensitiveApps PAYMENT = SensitiveApps.of(String.join(",",
            "viva.republica.toss", "com.kakaopay.*", "com.kakaobank.*", "com.kbstar.*", "com.kbcard.*",
            "com.shinhan.*", "com.shcard.*", "com.wooribank.*", "com.wooricard.*", "com.kebhana.*",
            "com.hanaskcard.*", "nh.smart.*", "com.nh.*", "com.ibk.*", "com.epost.*", "com.sc.danb.*",
            "com.kbankwith.*", "com.samsungcard.*", "kr.co.samsungcard.*", "com.hyundaicard.*",
            "com.lcacApp.*", "com.lottecard.*", "com.bccard.*", "com.naverfin.payapp",
            "com.samsung.android.spay", "com.samsung.android.samsungpay.*",
            "com.google.android.apps.walletnfcrel", "com.paypal.*", "com.tmoney.*",
            "com.sktelecom.tauth", "com.kt.ktauth", "com.lguplus.smartotp", "com.dunamu.*", "com.btckorea.*",
            "io.metamask", "com.wallet.crypto.trustapp",
            "com.hanabank.*", "com.nonghyup.*", "com.shinhaninvest.*", "com.miraeasset.*", "com.kiwoom.*",
            "com.truefriend.*", "com.samsungpop.*", "com.nhnent.payapp", "com.ssg.serviceapp.*", "kr.go.mobileid",
            "kr.go.minwon.*", "com.samsung.android.spayfw", "com.samsung.android.dkey", "com.coinone.*", "com.korbit.*",
            "com.binance.*", "com.google.android.apps.authenticator2"));
    /** Packages only a named recipe may target, and with which action. */
    private static final Map<String, String[]> RECIPE_ONLY = new LinkedHashMap<>();
    /** The recipes that may open those apps with open_app or open_url (no action). */
    private static final Set<String> KAKAO_RECIPES = new HashSet<>(Arrays.asList(
            "kakao_send", "kakao_read", "kakao_share_send"));
    static {
        RECIPE_ONLY.put("com.kakao.talk", new String[] {"kakao_share_send", SEND});
    }

    private static final Set<String> BLOCKED_SCHEMES = new HashSet<>(Arrays.asList(
            "intent", "android-app", "file", "content", "javascript", "data", "about", "blob", "jar",
            "tel", "voicemail"));
    private static final Set<String> OPEN_SCHEMES = new HashSet<>(Arrays.asList(
            "http", "https", "geo", "google.navigation", "mailto"));

    private static final Pattern PACKAGE = Pattern.compile("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+");
    private static final Pattern CLASS = Pattern.compile("[A-Za-z_$][A-Za-z0-9_$]*(\\.[A-Za-z_$][A-Za-z0-9_$]*)*");
    private static final Pattern SCHEME = Pattern.compile("[A-Za-z][A-Za-z0-9+.\\-]*");
    /** Digits, a leading +, and the separators people write; never * # , ; or %. */
    private static final Pattern NUMBER = Pattern.compile("\\+?[0-9][0-9 ()\\-]*");

    static final class Request {
        String action;
        String pkg;
        String component;
        String type;
        String data;
        final Map<String, String> extras = new LinkedHashMap<>();
        /** Set only by tsfunnel's recipe runner, never from an MCP argument. */
        String recipe;
        /** Filled in by IntentTool from DevicePolicyManager, never from the request. */
        boolean targetIsDeviceAdmin;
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

    static Verdict check(Request r, Set<String> unlocked, SensitiveApps protectedApps) {
        if (r.action == null || r.action.trim().isEmpty()) return Verdict.no("invalid_args", "action is required.");
        if (!ACTIONS.contains(r.action)) {
            return Verdict.no("action_not_allowed", "Only SEND, SEND_MULTIPLE, VIEW and DIAL are started (CALL if the owner allows it).");
        }
        if (r.pkg == null || r.pkg.isEmpty()) return Verdict.no("invalid_args", "package is required.");
        if (!NEVER.contains(r.pkg) && !PACKAGE.matcher(r.pkg).matches()) {
            return Verdict.no("invalid_args", "package is not a package name.");
        }
        Verdict target = target(r.pkg, r.recipe, r.action, unlocked, protectedApps, r.targetIsDeviceAdmin);
        if (target != null) return target;
        if (r.component != null && className(r.pkg, r.component) == null) {
            return Verdict.no("invalid_args", "component must be a class of the same package.");
        }
        if (CALL.equals(r.action) && !unlocked.contains(UNLOCK_CALL)) {
            return Verdict.no("blocked_by_default", "CALL places a call; the owner has not allowed it on the phone.");
        }

        switch (r.action) {
            case SEND:
            case SEND_MULTIPLE:
                return send(r);
            case VIEW:
                return view(r, unlocked);
            default:
                return dial(r, unlocked);
        }
    }

    /**
     * F-02: the one rule on which app may be started, for open_app (the app),
     * open_url (the app that takes the link, and wait_package) and
     * phone_intent (action set). null when it may be started. recipe is set
     * only by tsfunnel's runner of a verified, opted-in recipe.
     */
    static Verdict target(String pkg, String recipe, String action, Set<String> unlocked,
            SensitiveApps protectedApps, boolean isDeviceAdmin) {
        if (pkg == null || pkg.isEmpty()) return Verdict.no("invalid_args", "package is required.");
        if (NEVER.contains(pkg)) return Verdict.no("package_blocked", "SecondPhone never starts this app.");
        if (protectedApps.covers(pkg)) return Verdict.no("blocked_app", "This app is protected on the phone.");
        String[] only = RECIPE_ONLY.get(pkg);
        if (only != null) {
            boolean ok = action == null ? KAKAO_RECIPES.contains(recipe)
                    : only[0].equals(recipe) && only[1].equals(action);
            if (!ok) return Verdict.no("recipe_only", "This app is reached only through its approved recipes.");
        } else if (recipe != null && KAKAO_RECIPES.contains(recipe)) {
            return Verdict.no("recipe_only", "The " + recipe + " recipe opens KakaoTalk only.");
        } else if (recipe != null && action != null) {
            return Verdict.no("recipe_only", "The " + recipe + " recipe does not target this app.");
        }
        return blockedByDefault(pkg, unlocked, isDeviceAdmin);
    }

    private static Verdict blockedByDefault(String pkg, Set<String> unlocked, boolean isDeviceAdmin) {
        if (SETTINGS.covers(pkg) && !unlocked.contains(UNLOCK_SETTINGS)) {
            return Verdict.no("blocked_by_default", "Settings are blocked unless the owner allows them on the phone.");
        }
        if (PAYMENT.covers(pkg) && !unlocked.contains(UNLOCK_PAYMENT)) {
            return Verdict.no("blocked_by_default", "Payment apps are blocked unless the owner allows them on the phone.");
        }
        if (STORES.contains(pkg) && !unlocked.contains(UNLOCK_INSTALLER)) {
            return Verdict.no("blocked_by_default", "App stores are blocked unless the owner allows them on the phone.");
        }
        if (isDeviceAdmin && !unlocked.contains(UNLOCK_DEVICE_ADMIN)) {
            return Verdict.no("blocked_by_default", "Device admin apps are blocked unless the owner allows them on the phone.");
        }
        return null;
    }

    private static Verdict send(Request r) {
        if (r.data != null) return Verdict.no("data_not_allowed", "SEND carries no data URI.");
        if (r.type == null || !"text/plain".equals(r.type.toLowerCase(Locale.ROOT))) {
            return Verdict.no("type_not_allowed", "SEND takes type text/plain only.");
        }
        Verdict extras = extras(r, true);
        if (extras != null) return extras;
        String text = r.extras.get(EXTRA_TEXT);
        if (text == null || text.isEmpty()) return Verdict.no("invalid_args", "text is required.");
        if (text.length() > MAX_TEXT) return Verdict.no("invalid_args", "text is longer than " + MAX_TEXT + ".");
        String subject = r.extras.get(EXTRA_SUBJECT);
        if (subject != null && subject.length() > 200) return Verdict.no("invalid_args", "subject is too long.");
        return Verdict.yes(null);
    }

    private static Verdict view(Request r, Set<String> unlocked) {
        if (r.type != null) return Verdict.no("type_not_allowed", "VIEW takes no type.");
        Verdict extras = extras(r, false);
        if (extras != null) return extras;
        String data = r.data == null ? "" : r.data.trim();
        if (data.isEmpty()) return Verdict.no("invalid_args", "data is required for VIEW.");
        if (data.length() > MAX_DATA || hasControl(data)) return Verdict.no("invalid_url", "The URL is not usable.");
        String scheme = scheme(data);
        if (scheme == null) return Verdict.no("invalid_url", "The URL needs a scheme, such as https://.");
        if (BLOCKED_SCHEMES.contains(scheme)) return Verdict.no("scheme_blocked", "The " + scheme + ": scheme is never opened.");
        if ("http".equals(scheme) || "https".equals(scheme)) {
            String rest = data.substring(scheme.length() + 1);
            if (!rest.startsWith("//")) return Verdict.no("invalid_url", "The URL has no host.");
            String authority = rest.substring(2).split("[/?#]", 2)[0];
            String host = authority.substring(authority.lastIndexOf('@') + 1);
            if (host.isEmpty() || host.startsWith(":")) return Verdict.no("invalid_url", "The URL has no host.");
        }
        // Some mail apps have read attach= as a local file to add.
        // Decoded first, and again, so %61ttach or %2561ttach is read as attach too.
        if ("mailto".equals(scheme) && decodeAll(data).toLowerCase(Locale.ROOT).contains("attach")) {
            return Verdict.no("invalid_url", "mailto links never carry attachments.");
        }
        if (!OPEN_SCHEMES.contains(scheme) && !unlocked.contains(UNLOCK_CUSTOM_SCHEME)) {
            return Verdict.no("blocked_by_default", "Only http, https, geo, google.navigation and mailto open unless the owner allows app links on the phone.");
        }
        return Verdict.yes(null);
    }

    /** A link phone_open_url opens with allow_deep_link: the same rule as VIEW's data. */
    static Verdict link(String url, Set<String> unlocked) {
        Request r = new Request();
        r.action = VIEW;
        r.data = url;
        return view(r, unlocked);
    }

    private static Verdict dial(Request r, Set<String> unlocked) {
        if (r.type != null) return Verdict.no("type_not_allowed", r.action + " takes no type.");
        Verdict extras = extras(r, false);
        if (extras != null) return extras;
        if (r.data == null && DIAL.equals(r.action)) return Verdict.yes(null);
        if (r.data == null || hasControl(r.data) || !r.data.startsWith("tel:")) {
            return Verdict.no("invalid_number", "A number is tel: followed by digits.");
        }
        if (!NUMBER.matcher(r.data.substring(4)).matches()) {
            return Verdict.no("invalid_number", "Only digits, +, spaces, () and - are dialled; never * # , ; or %.");
        }
        return Verdict.yes(null);
    }

    private static Verdict extras(Request r, boolean send) {
        for (String key : r.extras.keySet()) {
            if (!send || !(EXTRA_TEXT.equals(key) || EXTRA_SUBJECT.equals(key))) {
                return Verdict.no("extra_not_allowed", "Only text and subject are passed, and only with SEND.");
            }
        }
        return null;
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
     * Picks the activity to start among those Android says take this intent in
     * the target package: exported, enabled, with a matching filter.
     */
    static Verdict choose(String className, List<String> candidates) {
        if (candidates.isEmpty()) return Verdict.no("no_handler", "No activity in this app takes that intent.");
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
    static String afterLaunch(String target, String foreground, String recipe, Set<String> unlocked,
            SensitiveApps protectedApps, Set<String> deviceAdmins) {
        if (foreground == null || foreground.equals(target)) return null;
        // The lock screen (open_url wakes it first) and the shade belong to System UI, which nobody started.
        if (SYSTEM_UI.equals(foreground)) return "left_target";
        // As if the agent had asked to open the app it landed in (F-05).
        Verdict v = target(foreground, recipe, null, unlocked, protectedApps, deviceAdmins.contains(foreground));
        return v != null ? "blocked_app" : "left_target";
    }
}
