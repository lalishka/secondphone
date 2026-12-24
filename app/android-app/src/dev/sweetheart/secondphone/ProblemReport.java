package dev.sweetheart.secondphone;

import java.io.UnsupportedEncodingException;
import java.net.URLEncoder;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * The text of a problem report: the fields of .github/ISSUE_TEMPLATE/bug_report.yml that the app can fill in.
 * The owner reads and edits it, and posts it on GitHub by hand; the app sends nothing.
 *
 * <p>Everybody can read such a post, so the app itself puts in only its version, the phone's model, the Android
 * version and names from fixed lists: an error code ({@link #knownName}), and for a crash the kind of error and
 * the place in our own code ({@link #crash}). Never a message, an address, a code, the name of an AI or another
 * app, or anything from the screen. Plain Java, so it runs in the JVM tests.
 */
final class ProblemReport {
    static final String REPOSITORY = "https://github.com/sweetheart-dev/secondphone";
    static final String PRIVATE_REPORT = REPOSITORY + "/security/advisories/new";
    /** GitHub refuses an address of about 8,000 characters; a letter that is not ASCII takes up to 12 of them. */
    static final int MAX_URL = 7000;
    private static final int MAX_CAUSES = 8;
    private static final String OWN = "dev.sweetheart.secondphone.";

    /** What an address, a code or a password looks like. Only a hint: nobody can tell for sure from outside. */
    private static final Pattern PRIVATE = Pattern.compile(
            "://|\\bwww\\.|\\.log8\\.kr"
            // Only from where a word starts, or a long word is read again from each of its letters.
            + "|(?<![\\w.+-])[\\w.+-]++@[\\w-]+\\.\\w"
            + "|\\b\\d{1,3}(?:\\.\\d{1,3}){3}\\b"
            + "|\\b[0-9a-f]{1,4}(?::[0-9a-f]{0,4}){3}"
            + "|(?<![\\w:])::[0-9a-f]{1,4}(?!\\w)"
            + "|(?<![\\w:])[0-9a-f]{1,4}(?::[0-9a-f]{1,4}){0,6}::"
            // Our own tokens (tsfunnel's tokens.go), which by chance may hold no digit.
            + "|\\b[ar]t_[\\w-]{20,}"
            + "|(?<!\\d)\\d{3}[ -]?\\d{3}(?!\\d)"
            + "|(?<!\\d)\\d{2,3}[ -]?\\d{3,4}[ -]?\\d{4}(?!\\d)"
            // A token: long, with both letters and digits in it.
            + "|(?<![\\w-])(?=[\\w-]*\\d)(?=[\\w-]*[A-Za-z])[\\w-]{20,}",
            Pattern.CASE_INSENSITIVE);

    String what = "";
    String steps = "";
    String version = "";
    String device = "";
    String error = "";

    /** The name if it is on the list, else "". The list is res/raw/error_codes.txt, which tsfunnel's tests keep. */
    static String knownName(String name, Set<String> known) {
        return name != null && known.contains(name) ? name : "";
    }

    /** What went wrong and where in our own code, such as "NullPointerException at MainUi.render:120". */
    static String crash(Throwable t) {
        String kind = "";
        String place = "";
        for (int i = 0; t != null && i < MAX_CAUSES; i++, t = t.getCause()) {
            // The innermost cause is the error itself; what is around it only passed it on.
            kind = simpleName(t.getClass().getName());
            for (StackTraceElement at : t.getStackTrace()) {
                if (!at.getClassName().startsWith(OWN)) continue;
                place = " at " + simpleName(at.getClassName()) + "." + at.getMethodName()
                        + (at.getLineNumber() > 0 ? ":" + at.getLineNumber() : "");
                break;
            }
        }
        return kind + place;
    }

    private static String simpleName(String className) {
        return className.substring(className.lastIndexOf('.') + 1);
    }

    /** The model as the maker wrote it (never the name the owner gave the phone) and the Android version. */
    static String device(String model, String android) {
        String plain = model == null ? "" : model.replaceAll("[^A-Za-z0-9 ()_+-]", "").trim();
        if (plain.length() > 40) plain = plain.substring(0, 40);
        return (plain.isEmpty() ? "" : plain + ", ") + "Android " + android;
    }

    static boolean looksPrivate(String text) {
        try {
            return PRIVATE.matcher(text).find();
        } catch (StackOverflowError e) {
            // Android gives up on some very long texts. Nobody has checked this one, so the owner is asked to.
            return true;
        }
    }

    /** Whether something has to be left out of {@link #url}. */
    boolean tooLong() {
        return address(true).length() > MAX_URL;
    }

    /** GitHub's form with these fields filled in. What does not fit is left out, the owner's own text first. */
    String url() {
        String all = address(true);
        if (all.length() <= MAX_URL) return all;
        String some = address(false);
        return some.length() <= MAX_URL ? some : address();
    }

    private String address(boolean ownText) {
        return ownText
                ? address("what", what, "steps", steps, "version", version, "device", device, "error", error)
                : address("version", version, "device", device, "error", error);
    }

    private static String address(String... fields) {
        StringBuilder out = new StringBuilder(REPOSITORY).append("/issues/new?template=bug_report.yml");
        for (int i = 0; i < fields.length; i += 2) {
            String value = fields[i + 1].trim();
            if (!value.isEmpty()) out.append('&').append(fields[i]).append('=').append(encode(value));
        }
        return out.toString();
    }

    private static String encode(String s) {
        try {
            return URLEncoder.encode(s, "UTF-8").replace("+", "%20");
        } catch (UnsupportedEncodingException e) {
            throw new IllegalStateException(e);
        }
    }

    /** All of it as plain text, to paste. The headings are the form's. */
    String text() {
        StringBuilder out = new StringBuilder();
        String[] fields = {"What happened?", what, "Steps to reproduce", steps, "SecondPhone version", version,
            "Phone model and Android version", device, "Last error name", error};
        for (int i = 0; i < fields.length; i += 2) {
            String value = fields[i + 1].trim();
            if (!value.isEmpty()) out.append("### ").append(fields[i]).append('\n').append(value).append("\n\n");
        }
        return out.toString().trim();
    }
}
