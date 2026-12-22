package dev.sweetheart.secondphone;

final class DisplayTextTest {
    static void run() {
        Check.eq("Claude Code (secondphone)", DisplayText.name("Claude Code (secondphone)"), "a plain name stays");
        Check.eq("클로드 코드", DisplayText.name(" 클로드\t코드 "), "blanks become one space");
        Check.eq("one two: x", DisplayText.name("one\r\ntwo: x\u2028\u0085"), "line breaks become spaces");
        Check.eq("abcde", DisplayText.name("a\u202eb\u2066c\u200bd\ufeffe\u061c"), "direction and zero-width characters go");
        Check.eq("ab", DisplayText.name("a\u0000\u001bb\ud800"), "control characters and half a pair go");
        Check.eq("", DisplayText.name("\u3164\u2800\n\u202e"), "a name that shows nothing is empty");
        for (String marks : new String[] {"\ufe0f", "\u034f\u17b4 \udb40\udd00", "\u0301".repeat(63), "\ud834\udd59"}) {
            Check.eq("", DisplayText.name(marks), "marks on nothing are empty");
        }
        Check.eq("e\u0301 \u2764\ufe0f", DisplayText.name("e\u0301 \u2764\ufe0f"), "marks on a character stay");
        Check.eq("", DisplayText.name(null), "null is empty");
        String longName = "x".repeat(DisplayText.MAX_NAME);
        Check.eq(longName, DisplayText.name(longName), "the longest name that fits");
        Check.eq("x".repeat(DisplayText.MAX_NAME - 1) + "…", DisplayText.name(longName + "y"), "a longer one is cut");
        String spaced = DisplayText.name("a ".repeat(100));
        Check.that(spaced.length() <= DisplayText.MAX_NAME && spaced.endsWith("a…"), "blanks count, and none is left before the cut");
        Check.that(DisplayText.isPlainAddress("claude.ai") && DisplayText.isPlainAddress("app://client.example")
                && DisplayText.isPlainAddress("http://[::1]:5000"), "plain addresses");
        for (String bad : new String[] {"", "a b", "a\nb", "a\u202eb", "\uac00.example", "a".repeat(DisplayText.MAX_ADDRESS + 1)}) {
            Check.that(!DisplayText.isPlainAddress(bad), "not a plain address: " + bad.length());
        }
    }
}
