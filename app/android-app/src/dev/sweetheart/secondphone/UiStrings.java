package dev.sweetheart.secondphone;

import java.io.File;
import java.util.EnumMap;
import java.util.HashMap;
import java.util.Locale;
import java.util.Map;
import javax.xml.parsers.DocumentBuilderFactory;
import org.w3c.dom.Document;
import org.w3c.dom.Element;
import org.w3c.dom.NodeList;

/**
 * Text lookup shared by the pure-Java UI/service rules ({@link MainUi},
 * {@link TsEvents}, {@link Alerts}) and the Android runtime. On Android,
 * {@link AndroidStrings} reads the locale's compiled {@code strings.xml};
 * in the plain-JVM tests, {@link #english()} loads {@code res/values/strings.xml}
 * directly so there is only one copy of every English string.
 */
interface UiStrings {
    enum Key {
        SETUP_STEP_NOTIFICATIONS_TITLE("setup_step_notifications_title"),
        SETUP_STEP_ACCESSIBILITY_TITLE("setup_step_accessibility_title"),
        SETUP_STEP_NOTIFICATION_ACCESS_TITLE("setup_step_notification_access_title"),
        SETUP_STEP_NOTIFICATION_ACCESS_UNBOUND_TITLE("setup_step_notification_access_unbound_title"),
        SETUP_STEP_BATTERY_TITLE("setup_step_battery_title"),
        TAB_SETTINGS("tab_settings"),
        TS_STEP_SUB_CERT_PREFIX("ts_step_sub_cert_prefix"),
        CERT_WAIT_INITIAL("cert_wait_initial"),
        CERT_WAIT_ELAPSED("cert_wait_elapsed"),
        CERT_WAIT_SLOW("cert_wait_slow"),
        CERT_ERROR_NETWORK("cert_error_network"),
        CERT_ERROR_RATE_LIMIT("cert_error_rate_limit"),
        CERT_ERROR_RATE_LIMIT_HOURS("cert_error_rate_limit_hours"),
        CERT_ERROR_GENERIC("cert_error_generic"),
        ACTION_PAUSE("action_pause"),
        ACTION_RESUME("action_resume"),
        ACTION_CHECKS("action_checks"),
        ACTION_OPEN("action_open"),
        ACTION_ALLOW("action_allow"),
        ACTION_DISMISS("action_dismiss"),
        BANNER_PAUSED_TITLE("banner_paused_title"),
        BANNER_PAUSED_DETAIL("banner_paused_detail"),
        BANNER_PAUSED_DETAIL_AI("banner_paused_detail_ai"),
        PAUSE_NOT_SAVED("pause_not_saved"),
        BANNER_RECONNECTING_TITLE("banner_reconnecting_title"),
        BANNER_LIVE_TITLE("banner_live_title"),
        BANNER_LIVE_DETAIL("banner_live_detail"),
        BANNER_CLIENTS_CHECKING("banner_clients_checking"),
        BANNER_CLIENTS_NONE("banner_clients_none"),
        BANNER_CERT_TITLE("banner_cert_title"),
        BANNER_CERT_RETRYING_TITLE("banner_cert_retrying_title"),
        BANNER_STARTING_LISTENER_TITLE("banner_starting_listener_title"),
        RELAY_MODE("relay_mode"),
        RELAY_STEP_TITLE("relay_step_title"),
        RELAY_CONNECTING("relay_connecting"),
        RELAY_CONNECTED("relay_connected"),
        RELAY_OFFLINE("relay_offline"),
        RELAY_SERVING("relay_serving"),
        STANDALONE_READY("standalone_ready"),
        RELAY_SETUP_PROMPT("relay_setup_prompt"),
        STATUS_STARTING("status_starting"),
        WARNING_SETUP_INCOMPLETE("warning_setup_incomplete"),
        WARNING_BACKGROUND_RESTRICTED("warning_background_restricted"),
        PAIRING_RESET_REQUIRED("pairing_reset_required"),
        PAIRING_LOCK_LESS_THAN_MINUTE("pairing_lock_less_than_minute"),
        MCP_URL_PLACEHOLDER("mcp_url_placeholder"),
        AGENT_HINT_PAIRED("agent_hint_paired"),
        AGENT_HINT_FUNNEL("agent_hint_funnel"),
        PROMPT_FIRST("prompt_first"),
        CLIENTS_CHECKING("clients_checking"),
        CLIENTS_NONE("clients_none"),
        CLIENTS_CONNECTED_COUNT("clients_connected_count"),
        CLIENTS_CONNECTED_WITH_NAMES("clients_connected_with_names"),
        WEBHOOK_BADGE_OFF("webhook_badge_off"),
        WEBHOOK_BADGE_ON("webhook_badge_on"),
        WEBHOOK_BADGE_PAUSED("webhook_badge_paused"),
        WEBHOOK_STATUS_TESTING("webhook_status_testing"),
        WEBHOOK_STATUS_OFF("webhook_status_off"),
        WEBHOOK_STATUS_PAUSED_IDLE("webhook_status_paused_idle"),
        WEBHOOK_STATUS_ACTIVE_IDLE("webhook_status_active_idle"),
        WEBHOOK_STATUS_PAUSED_LAST("webhook_status_paused_last"),
        CHECKS_SUMMARY_SHOW("checks_summary_show"),
        CHECKS_SUMMARY_HIDE("checks_summary_hide"),
        STATUS_CERT_PROVISIONING("status_cert_provisioning"),
        STATUS_CERT_RETRYING("status_cert_retrying"),
        ALERT_BATTERY_TITLE("alert_battery_title"),
        ALERT_BATTERY_BODY("alert_battery_body"),
        ALERT_BG_KILL_TITLE("alert_bg_kill_title"),
        NOTICE_BG_KILL_LOW_MEMORY("notice_bg_kill_low_memory"),
        NOTICE_BG_KILL_GENERIC("notice_bg_kill_generic"),
        UPDATE_AVAILABLE_TITLE("update_available_title"),
        UPDATE_AVAILABLE_DETAIL("update_available_detail"),
        UPDATE_DOWNLOADING("update_downloading"),
        UPDATE_INSTALLING("update_installing"),
        UPDATE_WAITING("update_waiting"),
        UPDATE_NOT_OFFICIAL("update_not_official"),
        UPDATE_ERROR_DOWNLOAD("update_error_download"),
        UPDATE_ERROR_NO_APK("update_error_no_apk"),
        UPDATE_ERROR_VERIFY("update_error_verify"),
        UPDATE_ERROR_STORAGE("update_error_storage"),
        UPDATE_ERROR_DECLINED("update_error_declined"),
        UPDATE_ERROR_CANCELLED("update_error_cancelled"),
        UPDATE_ERROR_INSTALL("update_error_install"),
        UPDATE_STATUS_CHECKING("update_status_checking"),
        UPDATE_STATUS_FAILED("update_status_failed"),
        UPDATE_STATUS_CURRENT("update_status_current"),
        UPDATE_STATUS_NEVER("update_status_never"),
        UPDATE_ERROR_NOT_APPROVED("update_error_not_approved"),
        UPDATE_ERROR_BUSY("update_error_busy"),
        HOME_VERSION("home_version"),
        HOME_VERSION_UPDATED("home_version_updated"),
        ACTION_UPDATE("action_update"),
        ACTION_CONTINUE("action_continue"),
        ACTION_RETRY("action_retry"),
        ACTION_CHECK_NOW("action_check_now"),
        ACTION_RELEASE_PAGE("action_release_page");

