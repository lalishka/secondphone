package dev.sweetheart.secondphone;

import android.content.Context;

/**
 * {@link UiStrings} backed by Android's compiled resources, so {@link MainUi},
 * {@link TsEvents} and {@link Alerts} follow the device or per-app locale.
 */
final class AndroidStrings implements UiStrings {
    private final Context ctx;

    private AndroidStrings(Context ctx) {
        this.ctx = ctx;
    }

    static UiStrings of(Context ctx) {
        return new AndroidStrings(ctx);
    }

    @Override
    public String get(Key key, Object... args) {
        int id = stringRes(key);
        return args == null || args.length == 0 ? ctx.getString(id) : ctx.getString(id, args);
    }

    @Override
    public String plural(PluralKey key, int quantity, Object... args) {
        int id = pluralRes(key);
        return args == null || args.length == 0
                ? ctx.getResources().getQuantityString(id, quantity)
                : ctx.getResources().getQuantityString(id, quantity, args);
    }

    private static int stringRes(Key key) {
        switch (key) {
            case SETUP_STEP_NOTIFICATIONS_TITLE: return R.string.setup_step_notifications_title;
            case SETUP_STEP_ACCESSIBILITY_TITLE: return R.string.setup_step_accessibility_title;
            case SETUP_STEP_NOTIFICATION_ACCESS_TITLE: return R.string.setup_step_notification_access_title;
            case SETUP_STEP_NOTIFICATION_ACCESS_UNBOUND_TITLE: return R.string.setup_step_notification_access_unbound_title;
            case SETUP_STEP_BATTERY_TITLE: return R.string.setup_step_battery_title;
            case TAB_SETTINGS: return R.string.tab_settings;
            case TS_STEP_SUB_CERT_PREFIX: return R.string.ts_step_sub_cert_prefix;
            case CERT_WAIT_INITIAL: return R.string.cert_wait_initial;
            case CERT_WAIT_ELAPSED: return R.string.cert_wait_elapsed;
            case CERT_WAIT_SLOW: return R.string.cert_wait_slow;
            case CERT_ERROR_NETWORK: return R.string.cert_error_network;
            case CERT_ERROR_RATE_LIMIT: return R.string.cert_error_rate_limit;
            case CERT_ERROR_RATE_LIMIT_HOURS: return R.string.cert_error_rate_limit_hours;
            case CERT_ERROR_GENERIC: return R.string.cert_error_generic;
            case ACTION_PAUSE: return R.string.action_pause;
            case ACTION_RESUME: return R.string.action_resume;
            case ACTION_CHECKS: return R.string.action_checks;
            case ACTION_OPEN: return R.string.action_open;
            case ACTION_ALLOW: return R.string.action_allow;
            case ACTION_DISMISS: return R.string.action_dismiss;
            case BANNER_PAUSED_TITLE: return R.string.banner_paused_title;
            case BANNER_PAUSED_DETAIL: return R.string.banner_paused_detail;
            case BANNER_PAUSED_DETAIL_AI: return R.string.banner_paused_detail_ai;
            case PAUSE_NOT_SAVED: return R.string.pause_not_saved;
            case BANNER_RECONNECTING_TITLE: return R.string.banner_reconnecting_title;
            case BANNER_LIVE_TITLE: return R.string.banner_live_title;
            case BANNER_LIVE_DETAIL: return R.string.banner_live_detail;
            case BANNER_CLIENTS_CHECKING: return R.string.banner_clients_checking;
            case BANNER_CLIENTS_NONE: return R.string.banner_clients_none;
            case BANNER_CERT_TITLE: return R.string.banner_cert_title;
            case BANNER_CERT_RETRYING_TITLE: return R.string.banner_cert_retrying_title;
            case BANNER_STARTING_LISTENER_TITLE: return R.string.banner_starting_listener_title;
            case RELAY_MODE: return R.string.relay_mode;
            case RELAY_STEP_TITLE: return R.string.relay_step_title;
            case RELAY_CONNECTING: return R.string.relay_connecting;
            case RELAY_CONNECTED: return R.string.relay_connected;
            case RELAY_OFFLINE: return R.string.relay_offline;
            case RELAY_SERVING: return R.string.relay_serving;
            case STANDALONE_READY: return R.string.standalone_ready;
            case RELAY_SETUP_PROMPT: return R.string.relay_setup_prompt;
            case STATUS_STARTING: return R.string.status_starting;
            case WARNING_SETUP_INCOMPLETE: return R.string.warning_setup_incomplete;
            case WARNING_BACKGROUND_RESTRICTED: return R.string.warning_background_restricted;
            case PAIRING_RESET_REQUIRED: return R.string.pairing_reset_required;
            case PAIRING_LOCK_LESS_THAN_MINUTE: return R.string.pairing_lock_less_than_minute;
            case MCP_URL_PLACEHOLDER: return R.string.mcp_url_placeholder;
            case AGENT_HINT_PAIRED: return R.string.agent_hint_paired;
            case AGENT_HINT_FUNNEL: return R.string.agent_hint_funnel;
            case PROMPT_FIRST: return R.string.prompt_first;
            case CLIENTS_CHECKING: return R.string.clients_checking;
            case CLIENTS_NONE: return R.string.clients_none;
            case CLIENTS_CONNECTED_COUNT: return R.string.clients_connected_count;
            case CLIENTS_CONNECTED_WITH_NAMES: return R.string.clients_connected_with_names;
            case WEBHOOK_BADGE_OFF: return R.string.webhook_badge_off;
            case WEBHOOK_BADGE_ON: return R.string.webhook_badge_on;
            case WEBHOOK_BADGE_PAUSED: return R.string.webhook_badge_paused;
            case WEBHOOK_STATUS_TESTING: return R.string.webhook_status_testing;
            case WEBHOOK_STATUS_OFF: return R.string.webhook_status_off;
            case WEBHOOK_STATUS_PAUSED_IDLE: return R.string.webhook_status_paused_idle;
            case WEBHOOK_STATUS_ACTIVE_IDLE: return R.string.webhook_status_active_idle;
            case WEBHOOK_STATUS_PAUSED_LAST: return R.string.webhook_status_paused_last;
            case CHECKS_SUMMARY_SHOW: return R.string.checks_summary_show;
            case CHECKS_SUMMARY_HIDE: return R.string.checks_summary_hide;
            case STATUS_CERT_PROVISIONING: return R.string.status_cert_provisioning;
            case STATUS_CERT_RETRYING: return R.string.status_cert_retrying;
            case ALERT_BATTERY_TITLE: return R.string.alert_battery_title;
            case ALERT_BATTERY_BODY: return R.string.alert_battery_body;
            case ALERT_BG_KILL_TITLE: return R.string.alert_bg_kill_title;
            case NOTICE_BG_KILL_LOW_MEMORY: return R.string.notice_bg_kill_low_memory;
            case NOTICE_BG_KILL_GENERIC: return R.string.notice_bg_kill_generic;
            case UPDATE_AVAILABLE_TITLE: return R.string.update_available_title;
            case UPDATE_AVAILABLE_DETAIL: return R.string.update_available_detail;
            case UPDATE_DOWNLOADING: return R.string.update_downloading;
            case UPDATE_INSTALLING: return R.string.update_installing;
            case UPDATE_WAITING: return R.string.update_waiting;
            case UPDATE_NOT_OFFICIAL: return R.string.update_not_official;
            case UPDATE_ERROR_DOWNLOAD: return R.string.update_error_download;
            case UPDATE_ERROR_NO_APK: return R.string.update_error_no_apk;
            case UPDATE_ERROR_VERIFY: return R.string.update_error_verify;
            case UPDATE_ERROR_STORAGE: return R.string.update_error_storage;
            case UPDATE_ERROR_DECLINED: return R.string.update_error_declined;
            case UPDATE_ERROR_CANCELLED: return R.string.update_error_cancelled;
            case UPDATE_ERROR_INSTALL: return R.string.update_error_install;
            case UPDATE_STATUS_CHECKING: return R.string.update_status_checking;
            case UPDATE_STATUS_FAILED: return R.string.update_status_failed;
            case UPDATE_STATUS_CURRENT: return R.string.update_status_current;
            case UPDATE_STATUS_NEVER: return R.string.update_status_never;
            case UPDATE_ERROR_NOT_APPROVED: return R.string.update_error_not_approved;
            case UPDATE_ERROR_BUSY: return R.string.update_error_busy;
            case HOME_VERSION: return R.string.home_version;
            case HOME_VERSION_UPDATED: return R.string.home_version_updated;
            case ACTION_UPDATE: return R.string.action_update;
            case ACTION_CONTINUE: return R.string.action_continue;
            case ACTION_RETRY: return R.string.action_retry;
            case ACTION_CHECK_NOW: return R.string.action_check_now;
            case ACTION_RELEASE_PAGE: return R.string.action_release_page;
        }
        throw new IllegalArgumentException("Unhandled key: " + key);
    }

    private static int pluralRes(PluralKey key) {
        switch (key) {
            case BANNER_CLIENTS_COUNT: return R.plurals.banner_clients_count;
            case PAIRING_LOCK_MINUTES: return R.plurals.pairing_lock_minutes;
        }
        throw new IllegalArgumentException("Unhandled plural key: " + key);
    }
}
