package dev.sweetheart.secondphone;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * What an update is, worked out without touching Android: where releases
 * live, which one is newer, which file fits the phone, and what the result
 * codes are called. {@link Updater} does the downloading and installing.
 *
 * <p>Every address here is a constant or is built from a version that passed
 * {@link #versionOfRelease}. Nothing a remote client, an intent or the server
 * sends may become part of one.
 */
final class UpdateRules {
    private UpdateRules() {
    }

    static final String RELEASES = "https://github.com/sweetheart-dev/secondphone/releases";
    /** Redirects to the latest release that is neither a draft nor a pre-release. Unlike GitHub's API, it has no hourly limit per address. */
    static final String LATEST = RELEASES + "/latest";
    /**
     * The owner's approval of a release ("key 2"), signed on the owner's Mac
     * and never in CI. Nothing is installed without one: docs/updates.md.
     */
    static final String APPROVAL_FILE = "secondphone-approval.json";
    /** What every approval signature starts with, so a signature made for anything else never fits. lib/approval.js has the same. */
    static final String APPROVAL_DOMAIN = "secondphone-approval-v1\n";
    /**
     * Keys that may approve a release: id, raw Ed25519 public key in base64.
     * lib/approval.js pins the same (test/approval.test.js compares). A new key
     * arrives in an update approved by a key here; a key taken off never returns.
     */
    static final String[][] APPROVAL_KEYS = {
        {"k1", "VoZ8hLwh8vLrMkvrGBqBIYEGu+OWKLlG7L+X86FaSw4="},
    };

    /**
     * SHA-256 of the certificate SecondPhone's releases are signed with. Android
     * refuses an update signed with any other key than the installed app's, so
     * a copy with another certificate cannot be updated from the releases.
     */
    static final String RELEASE_CERT = "e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923";

    /**
     * A SHA-256 certificate fingerprint the way the README and the install
     * page write it: upper case, a colon between bytes. "" when hex is not
     * whole bytes of hex.
     */
    static String fingerprint(String hex) {
        if (hex == null || hex.isEmpty() || hex.length() % 2 != 0 || !hex.matches("[0-9a-fA-F]+")) return "";
        StringBuilder out = new StringBuilder(hex.length() * 3 / 2);
        for (int i = 0; i < hex.length(); i += 2) {
            if (i > 0) out.append(':');
            out.append(hex, i, i + 2);
        }
        return out.toString().toUpperCase(java.util.Locale.ROOT);
    }

    /**
     * Whether a signing certificate's subject is a debug key's: the one build.sh
     * makes when it gets no key, or Android Studio's.
     */
    static boolean isDebugSubject(String subject) {
        if (subject == null) return false;
        for (String part : subject.split(",")) {
            String p = part.trim();
            if (p.equals("CN=DroidPod Debug") || p.equals("CN=Android Debug")) return true;
        }
        return false;
    }

    // What an update is doing, as BridgeState.updatePhase and phone_status.update.state say it.
    static final String IDLE = "idle";
    static final String DOWNLOADING = "downloading";
    static final String INSTALLING = "installing";
    /** Android wants the user to confirm in a window of its own. */
    static final String CONFIRM = "waiting_for_confirmation";

    // How the phone takes updates (Settings, Updates).
    /** Never asks GitHub. The default of a fresh install, so that nothing leaves the phone unasked. */
    static final String MODE_OFF = "off";
    /** Tells the owner, who installs with a tap. */
    static final String MODE_NOTIFY = "notify";
    /** Installs by itself when the phone is idle; what setup turns on. */
    static final String MODE_AUTO = "auto";

    static String mode(String raw) {
        return MODE_AUTO.equals(raw) || MODE_NOTIFY.equals(raw) ? raw : MODE_OFF;
    }

    /** Whether going from one mode to the other lets the app update itself more: off, tell me first, automatic. */
    static boolean looser(String from, String to) {
        return !from.equals(to) && (MODE_AUTO.equals(to) || MODE_OFF.equals(from));
    }

    // Why an update cannot start.
    static final String NOT_OFFICIAL = "update_not_official";
    static final String AGENTS_OFF = "update_agents_off";
    static final String PERMISSION_MISSING = "update_permission_missing";
    static final String RUNNING = "update_running";

    // Why a check or an update failed.
    static final String CHECK_FAILED = "update_check_failed";
    static final String DOWNLOAD_FAILED = "update_download_failed";
    static final String NO_APK = "update_no_apk";
    static final String VERIFY_FAILED = "update_verify_failed";
    static final String STORAGE_FULL = "update_storage_full";
    static final String DECLINED = "update_declined";
    static final String CANCELLED = "update_cancelled";
    static final String INSTALL_FAILED = "update_install_failed";
    /** The release has no valid approval from the owner, or it was halted or has expired. */
    static final String NOT_APPROVED = "update_not_approved";
    /** A client holds the screen or a script or approval is waiting: try later. */
    static final String BUSY = "update_busy";

    private static final Pattern VERSION = Pattern.compile("(\\d{1,6})\\.(\\d{1,6})\\.(\\d{1,6})");
    private static final Pattern RELEASE_PAGE =
            Pattern.compile(Pattern.quote(RELEASES + "/tag/v") + "(" + VERSION.pattern() + ")");

    /** The version of the release page GitHub redirected to, or "" when it is anything else. */
    static String versionOfRelease(String location) {
        Matcher m = location == null ? null : RELEASE_PAGE.matcher(location);
        return m != null && m.matches() ? m.group(1) : "";
    }

    /** Whether candidate is a later version than current. False when either is not a plain x.y.z. */
    static boolean newer(String candidate, String current) {
        Matcher a = VERSION.matcher(candidate == null ? "" : candidate);
        Matcher b = VERSION.matcher(current == null ? "" : current);
        if (!a.matches() || !b.matches()) return false;
        for (int i = 1; i <= 3; i++) {
            int diff = Integer.compare(Integer.parseInt(a.group(i)), Integer.parseInt(b.group(i)));
            if (diff != 0) return diff > 0;
        }
        return false;
    }

    /** The APK of a release for a phone with these ABIs, best first, or "" when there is none. */
    static String apkName(String version, String[] abis) {
        for (String abi : abis) {
            if ("arm64-v8a".equals(abi)) return "secondphone-v" + version + ".apk";
            if ("armeabi-v7a".equals(abi)) return "secondphone-v" + version + "-armeabi-v7a.apk";
        }
        return "";
    }

    static String downloadUrl(String version, String file) {
        return RELEASES + "/download/v" + version + "/" + file;
    }
}