        final String xmlName;

        Key(String xmlName) {
            this.xmlName = xmlName;
        }
    }

    enum PluralKey {
        BANNER_CLIENTS_COUNT("banner_clients_count"),
        PAIRING_LOCK_MINUTES("pairing_lock_minutes");

        final String xmlName;

        PluralKey(String xmlName) {
            this.xmlName = xmlName;
        }
    }

    String get(Key key, Object... args);

    String plural(PluralKey key, int quantity, Object... args);

    /** English resources read from {@code res/values/strings.xml}, for plain-JVM tests. */
    static UiStrings english() {
        return XmlLoader.INSTANCE;
    }

    /** The text for a BridgeState.BG_KILL_* value. */
    static String bgKillNotice(String raw, UiStrings s) {
        if (BridgeState.BG_KILL_LOW_MEMORY.equals(raw)) return s.get(Key.NOTICE_BG_KILL_LOW_MEMORY);
        if (BridgeState.BG_KILL_GENERIC.equals(raw)) return s.get(Key.NOTICE_BG_KILL_GENERIC);
        return raw;
    }

    /**
     * Loads a single Android {@code strings.xml} file on a plain JVM. A phone
     * has no such file, so the app must not touch this class: that fails there
     * as soon as the class loads.
     */
    final class XmlLoader implements UiStrings {
        static final UiStrings INSTANCE = load(locateDefaultXml());

        private final Map<Key, String> strings;
        private final Map<PluralKey, Map<String, String>> plurals;

        static UiStrings load(File file) {
            return load(file, null);
        }

