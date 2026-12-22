package dev.sweetheart.secondphone;

import java.util.Arrays;
import java.util.Collections;
import java.util.List;

/** phone_intent, open_app and open_url: only SecondPhone, the protected list and file/code URLs are refused. */
final class IntentPolicyTest {
    private static final SensitiveApps NO_PROTECTED = SensitiveApps.of("");

    static void run() {
        anyAction();
        protectedList();
        blockedSchemes();
        otherLinksOpen();
        extras();
        components();
        targets();
        afterLaunch();
        ownHost();
        sharesOpenFresh();
    }

    /**
     * A share always opens in a fresh task: KakaoTalk kept a share sheet left
     * open with its old text and sent that instead (2026-12-22).
     */
    private static void sharesOpenFresh() {
        Check.eq(true, IntentPolicy.freshTask(IntentPolicy.SEND), "SEND clears the target's task");
        Check.eq(true, IntentPolicy.freshTask(IntentPolicy.SEND_MULTIPLE), "SEND_MULTIPLE clears the target's task");
        Check.eq(false, IntentPolicy.freshTask(IntentPolicy.VIEW), "VIEW keeps the target's place");
        Check.eq(false, IntentPolicy.freshTask(IntentPolicy.DIAL), "DIAL keeps the target's place");
    }

    private static IntentPolicy.Request req(String action, String pkg) {
        IntentPolicy.Request r = new IntentPolicy.Request();
        r.action = action;
        r.pkg = pkg;
        return r;
    }

    private static String code(IntentPolicy.Request r) {
        return code(r, NO_PROTECTED);
    }

    private static String code(IntentPolicy.Request r, SensitiveApps protectedApps) {
        IntentPolicy.Verdict v = IntentPolicy.check(r, protectedApps);
        return v.ok ? "ok" : v.code;
    }

    private static String link(String url) {
        IntentPolicy.Verdict v = IntentPolicy.uri(url);
        return v.ok ? "ok" : v.code;
    }

    /** Owner decision 2026-12-22: no action list, no blocked kinds of app. */
    private static void anyAction() {
        Check.eq("invalid_args", code(req(null, "com.example.app")), "action is required");
        Check.eq("invalid_args", code(req("", "com.example.app")), "blank action is refused");
        Check.eq("invalid_args", code(req("not an action", "com.example.app")), "garbage action is refused");
        String[] any = {
            "android.intent.action.CALL", "android.intent.action.DIAL", "android.intent.action.SEND",
            "android.intent.action.SENDTO", "android.intent.action.SET_ALARM", "android.intent.action.SET_TIMER",
            "android.intent.action.INSERT", "android.settings.SETTINGS", "android.settings.WIFI_SETTINGS",
            "android.intent.action.INSTALL_PACKAGE", "android.intent.action.MAIN",
        };
        for (String a : any) Check.eq("ok", code(req(a, null)), "starts: " + a);
        for (String p : new String[] {"com.android.settings", "com.android.vending", "com.kakao.talk",
                "com.android.packageinstaller", "viva.republica.toss", "com.samsung.android.dialer"}) {
            Check.eq("ok", code(req("android.intent.action.VIEW", p)), "no hidden block: " + p);
            Check.that(IntentPolicy.target(p, NO_PROTECTED) == null, "open_app may start " + p);
        }
        Check.eq("invalid_args", code(req("android.intent.action.VIEW", "not a package")), "garbage package");
        IntentPolicy.Request comp = req("android.intent.action.VIEW", null);
        comp.component = ".A";
        Check.eq("invalid_args", code(comp), "component needs package");
    }

