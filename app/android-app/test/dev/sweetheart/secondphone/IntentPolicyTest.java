package dev.sweetheart.secondphone;

import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

final class IntentPolicyTest {
    private static final Set<String> NONE = Collections.emptySet();
    private static final SensitiveApps NO_PROTECTED = SensitiveApps.of("");

    static void run() {
        actions();
        send();
        view();
        dial();
        packages();
        components();
        targets();
        sendMultiple();
        ownHost();
        sharedTarget();
        afterLaunchCategories();
        openUrlLinks();
        moreBlockedPackages();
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

    /** open_url's deep links follow phone_intent's VIEW rule (agy review 12-21). */
    private static void openUrlLinks() {
        Check.eq("ok", linkCode("geo:37.5,127.0", NONE), "geo opens");
        Check.eq("ok", linkCode("mailto:a@b.c", NONE), "mailto opens");
        Check.eq("invalid_url", linkCode("mailto:a@b.c?%61ttach=/sdcard/x", NONE), "mailto attachment refused");
        Check.eq("scheme_blocked", linkCode("tel:*%2306%23", NONE), "tel never through open_url");
        Check.eq("scheme_blocked", linkCode("voicemail:1", NONE), "voicemail never");
        Check.eq("blocked_by_default", linkCode("kakaotalk://launch", NONE), "app link needs the owner");
        Check.eq("ok", linkCode("kakaotalk://launch", new HashSet<>(Arrays.asList(IntentPolicy.UNLOCK_CUSTOM_SCHEME))),
                "app link after the owner allows it");
    }

    private static String linkCode(String url, Set<String> unlocked) {
        IntentPolicy.Verdict v = IntentPolicy.link(url, unlocked);
        return v.ok ? "ok" : v.code;
    }

    private static void moreBlockedPackages() {
        Set<String> all = new HashSet<>(IntentPolicy.UNLOCKABLE);
        for (String p : new String[] {"com.android.certinstaller", "com.android.vpndialogs", "com.android.managedprovisioning",
                "com.android.credentialmanager", "com.android.keychain", "com.osp.app.signin", "com.samsung.android.samsungpass",
                "com.samsung.knox.securefolder", "com.android.stk"}) {
            Check.eq("package_blocked", code(sendText(p, "hi"), all, NO_PROTECTED), "never a target: " + p);
        }
        for (String p : new String[] {"com.samsung.android.fmm", "com.google.android.apps.adm", "com.android.phone",
                "com.samsung.android.app.routines", "com.samsung.android.lool"}) {
            Check.eq("blocked_by_default", code(sendText(p, "hi")), "settings-like: " + p);
        }
        for (String p : new String[] {"com.hanabank.smart", "com.nonghyup.card.x", "com.shinhaninvest.x", "com.miraeasset.x",
                "com.kiwoom.x", "com.truefriend.x", "com.samsungpop.x", "com.nhnent.payapp", "com.ssg.serviceapp.android.egiftcertificate",
                "kr.go.mobileid", "com.samsung.android.spayfw", "com.google.android.apps.authenticator2"}) {
            Check.eq("blocked_by_default", code(sendText(p, "hi")), "payment or identity: " + p);
        }
        for (String p : new String[] {"com.kt.olleh.storefront", "android.lgt.appstore", "com.skt.skaf.OA00018282", "com.onestore.app"}) {
            Check.eq("blocked_by_default", code(sendText(p, "hi")), "store: " + p);
        }
    }

    private static IntentPolicy.Request req(String action, String pkg) {
        IntentPolicy.Request r = new IntentPolicy.Request();
        r.action = action;
        r.pkg = pkg;
        return r;
    }

    private static IntentPolicy.Request sendText(String pkg, String text) {
        IntentPolicy.Request r = req(IntentPolicy.SEND, pkg);
        r.type = "text/plain";
        r.extras.put(IntentPolicy.EXTRA_TEXT, text);
        return r;
    }

    private static IntentPolicy.Request view(String pkg, String data) {
        IntentPolicy.Request r = req(IntentPolicy.VIEW, pkg);
        r.data = data;
        return r;
    }

    private static String code(IntentPolicy.Request r) {
        return code(r, NONE, NO_PROTECTED);
    }

    private static String code(IntentPolicy.Request r, Set<String> unlocked, SensitiveApps protectedApps) {
        IntentPolicy.Verdict v = IntentPolicy.check(r, unlocked, protectedApps);
        return v.ok ? "ok" : v.code;
    }

    private static void actions() {
        Check.eq("ok", code(sendText("com.samsung.android.app.notes", "hi")), "SEND text/plain passes");
        Check.eq("invalid_args", code(req(null, "com.example")), "action is required");
        Check.eq("invalid_args", code(req("", "com.example")), "blank action is refused");
        String[] never = {
            "android.intent.action.CALL_PRIVILEGED",
            "android.intent.action.CALL_EMERGENCY",
            "android.intent.action.DELETE",
            "android.intent.action.UNINSTALL_PACKAGE",
            "android.intent.action.INSTALL_PACKAGE",
            "android.settings.SETTINGS",
            "android.settings.ACCESSIBILITY_SETTINGS",
            "android.app.action.ADD_DEVICE_ADMIN",
            "android.intent.action.MAIN",
            "android.intent.action.SENDTO",
            "android.intent.action.EDIT",
            "android.intent.action.CHOOSER",
            "com.kakao.talk.action.ANYTHING",
            "android.intent.action.send",
        };
        for (String a : never) {
            IntentPolicy.Request r = req(a, "com.example.app");
            r.data = "https://example.com/";
            Check.eq("action_not_allowed", code(r), "never allowed: " + a);
            Check.eq("action_not_allowed", code(r, new HashSet<>(IntentPolicy.UNLOCKABLE), NO_PROTECTED),
                    "no unlock opens " + a);
        }
        IntentPolicy.Request call = req(IntentPolicy.CALL, "com.samsung.android.dialer");
        call.data = "tel:01012345678";
        Check.eq("blocked_by_default", code(call), "CALL is blocked by default");
        Check.eq("ok", code(call, set(IntentPolicy.UNLOCK_CALL), NO_PROTECTED), "the owner can unlock CALL");
    }

    private static void send() {
        String pkg = "com.samsung.android.app.notes";
        Check.eq("invalid_args", code(sendText(pkg, "")), "SEND needs text");
        Check.eq("invalid_args", code(sendText(pkg, null)), "SEND needs text, not null");
        char[] big = new char[IntentPolicy.MAX_TEXT + 1];
        Arrays.fill(big, 'a');
        Check.eq("invalid_args", code(sendText(pkg, new String(big))), "SEND text has a limit");
        Check.eq("ok", code(sendText(pkg, new String(big, 0, IntentPolicy.MAX_TEXT))), "SEND text at the limit");

        String[] badTypes = {null, "", "*/*", "text/*", "image/*", "image/png", "application/octet-stream",
                "text/plain; charset=utf-8", "TEXT/PLAIN "};
        for (String t : badTypes) {
            IntentPolicy.Request r = sendText(pkg, "hi");
            r.type = t;
            Check.eq("type_not_allowed", code(r), "SEND type refused: " + t);
        }
        IntentPolicy.Request upper = sendText(pkg, "hi");
        upper.type = "Text/Plain";
        Check.eq("ok", code(upper), "MIME types are case-insensitive");

        IntentPolicy.Request subject = sendText(pkg, "hi");
        subject.extras.put(IntentPolicy.EXTRA_SUBJECT, "title");
        Check.eq("ok", code(subject), "SEND may carry a subject");

        String[] badExtras = {
            "android.intent.extra.STREAM",
            "android.intent.extra.HTML_TEXT",
            "android.intent.extra.INTENT",
            "android.intent.extra.EMAIL",
            "android.intent.extra.REFERRER",
            "com.kakao.talk.extra.ROOM_ID",
            "",
        };
        for (String k : badExtras) {
            IntentPolicy.Request r = sendText(pkg, "hi");
            r.extras.put(k, "x");
            Check.eq("extra_not_allowed", code(r), "SEND extra refused: " + k);
        }
        IntentPolicy.Request withData = sendText(pkg, "hi");
        withData.data = "content://media/external/images/1";
        Check.eq("data_not_allowed", code(withData), "SEND carries no data URI");
    }

    private static void view() {
        String maps = "com.google.android.apps.maps";
        String[] good = {
            "https://www.google.com/maps/dir/?api=1&destination=Seoul+Station",
            "http://example.com/",
            "geo:37.5547,126.9707?q=Seoul+Station",
            "geo:0,0?q=%EC%84%9C%EC%9A%B8%EC%97%AD",
            "google.navigation:q=Seoul+Station",
            "mailto:someone@example.com",
            "HTTPS://Example.com/path",
        };
        for (String u : good) Check.eq("ok", code(view(maps, u)), "VIEW allowed: " + u);

        String[] blocked = {
            "intent://scan/#Intent;scheme=zxing;end",
            "intent:#Intent;component=com.android.settings/.Settings;end",
            "android-app://com.android.settings/",
            "file:///sdcard/a.txt",
            "content://com.android.contacts/contacts",
            "javascript:alert(1)",
            "data:text/html,hi",
            "about:blank",
            "blob:https://example.com/x",
            "INTENT://x#Intent;end",
            " intent://x#Intent;end",
            "tel:*#06#",
            "tel:0101234",
            "voicemail:1",
        };
        for (String u : blocked) Check.eq("scheme_blocked", code(view(maps, u)), "VIEW never opens: " + u);

        String[] custom = {"kakaotalk://main", "nmap://route?dlat=1", "sms:010"};
        for (String u : custom) {
            Check.eq("blocked_by_default", code(view(maps, u)), "custom scheme blocked by default: " + u);
            Check.eq("ok", code(view(maps, u), set(IntentPolicy.UNLOCK_CUSTOM_SCHEME), NO_PROTECTED),
                    "owner can unlock custom scheme: " + u);
        }
        String[] attach = {"mailto:a@example.com?attach=/sdcard/x", "mailto:a@example.com?Attachment=file:///x",
                "mailto:a@example.com?body=hi&ATTACH=x", "mailto:a@example.com?%61ttach=/sdcard/x",
                "mailto:a@example.com?%2561ttach=/sdcard/x", "mailto:a@example.com?at%74ach%6Dent=x"};
        for (String u : attach) Check.eq("invalid_url", code(view(maps, u)), "mailto never attaches: " + u);
        Check.eq("ok", code(view(maps, "mailto:a@example.com?subject=hi&body=there")), "mailto subject and body");
        Check.eq("invalid_args", code(view(maps, null)), "VIEW needs data");
        Check.eq("invalid_args", code(view(maps, "")), "VIEW needs non-blank data");
        Check.eq("invalid_url", code(view(maps, "noscheme")), "VIEW needs a scheme");
        Check.eq("invalid_url", code(view(maps, "https:///nohost")), "web VIEW needs a host");
        Check.eq("invalid_url", code(view(maps, "https://example.com/\nhttps://evil/")), "control chars refused");

        IntentPolicy.Request typed = view(maps, "https://example.com/");
        typed.type = "text/html";
        Check.eq("type_not_allowed", code(typed), "VIEW takes no type");
        IntentPolicy.Request extra = view(maps, "https://example.com/");
        extra.extras.put(IntentPolicy.EXTRA_TEXT, "x");
        Check.eq("extra_not_allowed", code(extra), "VIEW takes no extras");
    }

    private static void dial() {
        String dialer = "com.samsung.android.dialer";
        IntentPolicy.Request empty = req(IntentPolicy.DIAL, dialer);
        Check.eq("ok", code(empty), "DIAL without a number opens the dialer");
        String[] good = {"tel:01012345678", "tel:+82-10-1234-5678", "tel:02 123 4567"};
        for (String u : good) {
            IntentPolicy.Request r = req(IntentPolicy.DIAL, dialer);
            r.data = u;
            Check.eq("ok", code(r), "DIAL number allowed: " + u);
        }
        // * and # turn a dial string into an MMI or USSD code, some of which act as soon as they are entered.
        String[] bad = {"tel:*#06#", "tel:%2A%2306%23", "tel:*%2306%23", "tel:#31#0101234", "tel:*21*0101234#",
                "tel:0101234,1", "tel:0101234;1", "tel:abc", "tel:", "sms:0101234", "https://example.com",
                "tel:0101234\n"};
        for (String u : bad) {
            IntentPolicy.Request r = req(IntentPolicy.DIAL, dialer);
            r.data = u;
            Check.eq("invalid_number", code(r), "DIAL refused: " + u);
            IntentPolicy.Request c = req(IntentPolicy.CALL, dialer);
            c.data = u;
            Check.eq("invalid_number", code(c, set(IntentPolicy.UNLOCK_CALL), NO_PROTECTED), "CALL refused: " + u);
        }
        IntentPolicy.Request callNoNumber = req(IntentPolicy.CALL, dialer);
        Check.eq("invalid_number", code(callNoNumber, set(IntentPolicy.UNLOCK_CALL), NO_PROTECTED), "CALL needs a number");
    }

    private static void packages() {
        Check.eq("invalid_args", code(sendText(null, "hi")), "package is required");
        Check.eq("invalid_args", code(sendText("", "hi")), "package is not blank");
        String[] malformed = {"notes", "com..x", "com.x/.Y", "com.x.*", " com.x", "com.x\n", "1com.x"};
        for (String p : malformed) Check.eq("invalid_args", code(sendText(p, "hi")), "malformed package: " + p);

        String[] always = {
            IntentPolicy.OWN_PACKAGE,
            "android",
            "com.android.shell",
            "com.android.intentresolver",
            "com.google.android.packageinstaller",
            "com.android.packageinstaller",
            "com.google.android.permissioncontroller",
            "com.android.permissioncontroller",
            "com.android.bluetooth",
            "com.samsung.android.app.sharelive",
            "com.google.android.gms",
            "com.microsoft.appmanager",
        };
        for (String p : always) {
            Check.eq("package_blocked", code(sendText(p, "hi"), new HashSet<>(IntentPolicy.UNLOCKABLE), NO_PROTECTED),
                    "never a target: " + p);
        }
        Check.eq("blocked_by_default", code(sendText("com.android.settings", "hi")), "settings blocked by default");
        Check.eq("ok", code(sendText("com.android.settings", "hi"), set(IntentPolicy.UNLOCK_SETTINGS), NO_PROTECTED),
                "owner can unlock settings");

        String[] pay = {
            "viva.republica.toss", "com.kakaopay.app", "com.kakaobank.channel", "com.kbstar.kbbank",
            "com.shinhan.sbanking", "com.samsung.android.spay", "com.google.android.apps.walletnfcrel",
            "com.paypal.android.p2pmobile", "nh.smart.banking", "com.wooribank.smart.npib",
            "com.sktelecom.tauth", "com.kt.ktauth", "com.lguplus.smartotp", "com.dunamu.exchange.upbit",
            "com.btckorea.bithumb", "io.metamask", "com.wallet.crypto.trustapp",
        };
        for (String p : pay) {
            Check.eq("blocked_by_default", code(sendText(p, "hi")), "payment app blocked by default: " + p);
            Check.eq("ok", code(sendText(p, "hi"), set(IntentPolicy.UNLOCK_PAYMENT), NO_PROTECTED),
                    "owner can unlock payment: " + p);
        }

        SensitiveApps prot = SensitiveApps.of("com.example.secret, com.bank.*");
        Check.eq("blocked_app", code(sendText("com.example.secret", "hi"), NONE, prot), "protected app refused");
        Check.eq("blocked_app", code(sendText("com.bank.app", "hi"), new HashSet<>(IntentPolicy.UNLOCKABLE), prot),
                "protected prefix refused, unlocks do not lift it");
        Check.eq("ok", code(sendText("com.example.open", "hi"), NONE, prot), "other apps pass");

        IntentPolicy.Request admin = sendText("com.example.mdm", "hi");
        admin.targetIsDeviceAdmin = true;
        Check.eq("blocked_by_default", code(admin), "device admin apps blocked by default");
        Check.eq("ok", code(admin, set(IntentPolicy.UNLOCK_DEVICE_ADMIN), NO_PROTECTED), "owner can unlock device admin");
        String[] stores = {"com.android.vending", "com.sec.android.app.samsungapps"};
        for (String p : stores) {
            IntentPolicy.Request r = view(p, "https://play.google.com/store/apps/details?id=x");
            Check.eq("blocked_by_default", code(r), "app store blocked by default: " + p);
            Check.eq("ok", code(r, set(IntentPolicy.UNLOCK_INSTALLER), NO_PROTECTED), "owner can unlock store: " + p);
        }

        Check.eq("recipe_only", code(sendText("com.kakao.talk", "hi")), "KakaoTalk goes through its recipe");
        IntentPolicy.Request viaRecipe = sendText("com.kakao.talk", "hi");
        viaRecipe.recipe = "kakao_share_send";
        Check.eq("ok", code(viaRecipe), "the KakaoTalk recipe may share to KakaoTalk");
        IntentPolicy.Request kakaoView = view("com.kakao.talk", "https://example.com/");
        kakaoView.recipe = "kakao_share_send";
        Check.eq("recipe_only", code(kakaoView), "the recipe shares text, nothing else");
        IntentPolicy.Request otherRecipe = sendText("com.example.app", "hi");
        otherRecipe.recipe = "kakao_share_send";
        Check.eq("recipe_only", code(otherRecipe), "the KakaoTalk recipe targets KakaoTalk only");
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
        Check.eq("no_handler", IntentPolicy.choose(pkg + ".A", Collections.emptyList()).code, "nothing matches a component");

        Map<String, String> landed = new LinkedHashMap<>();
        Check.eq(null, IntentPolicy.afterLaunch(pkg, pkg, null, NONE, NO_PROTECTED, NONE), "landed in the target");
        Check.eq("left_target", IntentPolicy.afterLaunch(pkg, "com.example.other", null, NONE, NO_PROTECTED, NONE),
                "a trampoline into another app is reported");
        Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, "com.bank.app", null, NONE, SensitiveApps.of("com.bank.*"), NONE),
                "a trampoline into a protected app is guarded");
        Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, "viva.republica.toss", null, NONE, NO_PROTECTED, NONE),
                "a trampoline into a payment app is guarded");
        Check.eq(null, IntentPolicy.afterLaunch(pkg, null, null, NONE, NO_PROTECTED, NONE), "unknown foreground is not an error");
        Check.that(landed.isEmpty(), "unused");
    }

    private static void sendMultiple() {
        String pkg = "com.samsung.android.app.notes";
        IntentPolicy.Request r = sendText(pkg, "hi");
        r.action = IntentPolicy.SEND_MULTIPLE;
        Check.eq("ok", code(r), "SEND_MULTIPLE text/plain passes");
        IntentPolicy.Request img = sendText(pkg, "hi");
        img.action = IntentPolicy.SEND_MULTIPLE;
        img.type = "image/*";
        Check.eq("type_not_allowed", code(img), "SEND_MULTIPLE takes text/plain only");
        IntentPolicy.Request stream = sendText(pkg, "hi");
        stream.action = IntentPolicy.SEND_MULTIPLE;
        stream.extras.put("android.intent.extra.STREAM", "content://x/1");
        Check.eq("extra_not_allowed", code(stream), "SEND_MULTIPLE carries no stream");
        IntentPolicy.Request kakao = sendText("com.kakao.talk", "hi");
        kakao.action = IntentPolicy.SEND_MULTIPLE;
        kakao.recipe = "kakao_share_send";
        Check.eq("recipe_only", code(kakao), "the KakaoTalk recipe uses SEND, never SEND_MULTIPLE");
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

    private static String open(String pkg, String recipe, Set<String> unlocked) {
        IntentPolicy.Verdict v = IntentPolicy.target(pkg, recipe, null, unlocked, NO_PROTECTED, false);
        return v == null ? "ok" : v.code;
    }

    /** F-02: open_app and open_url take the same target rule as phone_intent. */
    private static void sharedTarget() {
        Check.eq("ok", open("com.instagram.android", null, NONE), "an ordinary app opens");
        Check.eq("recipe_only", open("com.kakao.talk", null, NONE), "KakaoTalk is not opened outside a recipe");
        Check.eq("recipe_only", open("com.kakao.talk", null, new HashSet<>(IntentPolicy.UNLOCKABLE)),
                "no unlock opens KakaoTalk outside a recipe");
        for (String r : new String[] {"kakao_send", "kakao_read", "kakao_share_send"}) {
            Check.eq("ok", open("com.kakao.talk", r, NONE), "a KakaoTalk recipe opens KakaoTalk: " + r);
        }
        Check.eq("recipe_only", open("com.kakao.talk", "notification_summary", NONE), "other recipes do not");
        Check.eq("recipe_only", open("com.example.app", "kakao_send", NONE), "a Kakao recipe opens only KakaoTalk");
        String[] byDefault = {"com.android.settings", "com.samsung.android.settings", "com.samsung.android.settings.bixby",
                "viva.republica.toss", "com.kbstar.kbbank", "com.android.vending", "com.sec.android.app.samsungapps"};
        for (String p : byDefault) {
            Check.eq("blocked_by_default", open(p, null, NONE), "open blocked by default: " + p);
            Check.eq("ok", open(p, null, new HashSet<>(IntentPolicy.UNLOCKABLE)), "owner unlock opens: " + p);
        }
        IntentPolicy.Verdict admin = IntentPolicy.target("com.example.mdm", null, null, NONE, NO_PROTECTED, true);
        Check.eq("blocked_by_default", admin == null ? "ok" : admin.code, "device admin app blocked for open");
        String[] never = {IntentPolicy.OWN_PACKAGE, "com.android.packageinstaller", "com.google.android.permissioncontroller",
                "com.samsung.android.galaxycontinuity", "com.samsung.android.mdx", "com.samsung.android.privateshare",
                "com.sec.android.easyMover"};
        for (String p : never) {
            Check.eq("package_blocked", open(p, null, new HashSet<>(IntentPolicy.UNLOCKABLE)), "never opened: " + p);
        }
        IntentPolicy.Verdict prot = IntentPolicy.target("com.bank.app", null, null, NONE, SensitiveApps.of("com.bank.*"), false);
        Check.eq("blocked_app", prot == null ? "ok" : prot.code, "protected app refused for open");
        Check.eq("package_blocked", code(sendText("com.samsung.android.mdx", "hi")), "F-12: Link to Windows is never a target");
    }

    /** F-05: whatever the start may not reach, it may not land in either. */
    private static void afterLaunchCategories() {
        String pkg = "com.example.links";
        String[] guarded = {"com.android.settings", "com.android.vending", "com.kakao.talk", IntentPolicy.OWN_PACKAGE,
                "com.google.android.packageinstaller", "viva.republica.toss", "com.samsung.android.settings.x"};
        for (String fg : guarded) {
            Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, fg, null, NONE, NO_PROTECTED, NONE),
                    "landing guarded: " + fg);
        }
        Check.eq("left_target", IntentPolicy.afterLaunch(pkg, "com.android.systemui", null, NONE, NO_PROTECTED, NONE),
                "the lock screen or the shade in front is not an app that was started");
        Check.eq("blocked_app", IntentPolicy.afterLaunch(pkg, "com.example.mdm", null, NONE, NO_PROTECTED,
                set("com.example.mdm")), "landing in a device admin app guarded");
        Check.eq("left_target", IntentPolicy.afterLaunch(pkg, "com.android.settings", null,
                set(IntentPolicy.UNLOCK_SETTINGS), NO_PROTECTED, NONE), "unlocked settings are only reported");
        Check.eq(null, IntentPolicy.afterLaunch("com.kakao.talk", "com.kakao.talk", "kakao_share_send", NONE,
                NO_PROTECTED, NONE), "the recipe lands in KakaoTalk");
    }

    private static Set<String> set(String... s) {
        return new HashSet<>(Arrays.asList(s));
    }
}
