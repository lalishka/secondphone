package dev.sweetheart.secondphone;

import android.app.ActivityManager;
import android.content.Context;
import android.os.Build;

/**
 * What can stop the app in the background besides battery optimization. Android lets only the owner or the adb
 * shell change either one; setup and update do it over the cable (lib/background.js).
 */
final class BackgroundLimits {
    private BackgroundLimits() {}

    /** Settings, Apps, SecondPhone, Battery: Restricted. It stops a phone in use, so Home warns of it. */
    static boolean restricted(Context ctx) {
        if (Build.VERSION.SDK_INT < 28) return false;
        ActivityManager am = (ActivityManager) ctx.getSystemService(Context.ACTIVITY_SERVICE);
        return am != null && am.isBackgroundRestricted();
    }

    /**
     * Android 12 and newer pause an app nobody has used for months, and take its permissions: "off" where that is
     * switched off for SecondPhone, "exempt" where Android passes over it anyway, "" on older
     * versions. "unknown" is the rest: it can happen, unless Android passes over SecondPhone for a reason it does not
     * tell, such as having installed an app itself (its own update).
     *
     * <p>Android passes over every app whose accessibility service or notification access is on (HibernationPolicy
     * and ServiceLiveData in its PermissionController). The app's own answer, isAutoRevokeWhitelisted, knows only
     * the switch and stays false then, while Settings shows that switch off and greyed out. So Home does not speak
     * of it: with a service on nothing happens, and with none on it already asks for them.
     */
    static String pauseIfUnused(Context ctx, boolean serviceOn) {
        if (Build.VERSION.SDK_INT < 31) return "";
        if (ctx.getPackageManager().isAutoRevokeWhitelisted()) return "off";
        return serviceOn ? "exempt" : "unknown";
    }
}
