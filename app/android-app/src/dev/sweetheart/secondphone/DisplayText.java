package dev.sweetheart.secondphone;

/** Names other people chose, made safe to show: one short line of characters that can be seen. */
final class DisplayText {
    /** Like maxClientNameRunes in tsfunnel, which cleans names first; this is the second layer. */
    static final int MAX_NAME = 64;
    /** DNS allows 253; the rest is for a scheme, a port and brackets. */
    static final int MAX_ADDRESS = 300;

    private DisplayText() {
    }

    /**
     * Line breaks and blanks become single spaces; control and formatting
     * characters (text direction and zero-width included) go; what is longer
     * than MAX_NAME characters is cut. Marks show only on a character they
     * belong to, so a name of nothing else is empty.
     */
    static String name(String raw) {
        if (raw == null) return "";
        StringBuilder out = new StringBuilder();
        boolean space = false;
        boolean shows = false;
        int count = 0;
        for (int i = 0; i < raw.length(); ) {
            int c = raw.codePointAt(i);
            i += Character.charCount(c);
            if (isBlank(c)) {
                space = out.length() > 0;
                continue;
            }
            if (isHidden(c)) continue;
            shows |= !isMark(c);
            if (count + (space ? 1 : 0) >= MAX_NAME) {
                out.setLength(out.offsetByCodePoints(out.length(), -1));
                return shows ? out.toString().trim() + "…" : "";
            }
            if (space) {
                out.append(' ');
                count++;
                space = false;
            }
            out.appendCodePoint(c);
            count++;
        }
        return shows ? out.toString() : "";
    }

    /** Whether an address can be shown as it is. One that hides something is not cleaned but refused. */
    static boolean isPlainAddress(String address) {
        if (address.isEmpty() || address.length() > MAX_ADDRESS) return false;
        for (int i = 0; i < address.length(); i++) {
            char c = address.charAt(i);
            if (c <= 0x20 || c >= 0x7f) return false;
        }
        return true;
    }

    private static boolean isBlank(int c) {
        return Character.isWhitespace(c) || Character.isSpaceChar(c) || c == 0x85
                || c == 0x115f || c == 0x1160 || c == 0x2800 || c == 0x3164 || c == 0xffa0 || c == 0x1d159;
    }

    private static boolean isMark(int c) {
        int type = Character.getType(c);
        return type == Character.NON_SPACING_MARK || type == Character.ENCLOSING_MARK || type == Character.COMBINING_SPACING_MARK;
    }

    private static boolean isHidden(int c) {
        switch (Character.getType(c)) {
            case Character.CONTROL:
            case Character.FORMAT:
            case Character.SURROGATE:
            case Character.PRIVATE_USE:
            case Character.UNASSIGNED:
                return true;
            default:
                return c == 0xfffd;
        }
    }
}
