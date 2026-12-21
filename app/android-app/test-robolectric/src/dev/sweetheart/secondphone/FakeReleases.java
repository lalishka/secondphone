package dev.sweetheart.secondphone;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.MessageDigest;
import java.security.Signature;
import java.util.Base64;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** GitHub's side of an update. A new one has no release at all and answers nothing. */
final class FakeReleases implements Updater.Net {
    /** What the address of the latest release redirects to; null when GitHub cannot be reached. */
    String location;
    /** The files of the releases, by address. */
    final Map<String, byte[]> files = new HashMap<>();
    /** Every address that was asked for. */
    final List<String> asked = new ArrayList<>();
    /** Runs while the app waits to hear which release is the latest. */
    Runnable whileAsked = () -> { };
    /** Runs while the APK is being sent, after its first bytes. */
    Runnable midway = () -> { };
    /** Runs once the APK has been sent and stored. */
    Runnable afterwards = () -> { };
    /** The version code the owner approves with the next publish. */
    long versionCode;
    /** Approval serials, which only go up, like release-approve.mjs makes them. */
    long serial = 1000;
    /** The owner's key 2 in these tests; {@link #keys} is what the app pins for them. */
    static final KeyPair OWNER = keyPair();
    static final String[][] KEYS = {{"t1", raw(OWNER)}};

    /** Publishes a release the way the release workflow does, and the owner approves it. */
    void publish(String version, byte[] apk) {
        location = UpdateRules.RELEASES + "/tag/v" + version;
        String name = "secondphone-v" + version + ".apk";
        files.put(UpdateRules.downloadUrl(version, name), apk);
        approve(version, sha256(apk), false, 0L);
    }

    /** Signs and publishes an approval of version: halted or not, installable notBeforeSec on. */
    void approve(String version, String apkSha, boolean halt, long notBeforeSec) {
        files.put(UpdateRules.downloadUrl(version, UpdateRules.APPROVAL_FILE),
                approval(OWNER, "t1", payload(version, apkSha, halt, notBeforeSec, ++serial)));
    }

    String payload(String version, String apkSha, boolean halt, long notBeforeSec, long serialNo) {
        return "{\"format\":1,\"package\":\"dev.sweetheart.secondphone\",\"serial\":" + serialNo
                + ",\"version\":\"" + version + "\",\"version_code\":" + versionCode
                + ",\"apk\":{\"arm64-v8a\":\"" + apkSha + "\"},\"npm\":\"" + version + "\",\"approved_at\":1"
                + ",\"not_before\":" + Math.max(1L, notBeforeSec) + ",\"expires\":4000000000,\"halt\":" + halt
                + ",\"notes\":[\"Faster.\",\"Safer.\",\"Smaller.\"]}";
    }

    static byte[] approval(KeyPair key, String id, String payload) {
        try {
            byte[] p = payload.getBytes(StandardCharsets.UTF_8);
            Signature s = Signature.getInstance("Ed25519");
            s.initSign(key.getPrivate());
            s.update(UpdateRules.APPROVAL_DOMAIN.getBytes(StandardCharsets.UTF_8));
            s.update(p);
            Base64.Encoder b64 = Base64.getEncoder();
            return ("{\"format\":1,\"key\":\"" + id + "\",\"payload\":\"" + b64.encodeToString(p)
                    + "\",\"signature\":\"" + b64.encodeToString(s.sign()) + "\"}").getBytes(StandardCharsets.UTF_8);
        } catch (Exception e) {
            throw new RuntimeException(e);
        }
    }

    static KeyPair keyPair() {
        try {
            return KeyPairGenerator.getInstance("Ed25519").generateKeyPair();
        } catch (Exception e) {
            throw new RuntimeException(e);
        }
    }

    static String raw(KeyPair kp) {
        byte[] enc = kp.getPublic().getEncoded();
        return Base64.getEncoder().encodeToString(java.util.Arrays.copyOfRange(enc, enc.length - 32, enc.length));
    }

    @Override
    public synchronized String latestRelease() throws IOException {
        asked.add(UpdateRules.LATEST);
        whileAsked.run();
        if (location == null) throw new IOException("offline");
        return location;
    }

    @Override
    public synchronized Updater.Download open(String url) {
        asked.add(url);
        byte[] body = files.get(url);
        if (body == null) return null;
        if (!url.endsWith(".apk")) return new Updater.Download(new ByteArrayInputStream(body), body.length, () -> { });
        InputStream in = new InputStream() {
            private int at;

            @Override
            public int read() {
                throw new UnsupportedOperationException();
            }

            @Override
            public int read(byte[] into, int from, int length) {
                if (at == body.length) return -1;
                if (at > 0) midway.run();
                int n = Math.min(Math.min(length, body.length - at), body.length / 2);
                System.arraycopy(body, at, into, from, n);
                at += n;
                return n;
            }
        };
        return new Updater.Download(in, body.length, () -> afterwards.run());
    }

    static String sha256(byte[] bytes) {
        try {
            StringBuilder out = new StringBuilder();
            for (byte b : MessageDigest.getInstance("SHA-256").digest(bytes)) out.append(String.format("%02x", b));
            return out.toString();
        } catch (Exception e) {
            throw new RuntimeException(e);
        }
    }
}