    private static void protectedList() {
        SensitiveApps prot = SensitiveApps.of("com.bank.*,viva.republica.toss");
        for (String p : new String[] {"com.bank.app", "viva.republica.toss", IntentPolicy.OWN_PACKAGE}) {
            IntentPolicy.Verdict v = IntentPolicy.target(p, prot);
            Check.that(v != null && "blocked_app".equals(v.code), "protected: " + p);
            Check.eq(IntentPolicy.BLOCKED_APP_MESSAGE, v.message, "one message: " + p);
            Check.eq("blocked_app", code(req("android.intent.action.VIEW", p), prot), "phone_intent refuses " + p);
        }
        Check.that(IntentPolicy.target(IntentPolicy.OWN_PACKAGE, NO_PROTECTED) != null, "SecondPhone itself always");
        Check.that(IntentPolicy.target("com.bank.app", NO_PROTECTED) == null, "unchecked frees it at once");
    }

    private static void blockedSchemes() {
        for (String u : new String[] {"javascript:alert(1)", "file:///sdcard/x", "content://x/1", "intent://x#Intent;end",
                "android-app://com.x/https/y", "data:text/html,x", "JavaScript:x", "mailto:a@b.c?%61ttach=/sdcard/x"}) {
            Check.eq("blocked_scheme", link(u), "refused: " + u);
            IntentPolicy.Verdict v = IntentPolicy.uri(u);
            Check.eq(IntentPolicy.BLOCKED_SCHEME_MESSAGE, v.message, "short message: " + u);
            IntentPolicy.Request r = req("android.intent.action.VIEW", null);
            r.data = u;
            Check.eq("blocked_scheme", code(r), "phone_intent data refused: " + u);
        }
        Check.eq("invalid_url", link("no scheme"), "a URL needs a scheme");
        Check.eq("invalid_url", link("https:///x"), "https needs a host");
    }

    /** The scheme rule must not stop app links (owner 2026-12-22). */
    private static void otherLinksOpen() {
        for (String u : new String[] {"https://example.com/", "http://example.com/x", "kakaotalk://launch",
                "tel:01012345678", "tel:*%2306%23", "sms:01012345678?body=hi", "smsto:010", "geo:37.5,127.0?q=x",
                "google.navigation:q=Seoul", "market://details?id=com.x", "mailto:a@b.c", "intent-x:ok",
                "nmap://route", "kakaomap://look", "about:blank"}) {
            Check.eq("ok", link(u), "opens: " + u);
            IntentPolicy.Request r = req("android.intent.action.VIEW", null);
            r.data = u;
            Check.eq("ok", code(r), "phone_intent data opens: " + u);
        }
    }

    private static void extras() {
        IntentPolicy.Request r = req("android.intent.action.SET_ALARM", null);
        r.extras.put("android.intent.extra.alarm.HOUR", 7);
        r.extras.put("android.intent.extra.alarm.MINUTES", 30);
        r.extras.put("android.intent.extra.alarm.MESSAGE", "x");
        r.extras.put("android.intent.extra.alarm.SKIP_UI", true);
        r.extras.put("big", 1L << 40);
        Check.eq("ok", code(r), "typed extras pass");
        IntentPolicy.Request bad = req("android.intent.action.SET_ALARM", null);
        bad.extras.put("x", 1.5);
        Check.eq("invalid_args", code(bad), "a fraction is not an extra");
        IntentPolicy.Request many = req("android.intent.action.SET_ALARM", null);
        for (int i = 0; i <= IntentPolicy.MAX_EXTRAS; i++) many.extras.put("k" + i, i);
        Check.eq("invalid_args", code(many), "too many extras");
    }

    private static void components() {
        String pkg = "com.samsung.android.app.notes";
        Check.eq("com.samsung.android.app.notes.memolist.MemoPickerActivity",
                IntentPolicy.className(pkg, ".memolist.MemoPickerActivity"), "short class name");
        Check.eq("com.samsung.android.app.notes.memolist.MemoPickerActivity",
                IntentPolicy.className(pkg, pkg + "/.memolist.MemoPickerActivity"), "package/.class");
        Check.eq("com.other.Cls", IntentPolicy.className(pkg, pkg + "/com.other.Cls"), "package/full class");
        Check.eq("com.other.Cls", IntentPolicy.className(pkg, "com.other.Cls"), "full class");
        Check.eq(null, IntentPolicy.className(pkg, "com.other.app/.Cls"), "another package refused");
        Check.eq(null, IntentPolicy.className(pkg, "../x"), "garbage refused");
        Check.eq(null, IntentPolicy.className(pkg, ""), "blank refused");
        Check.eq(null, IntentPolicy.className(pkg, ".a b"), "space refused");
    }

