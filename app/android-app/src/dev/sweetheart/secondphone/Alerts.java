package dev.sweetheart.secondphone;

/**
 * Which condition, if any, is worth a heads-up notification: one that can
 * cut SecondPhone off while the app is not open on screen. The most pressing
 * one wins. Nothing here touches Android; the service posts the result.
 */
final class Alerts {
    private Alerts() {
    }

    static final class Alert {
        /** Names the condition and its detail: the same key means the same alert is already showing. */
        final String key;
        final String title;
        final String body;

        private Alert(String key, String title, String body) {
            this.key = key;
            this.title = title;
            this.body = body;
        }
    }

    /**
     * @param setupDone whether the user has finished setup once
     * @param batteryOk whether SecondPhone is exempt from battery optimization
     * @return the alert to show, or null when nothing needs one
     */
    static Alert pick(BridgeState st, boolean setupDone, boolean batteryOk) {
        return pick(st, setupDone, batteryOk, UiStrings.english());
    }

    static Alert pick(BridgeState st, boolean setupDone, boolean batteryOk, UiStrings s) {
        UiStrings text = s != null ? s : UiStrings.english();
        if (setupDone && !batteryOk) {
            return new Alert("battery_opt", text.get(UiStrings.Key.ALERT_BATTERY_TITLE),
                    text.get(UiStrings.Key.ALERT_BATTERY_BODY));
        }
        if (!st.recentBackgroundKillNotice.isEmpty()) {
            return new Alert("bg_kill:" + st.recentBackgroundKillNotice,
                    text.get(UiStrings.Key.ALERT_BG_KILL_TITLE),
                    UiStrings.bgKillNotice(st.recentBackgroundKillNotice, text));
        }
        return null;
    }
}
