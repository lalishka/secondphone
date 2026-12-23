package dev.sweetheart.secondphone;

import java.util.ArrayList;
import java.util.List;

/**
 * What phone_status lists under issues: each permission or setup check that
 * needs the user, with what they have to do about it. Nothing here touches
 * Android; the service asks Android for the flags.
 */
final class StatusIssues {
    private StatusIssues() {
    }

    static final class Issue {
        final String code;
        final String userAction;

        private Issue(String code, String userAction) {
            this.code = code;
            this.userAction = userAction;
        }
    }

    /** @param nowSeconds the wall clock, in seconds since the epoch */
    static List<Issue> collect(
            BridgeState st,
            boolean accessibilityEnabled,
            boolean notifListenerEnabled,
            boolean notifListenerGranted,
            boolean batteryOptIgnored,
            boolean postNotifsGranted,
            long nowSeconds) {
        return collect(st, accessibilityEnabled, notifListenerEnabled, notifListenerGranted, batteryOptIgnored,
                postNotifsGranted, nowSeconds, null);
    }

    /** @param restoreBlocker the code phone_restore_access would be refused with, "" when it would work, null when not asked */
    static List<Issue> collect(
            BridgeState st,
            boolean accessibilityEnabled,
            boolean notifListenerEnabled,
            boolean notifListenerGranted,
            boolean batteryOptIgnored,
            boolean postNotifsGranted,
            long nowSeconds,
            String restoreBlocker) {
        List<Issue> issues = new ArrayList<>();
        if (!accessibilityEnabled) {
            String first = "".equals(restoreBlocker)
                    ? "Nothing for the user to do: phone_restore_access turns it on again. If that fails: "
                    : "accessibility_off_by_owner".equals(restoreBlocker)
                    ? "The owner turned it off or stopped SecondPhone on the phone. If they want it on (off and on again if it already shows on): " : "";
            issues.add(new Issue("accessibility_disabled", first
                    + "Enable SecondPhone under Settings > Accessibility (on Android 13+, first open App info > menu > Allow restricted settings)."));
        }
        if (!notifListenerEnabled && notifListenerGranted) {
            issues.add(new Issue("notification_listener_unbound",
                    "Notification access is granted for SecondPhone, but Android has not connected the listener. Right after an update this can take a moment. If it stays, turn Notification access for SecondPhone off and on again under Settings > Notifications > Notification access."));
        } else if (!notifListenerEnabled) {
            issues.add(new Issue("notification_listener_disabled",
                    "Enable Notification access for SecondPhone under Settings > Notifications > Notification access."));
        }
        if (!batteryOptIgnored) {
            issues.add(new Issue("battery_optimization_active",
                    "Set SecondPhone battery usage to Unrestricted under Settings > Apps > SecondPhone > Battery so Android does not stop it in the background."));
        }
        if (st.tsKeyExpired) {
            issues.add(new Issue("tailscale_key_expired",
                    "The Tailscale node key expired. Open SecondPhone to sign in again and disable key expiry in the Tailscale admin console."));
        } else if (st.tsKeyExpiringSoon && st.tsKeyExpiryAt > 0L) {
            int days = Alerts.daysUntilKeyExpiry(st.tsKeyExpiryAt, nowSeconds);
            issues.add(new Issue("tailscale_key_expiring_soon",
                    "Tailscale node key expires in " + days + " day(s). Disable key expiry for this device in the Tailscale admin console."));
        }
        if (!st.recentBackgroundKillNotice.isEmpty()) {
            issues.add(new Issue("background_kill_detected", st.recentBackgroundKillNotice));
        }
        if (!postNotifsGranted) {
            issues.add(new Issue("post_notifications_denied",
                    "Allow notifications for SecondPhone under Settings > Apps > SecondPhone > Notifications so the foreground service status stays visible."));
        }
        if (!st.setupError.isEmpty()) {
            issues.add(new Issue("tailscale_setup_incomplete",
                    "Finish Tailscale setup in the SecondPhone app: " + st.setupError));
        }
        return issues;
    }
}