    private static void targets() {
        String pkg = "com.samsung.android.app.notes";
        List<String> two = Arrays.asList(pkg + ".memolist.MemoPickerActivity",
                pkg + ".nativecomposer.NativeComposerActionNewActivity");
        IntentPolicy.Verdict amb = IntentPolicy.choose(null, two);
        Check.eq("ambiguous_target", amb.code, "two candidates and no component");
        Check.that(amb.message.contains("MemoPickerActivity") && amb.message.contains("NativeComposerActionNewActivity"),
                "ambiguous names the candidates");
        IntentPolicy.Verdict picked = IntentPolicy.choose(pkg + ".memolist.MemoPickerActivity", two);
        Check.that(picked.ok, "a listed candidate is chosen");
        Check.eq(pkg + ".memolist.MemoPickerActivity", picked.component, "chosen class");
        Check.eq("component_not_allowed", IntentPolicy.choose(pkg + ".InternalActivity", two).code,
                "a class outside the matching exported activities is refused");
        IntentPolicy.Verdict only = IntentPolicy.choose(null, Collections.singletonList(pkg + ".A"));
        Check.that(only.ok && (pkg + ".A").equals(only.component), "one candidate is used");
        Check.eq("no_handler", IntentPolicy.choose(null, Collections.emptyList()).code, "nothing matches");
    }

    private static void afterLaunch() {
        String pkg = "com.samsung.android.app.notes";
        SensitiveApps prot = SensitiveApps.of("com.bank.*");
        Check.eq(null, IntentPolicy.afterLaunch(pkg, pkg, prot), "landed in the target");
        Check.eq("left_target", IntentPolicy.afterLaunch(pkg, "com.android.settings", prot), "settings are only reported");
        Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, "com.bank.app", prot), "a protected app is guarded");
        Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, IntentPolicy.OWN_PACKAGE, prot), "SecondPhone is guarded");
        Check.eq("left_target", IntentPolicy.afterLaunch(pkg, IntentPolicy.SYSTEM_UI, prot), "System UI is only reported");
        Check.eq(null, IntentPolicy.afterLaunch(pkg, null, prot), "unknown foreground is not an error");
    }

    /** F8: the same two checks as open_url (browser-read text, then Android's host). */
    private static void ownHost() {
        String own = "https://abc123.sp.log8.kr/mcp";
        String[] own_ = {
            "https://abc123.sp.log8.kr/consent",
            "https://ABC123.SP.LOG8.KR./x",
            "https://user@abc123.sp.log8.kr/",
            "https://abc123.sp.log8.kr\\@evil.example/",
            "https:\\\\abc123.sp.log8.kr\\x",
            "https://abc123.sp.log8.kr:443/",
            "https://abc123%2Esp.log8.kr/",
            "https://abc%31%323.sp.log8.kr/",
        };
        for (String u : own_) {
            Check.that(IntentPolicy.pointsAtOwnHost(u, null, own), "own host refused: " + u);
        }
        Check.that(IntentPolicy.pointsAtOwnHost("https://evil.example/", "abc123.sp.log8.kr", own),
                "Android's reading of the host is checked too");
        Check.that(!IntentPolicy.pointsAtOwnHost("https://example.com/", "example.com", own), "other hosts pass");
        Check.that(!IntentPolicy.pointsAtOwnHost("geo:0,0?q=x", null, own), "no host passes");
        Check.that(!IntentPolicy.pointsAtOwnHost("https://abc123.sp.log8.kr/", null, ""), "no own URL yet");
    }
}
