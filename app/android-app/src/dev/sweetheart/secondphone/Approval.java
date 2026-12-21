package dev.sweetheart.secondphone;

import android.util.Base64;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The owner's approval of one release, read from secondphone-approval.json
 * (lib/approval.js reads it the same way). A release is installed by any path
 * only while an approval for it holds: signed by a pinned key, for this
 * package, not halted and not expired.
 */
final class Approval {
    static final int MAX_BYTES = 16 * 1024;
    private static final Pattern VERSION = Pattern.compile("\\d{1,6}\\.\\d{1,6}\\.\\d{1,6}");
    private static final Pattern HEX64 = Pattern.compile("[0-9a-f]{64}");

    final String key;
    final long serial;
    final String version;
    final long versionCode;
    /** SHA-256 of the APK for this phone's ABI. */
    final String apkSha256;
    final String abi;
    final long notBeforeMs;
    final long expiresMs;
    final boolean halt;
    final List<String> notes;
    /** SHA-256 of the signed payload: one serial, one content. */
    final String payloadSha256;

    private Approval(String key, JSONObject p, String abi, String payloadSha256) throws JSONException {
        this.key = key;
        serial = p.getLong("serial");
        version = p.getString("version");
        versionCode = p.getLong("version_code");
        this.abi = abi;
        apkSha256 = p.getJSONObject("apk").getString(abi);
        notBeforeMs = p.getLong("not_before") * 1000L;
        expiresMs = p.getLong("expires") * 1000L;
        halt = p.getBoolean("halt");
        List<String> n = new ArrayList<>();
        JSONArray a = p.getJSONArray("notes");
        for (int i = 0; i < a.length(); i++) n.add(a.getString(i));
        notes = Collections.unmodifiableList(n);
        this.payloadSha256 = payloadSha256;
    }

    static final class Invalid extends Exception {
        Invalid(String why) {
            super(why);
        }
    }

    /**
     * Checks the signature first and only then reads the payload. keys are
     * {id, base64 raw public key} pairs; abis are the phone's, best first.
     */
    static Approval read(byte[] file, String[][] keys, String[] abis) throws Invalid {
        if (file == null || file.length > MAX_BYTES) throw new Invalid("size");
        try {
            JSONObject outer = new JSONObject(new String(file, StandardCharsets.UTF_8));
            if (outer.optInt("format") != 1) throw new Invalid("format");
            String id = outer.getString("key");
            String pub = null;
            for (String[] k : keys) if (k[0].equals(id)) pub = k[1];
            if (pub == null) throw new Invalid("unknown key");
            byte[] payload = Base64.decode(outer.getString("payload"), Base64.NO_WRAP);
            byte[] sig = Base64.decode(outer.getString("signature"), Base64.NO_WRAP);
            byte[] domain = UpdateRules.APPROVAL_DOMAIN.getBytes(StandardCharsets.UTF_8);
            byte[] signed = new byte[domain.length + payload.length];
            System.arraycopy(domain, 0, signed, 0, domain.length);
            System.arraycopy(payload, 0, signed, domain.length, payload.length);
            if (!Ed25519.verify(Base64.decode(pub, Base64.NO_WRAP), signed, sig)) throw new Invalid("signature");

            JSONObject p = new JSONObject(new String(payload, StandardCharsets.UTF_8));
            if (p.optInt("format") != 1 || !"dev.sweetheart.secondphone".equals(p.optString("package"))) throw new Invalid("package");
            if (!VERSION.matcher(p.optString("version")).matches()) throw new Invalid("version");
            for (String f : new String[] {"serial", "version_code", "not_before", "expires"}) {
                if (!(p.opt(f) instanceof Integer || p.opt(f) instanceof Long) || p.getLong(f) <= 0) throw new Invalid(f);
            }
            if (!(p.opt("halt") instanceof Boolean)) throw new Invalid("halt");
            JSONArray notes = p.optJSONArray("notes");
            if (notes == null || notes.length() > 3) throw new Invalid("notes");
            for (int i = 0; i < notes.length(); i++) {
                if (!(notes.opt(i) instanceof String) || notes.getString(i).length() > 200) throw new Invalid("notes");
            }
            JSONObject apk = p.optJSONObject("apk");
            if (apk == null) throw new Invalid("apk");
            String abi = null;
            for (String a : abis) {
                if (apk.has(a)) {
                    abi = a;
                    break;
                }
            }
            if (abi == null) throw new Invalid("no apk for this phone");
            if (!HEX64.matcher(apk.optString(abi)).matches()) throw new Invalid("apk");
            return new Approval(id, p, abi, hex(MessageDigest.getInstance("SHA-256").digest(payload)));
        } catch (Invalid e) {
            throw e;
        } catch (Exception e) {
            // JSON, base64 and the like: the class name only.
            throw new Invalid(e.getClass().getSimpleName());
        }
    }

    /** Whether this approval lets its release be installed at nowMs: neither halted nor expired. */
    boolean holds(long nowMs) {
        return !halt && nowMs < expiresMs;
    }

    private static String hex(byte[] bytes) {
        StringBuilder sb = new StringBuilder(bytes.length * 2);
        for (byte b : bytes) sb.append(String.format("%02x", b));
        return sb.toString();
    }
}
