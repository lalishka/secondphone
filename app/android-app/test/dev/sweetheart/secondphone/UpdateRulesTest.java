package dev.sweetheart.secondphone;

final class UpdateRulesTest {
    static void run() {
        String[] modes = {"off", "notify", "auto"};
        for (int from = 0; from < 3; from++) {
            for (int to = 0; to < 3; to++) Check.eq(to > from, UpdateRules.looser(modes[from], modes[to]), modes[from] + " to " + modes[to]);
        }
        Check.eq("E8:7B:2D:11", UpdateRules.fingerprint("e87b2d11"), "a fingerprint the way the README writes it");
        Check.eq(95, UpdateRules.fingerprint(UpdateRules.RELEASE_CERT).length(), "32 bytes, colons between them");
        Check.eq("", UpdateRules.fingerprint(""), "no certificate");
        Check.eq("", UpdateRules.fingerprint("e87"), "half a byte is not a fingerprint");
        Check.eq("", UpdateRules.fingerprint("zz"), "not hex");
        String tag = UpdateRules.RELEASES + "/tag/";
        Check.eq("0.8.0", UpdateRules.versionOfRelease(tag + "v0.8.0"), "the version GitHub redirected to");
        Check.eq("10.20.30", UpdateRules.versionOfRelease(tag + "v10.20.30"), "versions with more digits");
        String[] notAReleasePage = {
            null, "", UpdateRules.RELEASES, tag + "0.8.0", tag + "v0.8", tag + "v0.8.0-beta", tag + "v0.8.0/../../x",
            tag + "v0.8.0?x", tag + "v0.8.0\n", tag + "v9999999.0.0",
            "http://github.com/sweetheart-dev/secondphone/releases/tag/v0.8.0",
            "https://github.com/evil/droidpod/releases/tag/v0.8.0",
            "https://github.com.evil.example/sweetheart-dev/secondphone/releases/tag/v0.8.0",
            "https://evil.example/?u=" + tag + "v0.8.0",
        };
        for (String u : notAReleasePage) Check.eq("", UpdateRules.versionOfRelease(u), "not a release page: " + u);

        Check.that(UpdateRules.newer("0.8.0", "0.7.19"), "0.8.0 is newer than 0.7.19");
        Check.that(UpdateRules.newer("0.7.20", "0.7.9"), "parts are numbers, not text");
        Check.that(UpdateRules.newer("1.0.0", "0.99.99"), "the first part counts most");
        Check.that(!UpdateRules.newer("0.7.19", "0.7.19"), "the same version is not newer");
        Check.that(!UpdateRules.newer("0.7.18", "0.7.19"), "an older one is not newer");
        for (String odd : new String[] {null, "", "x", "0.8", "0.8.0.1", "v0.8.0"}) {
            Check.that(!UpdateRules.newer(odd, "0.7.19"), "unreadable is never newer: " + odd);
            Check.that(!UpdateRules.newer("0.8.0", odd), "nothing is newer than the unreadable: " + odd);
        }

        Check.that(UpdateRules.isDebugSubject("CN=DroidPod Debug,O=DroidPod,C=US"), "the key build.sh makes is a debug key");
        Check.that(UpdateRules.isDebugSubject("C=US, O=Android, CN=Android Debug"), "so is Android Studio's");
        for (String own : new String[] {null, "", "CN=SecondPhone", "CN=Jane,O=DroidPod Debug", "CN=Not DroidPod Debug"}) {
            Check.that(!UpdateRules.isDebugSubject(own), "not a debug key: " + own);
        }

        Check.eq("secondphone-v0.8.0.apk", UpdateRules.apkName("0.8.0", new String[] {"arm64-v8a", "armeabi-v7a"}),
                "a 64-bit phone gets the 64-bit file");
        Check.eq("secondphone-v0.8.0-armeabi-v7a.apk", UpdateRules.apkName("0.8.0", new String[] {"armeabi-v7a", "armeabi"}),
                "a 32-bit phone gets the 32-bit file");
        Check.eq("", UpdateRules.apkName("0.8.0", new String[] {"x86_64"}), "no file for other processors");
        Check.eq("https://github.com/sweetheart-dev/secondphone/releases/download/v0.8.0/secondphone-approval.json",
                UpdateRules.downloadUrl("0.8.0", UpdateRules.APPROVAL_FILE), "where a release's files are");
        Check.eq(UpdateRules.MODE_OFF, UpdateRules.mode(null), "no mode is off");
        Check.eq(UpdateRules.MODE_OFF, UpdateRules.mode("AUTO"), "an unknown mode is off");
        Check.eq(UpdateRules.MODE_AUTO, UpdateRules.mode("auto"), "auto");
        Check.eq(UpdateRules.MODE_NOTIFY, UpdateRules.mode("notify"), "notify");
    }
}
