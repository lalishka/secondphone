package dev.sweetheart.secondphone;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Bundle;

/**
 * How setup and `secondphone update` set updates over the cable: adb shell
 * only, checked by Binder UID. No method installs anything; installing over
 * adb is `adb install`, after the computer checked both keys.
 *
 * <ul>
 * <li>mode, arg off|notify|auto: Settings, Updates
 * <li>hub, arg on|off: whether the hub may start this phone's update
 * <li>begin: stop taking screen work for an install over adb, unless a client is busy (ok=false, then)
 * <li>end: take screen work again (the install over adb did not happen)
 * <li>status: mode, hub, version, last_updated_at
 * </ul>
 */
public final class UpdateProvider extends ContentProvider {
    private static final int SHELL_UID = 2000;

    @Override public boolean onCreate() { return true; }

    @Override public Bundle call(String method, String arg, Bundle extras) {
        if (Binder.getCallingUid() != SHELL_UID) throw new SecurityException("adb shell only");
        if (extras != null && !extras.isEmpty()) throw new IllegalArgumentException("No extras");
        Context ctx = getContext();
        long identity = Binder.clearCallingIdentity();
        try {
            Bundle out = new Bundle();
            switch (method == null ? "" : method) {
                case "mode":
                    if (!UpdateRules.mode(arg).equals(arg)) throw new IllegalArgumentException("mode is off, notify or auto");
                    Prefs.setUpdateMode(ctx, arg);
                    if (!UpdateRules.MODE_OFF.equals(arg)) Updater.checkNow(ctx);
                    break;
                case "hub":
                    if (!"on".equals(arg) && !"off".equals(arg)) throw new IllegalArgumentException("hub is on or off");
                    Prefs.setHubUpdates(ctx, "on".equals(arg));
                    ControlClient.pollControl(ctx);
                    break;
                case "begin":
                    requireNoArg(arg);
                    out.putBoolean("ok", !Prefs.isPaused(ctx) && ControlClient.beginUpdate(null, false));
                    return out;
                case "end":
                    requireNoArg(arg);
                    ControlClient.endUpdate();
                    break;
                case "status":
                    requireNoArg(arg);
                    break;
                default:
                    throw new IllegalArgumentException("Expected mode, hub, begin, end or status");
            }
            out.putBoolean("ok", true);
            out.putString("mode", Prefs.updateMode(ctx));
            out.putBoolean("hub", Prefs.hubUpdatesEnabled(ctx));
            out.putString("version", Updater.currentVersion(ctx));
            out.putLong("last_updated_at", ctx.getSharedPreferences(Prefs.PREFS, Context.MODE_PRIVATE)
                    .getLong(Prefs.KEY_UPDATE_LAST_AT, 0L));
            return out;
        } finally {
            Binder.restoreCallingIdentity(identity);
        }
    }

    private static void requireNoArg(String arg) {
        if (arg != null) throw new IllegalArgumentException("No argument");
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
