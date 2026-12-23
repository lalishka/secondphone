package dev.sweetheart.secondphone;

final class SafeUrlsTest {
    static void run() {
        String own = "https://droidpod.tail1234.ts.net/mcp";
        String[] ownPages = {
            "https://droidpod.tail1234.ts.net/manage",
            "https://DroidPod.Tail1234.TS.net./approve?id=x",
            "http://droidpod.tail1234.ts.net:443/oauth/authorize",
            "https://user@droidpod.tail1234.ts.net/",
            "https://evil.example@droidpod.tail1234.ts.net/manage",
            "https:\\\\droidpod.tail1234.ts.net\\manage",
            "https://droid\tpod.tail1234.ts.net/manage",
            "https://droidpod%2Etail1234.ts.net/manage",
            // L3 (audit): an escape at the very end of the host is decoded too.
            // The bound i + 2 < length is right; <= would read past the end.
            "https://droidpod.tail1234.ts.net%2e/manage",
            "https://droidpod.tail1234.ts.ne%74/manage",
            "https://droidpod.tail1234.ts.ne%74",
            "//droidpod.tail1234.ts.net/manage",
            "droidpod.tail1234.ts.net/manage",
            "  https://droidpod.tail1234.ts.net/  ",
        };
        for (String u : ownPages) Check.that(SafeUrls.isOwnHost(u, own), "own page must be refused: " + u);
        String[] others = {
            "https://example.com/droidpod.tail1234.ts.net",
            "https://droidpod.tail1234.ts.net.evil.example/",
            "https://other.tail1234.ts.net/manage",
            "https://example.com/?u=https://droidpod.tail1234.ts.net",
            "mailto:me@droidpod.tail1234.ts.net",
            "https://droidpod.tail1234.ts.net%7/manage",
            "https://droidpod.tail1234.ts.net%",
            "",
            null,
        };
        for (String u : others) Check.that(!SafeUrls.isOwnHost(u, own), "not an own page: " + u);
        Check.that(!SafeUrls.isOwnHost("https://example.com/", ""), "no own URL yet: nothing is own");
    }
}
