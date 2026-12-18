package dev.sweetheart.secondphone;

import java.util.Locale;

/** Validate an HTTPS relay control endpoint without accepting a URL or credentials. */
final class RelayAddress {
    static final String DEFAULT = "relay.sp.log8.kr:443";

    private RelayAddress() {}

    static String normalize(String raw) {
        if (raw == null) return "";
        String value = raw.trim().toLowerCase(Locale.ROOT);
        int colon = value.indexOf(':');
        String host = colon < 0 ? value : value.substring(0, colon);
        String portText = colon < 0 ? "443" : value.substring(colon + 1);
        if (host.length() > 253 || !host.contains(".") || host.matches("[0-9.]+")) return "";
        for (String label : host.split("\\.", -1)) {
            if (!label.matches("[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")) return "";
        }
        if (!portText.matches("[0-9]{1,5}")) return "";
        int port = Integer.parseInt(portText);
        return port >= 1 && port <= 65535 ? host + ":" + port : "";
    }
}
