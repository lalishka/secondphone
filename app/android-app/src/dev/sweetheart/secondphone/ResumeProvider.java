package dev.sweetheart.secondphone;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Bundle;

/** secondphone pause and resume over adb: two methods without arguments, for the adb shell only. */
public final class ResumeProvider extends ContentProvider {
    private static final int SHELL_UID = 2000;

    @Override public boolean onCreate() { return true; }

    @Override public Bundle call(String method, String arg, Bundle extras) {
        if (Binder.getCallingUid() != SHELL_UID) throw new SecurityException("adb shell only");
        boolean pause = "pause".equals(method);
        if (!(pause || "resume".equals(method)) || arg != null || (extras != null && !extras.isEmpty())) {
            throw new IllegalArgumentException("Expected pause or resume without arguments");
        }
        long identity = Binder.clearCallingIdentity();
        try {
            if (pause) BridgeService.setPaused(getContext(), true);
            else BridgeService.resume(getContext(), "adb");
            Bundle result = new Bundle();
            result.putBoolean("ok", Prefs.isPaused(getContext()) == pause);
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
