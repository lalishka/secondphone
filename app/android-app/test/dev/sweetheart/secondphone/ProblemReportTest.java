package dev.sweetheart.secondphone;

import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.Set;

/** What the report button fills in: known names only, and nothing from the phone's screen, apps or connections. */
final class ProblemReportTest {
    static void run() throws Exception {
        errorNames();
        crashes();
        address();
        warnings();
    }

    private static void errorNames() {
        Set<String> known = Set.of("no_match", "wait_timeout");
        Check.eq("no_match", ProblemReport.knownName("no_match", known), "a name on the list is used");
        for (String other : new String[] {"com.kakao.talk", "secret_token", "NO_MATCH", "no_match ", "no_match\nx", "", null}) {
            Check.eq("", ProblemReport.knownName(other, known), "not on the list: " + other);
        }
    }

    private static void crashes() {
        String secret = "https://k7x2m.sp.log8.kr/mcp token=abc 123456";
        Throwable own = new IllegalStateException(secret, new NullPointerException(secret));
        own.getCause().setStackTrace(new StackTraceElement[] {
            new StackTraceElement("java.util.Objects", "requireNonNull", "Objects.java", 220),
            new StackTraceElement("dev.sweetheart.secondphone.MainActivity", "lambda$render$3", "MainActivity.java", 1157),
        });
        Check.eq("NullPointerException at MainActivity.lambda$render$3:1157", ProblemReport.crash(own),
                "the kind and our own place, never the message");
        Throwable deep = new RuntimeException(secret, new java.io.IOException(secret));
        deep.getCause().setStackTrace(new StackTraceElement[0]);
        deep.setStackTrace(new StackTraceElement[] {
            new StackTraceElement("dev.sweetheart.secondphone.Prefs$Inner", "read", null, -2)});
        Check.eq("IOException at Prefs$Inner.read", ProblemReport.crash(deep), "without a line number");
        Throwable elsewhere = new RuntimeException(secret);
        elsewhere.setStackTrace(new StackTraceElement[] {new StackTraceElement("com.other.App", "run", "App.java", 1)});
        Check.eq("RuntimeException", ProblemReport.crash(elsewhere), "code that is not ours is not named");
        Throwable loop = new RuntimeException("a");
        loop.initCause(new RuntimeException("b", loop));
        Check.that(ProblemReport.crash(loop).startsWith("RuntimeException"), "causes in a circle end");
    }

    private static void address() throws Exception {
        ProblemReport r = new ProblemReport();
        r.what = "버튼이 & 안 눌려요 #1 100%\n둘째 줄";
        r.version = "0.4.15";
        r.device = "SM-A156S, Android 16";
        r.error = "no_match";
        String url = r.url();
        Check.that(url.startsWith("https://github.com/sweetheart-dev/secondphone/issues/new?template=bug_report.yml&"),
                "our repository's bug form: " + url);
        Check.eq(r.what, parameter(url, "what"), "the text arrives as written");
        Check.eq("0.4.15", parameter(url, "version"), "version");
        Check.eq("SM-A156S, Android 16", parameter(url, "device"), "device");
        Check.eq("no_match", parameter(url, "error"), "error");
        Check.that(!url.contains("steps="), "an empty field is left out");
        Check.that(!url.contains("+") && !url.contains("#"), "spaces and # are escaped");
        for (String field : new String[] {r.what, r.version, r.device, r.error}) {
            Check.that(r.text().contains(field), "the copied text has everything: " + field);
        }

        r.steps = "가".repeat(2000);
        Check.that(r.tooLong(), "a long text does not fit an address");
        Check.that(r.url().length() <= ProblemReport.MAX_URL, "and is left out of it");
        Check.eq("no_match", parameter(r.url(), "error"), "the short fields stay");
        r.steps = "";
        r.device = "x".repeat(9000);
        Check.that(r.url().length() <= ProblemReport.MAX_URL, "any field can be the long one");

        Check.eq("SM-A156S, Android 16", ProblemReport.device("SM-A156S", "16"), "model and version");
        Check.eq("Bobs phonehttpx, Android 16", ProblemReport.device("Bob's phone\n<http://x>", "16"), "a model is plain and short");
    }

    private static String parameter(String url, String name) throws Exception {
        for (String part : url.substring(url.indexOf('?') + 1).split("&")) {
            if (part.startsWith(name + "=")) {
                return URLDecoder.decode(part.substring(name.length() + 1), StandardCharsets.UTF_8.name());
            }
        }
        return null;
    }

    private static void warnings() {
        for (String s : new String[] {
            "k7x2m.sp.log8.kr", "see https://example.com/a", "192.168.0.12", "2001:db8:0:1::5", "fe80::1", "::1", "[::1]:80", "::ffff:c0a8:1", "at_" + "aBcDeFgHiJkLmNoPqRsTuVwXyZaBcDeFgHiJkLmNoPq", "me@example.com",
            "code 123456", "123 456", "010-1234-5678", "Bearer 9f8a7b6c5d4e3f2a1b0c9d8e7f6a", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0"}) {
            Check.that(ProblemReport.looksPrivate(s), "looks private: " + s);
        }
        for (String s : new String[] {
            "", "버튼을 눌러도 반응이 없어요", "0.4.15", "SM-A156S, Android 16", "no_match",
            "NullPointerException at PhoneAccessibilityService.lambda$capture$12:1373 (0.4.15, 2026-12-24)",
            "1. open the app 2. tap Pause at 12:30, 3 times", "std::vector", "x :: y"}) {
            Check.that(!ProblemReport.looksPrivate(s), "does not look private: " + s);
        }
        // It runs on the screen's own thread: a long paste must not stop the app.
        for (String s : new String[] {"a".repeat(200_000), "a.".repeat(100_000), "ab:".repeat(70_000).replace("ab:ab:", "ab:ab "), "ab:".repeat(65_000), "ab:ab:".repeat(100_000), "1.".repeat(100_000), "12 ".repeat(70_000)}) {
            long at = System.nanoTime();
            ProblemReport.looksPrivate(s);
            long ms = (System.nanoTime() - at) / 1_000_000;
            Check.that(ms < 1000, "a long text is read once: " + ms + " ms");
        }
    }
}
