package dev.sweetheart.secondphone;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Bundle;
import org.json.JSONObject;

/**
 * Approval over the USB cable: three adb shell commands, nothing else.
 *
 * Plugging the phone into a computer and tapping "Allow USB debugging" on it
 * is what makes the caller the owner, so only the adb shell (uid 2000) gets
 * in. The app's own uid, a shell the app starts and every other app are
 * refused, and the manifest asks for DUMP, which only the shell holds. A
 * remote AI cannot reach this: it has no adb, and its taps never reach
 * SecondPhone's own screen. The rules are in tsfunnel/usb_approval.go and
 * docs/security.md ("Approval over USB").
 *
 *   arm                          open the pairing window and arm one approval
 *   pending                      the request waiting now: ref, client_name
 *   approve --arg '{"ref":REF,"client_name":NAME}'
 *                                approve that request, if it still is the one
 *                                (one JSON argument: Android 9 and 10 have no
 *                                --extra for content call)
 *
 * Several phones, the first one the hub (tsfunnel/hub.go), also over the cable:
 *
 *   hub_info                     this phone's hub key, address, name, the
 *                                phones it reaches and the hubs pinned here
 *   hub_pin --arg '{"name":N,"key":K,"host":H[,"read_only":true]}'
 *                                accept calls signed by hub key K
 *   hub_unpin --arg '{"name":N}' stop accepting them
 *   hub_add --arg '{"name":N,"host":H[,"key":K][,"self":S]}'
 *                                as the hub, reach the phone at H as N
 *   hub_remove --arg '{"name":N}'
 *
 * Each answers one string extra, "json", so a client name holding commas or
 * braces cannot be misread from the shell's printout.
 */
public final class UsbApprovalProvider extends ContentProvider {
    private static final int SHELL_UID = 2000;

    interface Control { JSONObject post(JSONObject body) throws Exception; }

    static final Control DEFAULT_CONTROL = ControlClient::usbApproval;
    /** Tests replace this; the app never does. */
    static volatile Control control = DEFAULT_CONTROL;

    /** The fields each hub action takes. */
    private static final java.util.Map<String, java.util.Set<String>> HUB_FIELDS = new java.util.HashMap<>();
    static {
        HUB_FIELDS.put("hub_pin", new java.util.HashSet<>(java.util.Arrays.asList("name", "key", "host", "read_only", "self")));
        HUB_FIELDS.put("hub_unpin", java.util.Collections.singleton("name"));
        HUB_FIELDS.put("hub_add", new java.util.HashSet<>(java.util.Arrays.asList("name", "host", "key", "self")));
        HUB_FIELDS.put("hub_remove", java.util.Collections.singleton("name"));
    }

    @Override public boolean onCreate() { return true; }

    @Override public Bundle call(String method, String arg, Bundle extras) {
        if (Binder.getCallingUid() != SHELL_UID) throw new SecurityException("adb shell only");
        JSONObject body = new JSONObject();
        try {
            if ("arm".equals(method) || "pending".equals(method) || "disarm".equals(method)) {
                if (arg != null || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected " + method + " without arguments");
                }
                body.put("action", method);
            } else if ("approve".equals(method)) {
                JSONObject named = null;
                try {
                    if (arg != null && arg.length() <= 1024) named = new JSONObject(arg);
                } catch (org.json.JSONException ignored) {
                }
                String ref = named == null ? "" : named.optString("ref", "");
                String name = named == null ? "" : named.optString("client_name", "");
                if (ref.isEmpty() || name.isEmpty() || named.length() != 2 || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected approve with {ref, client_name}");
                }
                body.put("action", "approve").put("ref", ref).put("client_name", name);
            } else if ("hub_info".equals(method)) {
                if (arg != null || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected hub_info without arguments");
                }
                body.put("action", method);
            } else if (HUB_FIELDS.containsKey(method)) {
                JSONObject named = null;
                try {
                    if (arg != null && arg.length() <= 1024) named = new JSONObject(arg);
                } catch (org.json.JSONException ignored) {
                }
                if (named == null || named.optString("name", "").isEmpty() || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected " + method + " with a JSON argument that has a name");
                }
                java.util.Iterator<String> keys = named.keys();
                while (keys.hasNext()) {
                    String k = keys.next();
                    if (!HUB_FIELDS.get(method).contains(k)) throw new IllegalArgumentException("Unexpected " + k);
                    body.put(k, named.get(k));
                }
                body.put("action", method);
            } else {
                throw new IllegalArgumentException("Expected arm, pending, approve, disarm or a hub_ action");
            }
        } catch (org.json.JSONException e) {
            throw new IllegalArgumentException("bad argument");
        }
        long identity = Binder.clearCallingIdentity();
        try {
            JSONObject out;
            // Looking and taking access away work while paused; adding does not.
            boolean removes = "hub_info".equals(method) || "hub_unpin".equals(method) || "hub_remove".equals(method)
                    || "disarm".equals(method);
            if (Prefs.isPaused(getContext()) && !removes) {
                out = new JSONObject().put("ok", false).put("error", "paused");
            } else {
                // Arming is the owner's Connect a new AI, done from the cable:
                // the one-tap rules all need that window open.
                // It stays open as long as the arm (usbArmTTL in tsfunnel/usb_approval.go).
                if ("arm".equals(method)) Prefs.keepPairingOpen(getContext(), Prefs.USB_PAIRING_WINDOW_MS);
                if ("disarm".equals(method)) Prefs.closePairing(getContext());
                out = control.post(body);
                out.remove("http_status");
                if (out.optBoolean("approved", false)) BridgeState.update(bs -> bs.phoneApproval = null);
            }
            Bundle result = new Bundle();
            result.putString("json", out.toString());
            return result;
        } catch (Exception e) {
            Bundle result = new Bundle();
            result.putString("json", "{\"ok\":false,\"error\":\"unreachable\"}");
            return result;
        } finally {
            Binder.restoreCallingIdentity(identity);
        }
    }

    @Override public String getType(Uri uri) { return null; }
    @Override public Cursor query(Uri uri, String[] columns, String where, String[] args, String order) {
        throw new UnsupportedOperationException();
    }
    @Override public Uri insert(Uri uri, ContentValues values) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri uri, String where, String[] args) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri uri, ContentValues values, String where, String[] args) {
        throw new UnsupportedOperationException();
    }
}