        static UiStrings load(File file, UiStrings fallback) {
            try {
                DocumentBuilderFactory dbf = DocumentBuilderFactory.newInstance();
                Document doc = dbf.newDocumentBuilder().parse(file);
                Map<String, String> rawStrings = new HashMap<>();
                NodeList strNodes = doc.getElementsByTagName("string");
                for (int i = 0; i < strNodes.getLength(); i++) {
                    Element el = (Element) strNodes.item(i);
                    rawStrings.put(el.getAttribute("name"), unescapeAndroidString(el.getTextContent()));
                }
                Map<String, Map<String, String>> rawPlurals = new HashMap<>();
                NodeList pluralNodes = doc.getElementsByTagName("plurals");
                for (int i = 0; i < pluralNodes.getLength(); i++) {
                    Element el = (Element) pluralNodes.item(i);
                    Map<String, String> items = new HashMap<>();
                    NodeList itemNodes = el.getElementsByTagName("item");
                    for (int j = 0; j < itemNodes.getLength(); j++) {
                        Element item = (Element) itemNodes.item(j);
                        items.put(item.getAttribute("quantity"), unescapeAndroidString(item.getTextContent()));
                    }
                    rawPlurals.put(el.getAttribute("name"), items);
                }

                Map<Key, String> mappedStrings = new EnumMap<>(Key.class);
                for (Key k : Key.values()) {
                    String v = rawStrings.get(k.xmlName);
                    if (v != null) {
                        mappedStrings.put(k, v);
                    } else if (fallback == null) {
                        throw new IllegalStateException("Missing <string name=\"" + k.xmlName + "\"> in " + file);
                    }
                }
                Map<PluralKey, Map<String, String>> mappedPlurals = new EnumMap<>(PluralKey.class);
                for (PluralKey k : PluralKey.values()) {
                    Map<String, String> v = rawPlurals.get(k.xmlName);
                    if (v != null && v.containsKey("other")) {
                        mappedPlurals.put(k, v);
                    } else if (fallback == null) {
                        throw new IllegalStateException("Missing <plurals name=\"" + k.xmlName + "\"> in " + file);
                    }
                }
                return new XmlLoader(mappedStrings, mappedPlurals, fallback);
            } catch (RuntimeException e) {
                throw e;
            } catch (Exception e) {
                throw new IllegalStateException("Could not load " + file, e);
            }
        }

        private final UiStrings fallback;

        private XmlLoader(Map<Key, String> strings, Map<PluralKey, Map<String, String>> plurals, UiStrings fallback) {
            this.strings = strings;
            this.plurals = plurals;
            this.fallback = fallback;
        }

        static File locateResDir() {
            String override = System.getProperty("droidpod.res.dir");
            if (override != null && !override.isEmpty()) return new File(override);
            for (String path : new String[] {
                "android-app/res",
                "res",
                "../android-app/res"
            }) {
                File dir = new File(path);
                if (new File(dir, "values/strings.xml").isFile()) return dir;
            }
            throw new IllegalStateException("Could not locate android-app/res");
        }

        private static File locateDefaultXml() {
            String override = System.getProperty("droidpod.strings.xml");
            if (override != null && !override.isEmpty()) return new File(override);
            return new File(locateResDir(), "values/strings.xml");
        }

        /** Mirrors aapt2's string unescaping and whitespace collapsing rules. */
        static String unescapeAndroidString(String raw) {
            if (raw == null) return "";
            StringBuilder out = new StringBuilder(raw.length());
            boolean inQuotes = false;
            boolean pendingSpace = false;
            for (int i = 0; i < raw.length(); i++) {
                char c = raw.charAt(i);
                if (c == '\\' && i + 1 < raw.length()) {
                    if (pendingSpace) {
                        out.append(' ');
                        pendingSpace = false;
                    }
                    char next = raw.charAt(++i);
                    switch (next) {
                        case 'n':
                            out.append('\n');
                            break;
                        case 't':
                            out.append('\t');
                            break;
                        case '\'':
                        case '"':
                        case '\\':
                            out.append(next);
                            break;
                        default:
                            out.append(next);
                            break;
                    }
                } else if (c == '"') {
                    if (pendingSpace) {
                        out.append(' ');
                        pendingSpace = false;
                    }
                    inQuotes = !inQuotes;
                } else if (!inQuotes && Character.isWhitespace(c)) {
                    if (out.length() > 0) pendingSpace = true;
                } else {
                    if (pendingSpace) {
                        out.append(' ');
                        pendingSpace = false;
                    }
                    out.append(c);
                }
            }
            return out.toString();
        }

        @Override
        public String get(Key key, Object... args) {
            String pattern = strings.get(key);
            if (pattern == null && fallback != null) return fallback.get(key, args);
            return args == null || args.length == 0 ? pattern : String.format(Locale.US, pattern, args);
        }

        @Override
        public String plural(PluralKey key, int quantity, Object... args) {
            Map<String, String> items = plurals.get(key);
            if (items == null && fallback != null) return fallback.plural(key, quantity, args);
            String pattern = (quantity == 1 && items.containsKey("one")) ? items.get("one") : items.get("other");
            return args == null || args.length == 0 ? pattern : String.format(Locale.US, pattern, args);
        }
    }
}
