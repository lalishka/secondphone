package dev.sweetheart.secondphone;

/**
 * What one of tsfunnel's events does to the app's state. An event is a line
 * tsfunnel marked with this launch's event tag (events.go); the marker has
 * to open the line. contract/events.txt lists every event tsfunnel prints.
 *
 * Nothing here touches Android: the service applies the change, shows the
 * status and refreshes the alert.
 */
final class TsEvents {
    private TsEvents() {
    }

    /** What the service has to do after the state has changed. */
    static final class Outcome {
        /** The status to show, or null to leave the status as it is. */
        final String status;
        /** Whether the conditions behind the alert notification may have changed. */
        final boolean refreshAlert;

        private Outcome(String status, boolean refreshAlert) {
            this.status = status;
            this.refreshAlert = refreshAlert;
        }
    }

    private static final Outcome NOTHING = new Outcome(null, false);

    private static Outcome status(String status) {
        return new Outcome(status, false);
    }

    private static Outcome statusAndAlert(String status) {
        return new Outcome(status, true);
    }

    /**
     * Applies one event to the state being edited.
     *
     * @param elapsedNow the device's elapsed-time clock, in milliseconds
     */
    static Outcome apply(BridgeState.Editor bs, String event, long elapsedNow, UiStrings s) {
        UiStrings text = s != null ? s : UiStrings.english();
        if (event.equals("RELAY_CONNECTING") || event.equals("RELAY_OFFLINE")) {
            bs.funnelReady = false;
            bs.tsOnline = false;
            return statusAndAlert(text.get(event.equals("RELAY_OFFLINE")
                    ? UiStrings.Key.RELAY_OFFLINE : UiStrings.Key.RELAY_CONNECTING));
        }
        if (event.equals("RELAY_ONLINE")) {
            bs.tsOnline = true;
            bs.funnelReady = false;
            return statusAndAlert(text.get(UiStrings.Key.RELAY_CONNECTED));
        }
        if (event.equals("RELAY_READY")) {
            listening(bs);
            return statusAndAlert(text.get(UiStrings.Key.RELAY_SERVING));
        }
        String v;
        if ((v = marker(event, "MCP_URL=")) != null) {
            bs.mcpUrl = v;
            return status(text.get(UiStrings.Key.RELAY_CONNECTED));
        }
        if (marker(event, "CERT_PROVISIONING=") != null) {
            bs.certProvisioning = true;
            if (bs.certProvisioningSince == 0L) bs.certProvisioningSince = elapsedNow;
            return status(text.get(UiStrings.Key.STATUS_CERT_PROVISIONING));
        }
        if ((v = marker(event, "CERT_ERROR=")) != null) {
            bs.certError = v;
            String limit = MainUi.certLimitNotice(v, System.currentTimeMillis(), text);
            if (!limit.isEmpty()) return status(limit);
            return status(text.get(UiStrings.Key.STATUS_CERT_RETRYING, v));
        }
        if (marker(event, "CERT_READY=") != null) {
            bs.certProvisioning = false;
            bs.certProvisioningSince = 0L;
            bs.certError = "";
        }
        return NOTHING;
    }

    private static void listening(BridgeState.Editor bs) {
        bs.funnelReady = true;
        bs.tsOnline = true;
        bs.certProvisioning = false;
        bs.certProvisioningSince = 0L;
        bs.certError = "";
    }

    /** The value of an event that opens with key, or null for any other event. */
    private static String marker(String event, String key) {
        return event.startsWith(key) ? event.substring(key.length()).trim() : null;
    }
}
