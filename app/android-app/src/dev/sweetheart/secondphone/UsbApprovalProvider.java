package dev.sweetheart.secondphone;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Bundle;
import org.json.JSONObject;

/**
 * Approval over the USB cable, for the adb shell and nothing else.
 *
 * Plugging the phone into a computer and tapping "Allow USB debugging" on it
 * is what makes the caller the owner, so only the adb shell (uid 2000) gets
 * in. The app's own uid, a shell the app starts and every other app are
 * refused, and the manifest asks for DUMP, which only the shell holds. A
 * remote AI cannot reach this: it has no adb, and its taps never reach
 * SecondPhone's own screen. The rules are in tsfunnel/usb_approval.go and
 * docs/security.md ("Approval over USB").
 *
 *   arm --arg '{"ticket":SHA256}' arm one approval for the browser that
 *                                claims the ticket (it does not open the
 *                                pairing window)
 *   pending                      the request waiting now: ref, client_name,
 *                                bound (parked from that browser)
 *   approve --arg '{"ref":REF}'  approve that request, if it is the bound one
 *                                (one JSON argument: Android 8 through 10 have no
 *                                --extra for content call; an older CLI's
 *                                client_name is accepted and dropped)
 *   disarm                       end the arm early
 *   by_ai [--arg on|off]         whether a connected AI may approve and revoke
 *                                connections (tsfunnel/connections.go); with
 *                                no argument it only says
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
 *   hub_rename --arg '{"name":N,"to":M}'
 *                                call N by M here: this phone, a phone it
 *                                reaches, or a hub pinned on it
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
        HUB_FIELDS.put("hub_rename", new java.util.HashSet<>(java.util.Arrays.asList("name", "to")));
    }

    @Override public boolean onCreate() { return true; }

    @Override public Bundle call(String method, String arg, Bundle extras) {
        if (Binder.getCallingUid() != SHELL_UID) throw new SecurityException("adb shell only");
        if ("by_ai".equals(method)) return byAi(arg, extras);
        JSONObject body = new JSONObject();
        try {
            if ("arm".equals(method)) {
                JSONObject named = null;
                try {
                    if (arg != null && arg.length() <= 256) named = new JSONObject(arg);
                } catch (org.json.JSONException ignored) {
                }
                String ticket = named == null ? "" : named.optString("ticket", "");
                if (named == null || named.length() != 1 || !ticket.matches("[0-9a-f]{64}")
                        || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected arm with {ticket}");
                }
                body.put("action", "arm").put("ticket", ticket);
            } else if ("pending".equals(method) || "disarm".equals(method)) {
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
                int fields = named == null ? 0 : named.length() - (named.has("client_name") ? 1 : 0);
                if (ref.isEmpty() || fields != 1 || (extras != null && !extras.isEmpty())) {
                    throw new IllegalArgumentException("Expected approve with {ref}");
                }
                body.put("action", "approve").put("ref", ref);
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
                // Arming does not open the pairing window: only the browser
                // that claims the ticket may ask (tsfunnel/usb_approval.go).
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

    /** The owner's switch. The app keeps it, so it also works while paused or while tsfunnel starts. */
    private Bundle byAi(String arg, Bundle extras) {
        if ((arg != null && !"on".equals(arg) && !"off".equals(arg)) || (extras != null && !extras.isEmpty())) {
            throw new IllegalArgumentException("by_ai is on or off");
        }
        long identity = Binder.clearCallingIdentity();
        try {
            boolean saved = arg == null || Prefs.setAgentConnections(getContext(), "on".equals(arg));
            Bundle result = new Bundle();
            result.putString("json", (saved ? "{\"ok\":true" : "{\"ok\":false,\"error\":\"persist_failed\"") + ",\"by_ai\":" + Prefs.agentConnectionsEnabled(getContext()) + "}");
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
