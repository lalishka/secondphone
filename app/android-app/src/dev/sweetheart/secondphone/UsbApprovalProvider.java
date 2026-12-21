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
 * Each answers one string extra, "json", so a client name holding commas or
 * braces cannot be misread from the shell's printout.
 */
public final class UsbApprovalProvider extends ContentProvider {
    private static final int SHELL_UID = 2000;

    interface Control { JSONObject post(JSONObject body) throws Exception; }

    static final Control DEFAULT_CONTROL = ControlClient::usbApproval;
    /** Tests replace this; the app never does. */
    static volatile Control control = DEFAULT_CONTROL;

    @Override public boolean onCreate() { return true; }

    @Override public Bundle call(String method, String arg, Bundle extras) {
        if (Binder.getCallingUid() != SHELL_UID) throw new SecurityException("adb shell only");
        JSONObject body = new JSONObject();
        try {
            if ("arm".equals(method) || "pending".equals(method)) {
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
            } else {
                throw new IllegalArgumentException("Expected arm, pending or approve");
            }
        } catch (org.json.JSONException e) {
            throw new IllegalArgumentException("bad argument");
        }
        long identity = Binder.clearCallingIdentity();
        try {
            JSONObject out;
            if (Prefs.isPaused(getContext())) {
                out = new JSONObject().put("ok", false).put("error", "paused");
            } else {
                // Arming is the owner's Connect a new AI, done from the cable:
                // the one-tap rules all need that window open.
                if ("arm".equals(method) && Prefs.getPairingCode(getContext()).isEmpty()) {
                    Prefs.rotatePairingCode(getContext());
                }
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
