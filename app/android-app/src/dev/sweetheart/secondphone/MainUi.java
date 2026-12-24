package dev.sweetheart.secondphone;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * What the main screen shows for one state of the app, worked out without
 * touching a view. MainActivity reads the inputs, asks {@link #of}, and
 * draws the answer; nothing here reads a preference, the clock or a view.
 */
final class MainUi {
    static final int DONE = 0;
    static final int TODO = 1;
    static final int WAITING = 2;

    static final int TAB_HOME = 0;
    static final int TAB_SETTINGS = 1;

    /** A colour by its role. MainActivity owns the palette. */
    enum Tone { ACCENT, AMBER, PLAIN, DIM }
    enum Status { CONNECTED, PAUSED, OFFLINE, WAITING, ATTENTION, RETRYING }

    /** What a tap does. */
    enum Act {
        /** Two, not a switch: a button that is a moment behind does what it says, never the opposite. */
        PAUSE,
        RESUME,
        /** Open {@link Action#url}, a link written into the app. */
        OPEN_WEB,
        /** Go to Settings with the system checks unfolded. */
        SHOW_CHECKS,
        /** Ask Android for the POST_NOTIFICATIONS permission or open notification settings. */
        REQUEST_NOTIFICATIONS,
        /** Open Android Accessibility settings. */
        OPEN_ACCESSIBILITY,
        /** Open Android Notification listener settings. */
        OPEN_NOTIFICATION_ACCESS,
        /** Ask Android for the battery optimization exemption. */
        REQUEST_BATTERY,
        /** Open Android's battery page of SecondPhone. */
        OPEN_BATTERY_PAGE,
        /** Clear the notice that Android stopped the app in the background. */
        DISMISS_KILL_NOTICE,
        /** Ask GitHub now whether there is a newer release. */
        CHECK_UPDATE,
        /** Download and install the newer release. */
        START_UPDATE,
        /** Go back to Android's question about the installation. */
        CONTINUE_UPDATE
    }

    /** A local Android permission or exemption that is currently missing. */
    static final class MissingCheck {
        final String id;
        final String label;
        final String actionLabel;
        final Action run;

        MissingCheck(String id, String label, String actionLabel, Action run) {
            this.id = id;
            this.label = label;
            this.actionLabel = actionLabel;
            this.run = run;
        }
    }

    static final class Action {
        final Act act;
        final String url;

        Action(Act act, String url) {
            this.act = act;
            this.url = url;
        }

        Action(Act act) {
            this(act, null);
        }
    }

    /** Everything one pass over the screen depends on, read once by MainActivity. */
    static final class Inputs {
        /** One snapshot for the whole pass, so the screen never mixes two states. */
        BridgeState st;
        boolean paused;
        /** The owner lets a connected AI end a pause. */
        boolean remoteResume;
        boolean notifOk;
        boolean accessOk;
        boolean listenerOk;
        /** Access is granted in system settings, whether or not Android has connected the listener. */
        boolean listenerGranted;
        boolean batteryOk;
        /** Restricted on the app's battery page ({@link BackgroundLimits}). */
        boolean backgroundRestricted;
        boolean setupCompletedOnce;
        int activeTab;
        int manualSetupStep;
        boolean checksExpanded;
        int sdk;
        /** SystemClock.elapsedRealtime() at the start of the pass. */
        long elapsedNow;
        /** The time of day, in milliseconds since 1970: a used-up certificate limit ends at one. */
        long wallNow;
        String pairingCode;
        boolean guardOn;
        boolean overlayOn;
        boolean webhookConfigured;
        boolean webhookTesting;
        String appVersion;
        /** When the app last moved to a newer version, formatted, or "". */
        String lastUpdatedTime = "";
        /** Why the owner cannot install an update now: a code of {@link UpdateRules}, or empty. */
        String updateBlocker;
        /** BridgeState.updateCheckedAt in words. */
        String updateCheckedTime;
        /** Localized strings; null falls back to English strings.xml (plain-JVM tests). */
        UiStrings strings;
    }

    // ---- What the pass changes, besides the views

    /** The first-run setup has now been finished once: remember it. */
    boolean markSetupCompleted;
    /** The step the user unfolded by hand, after this pass: -1 once setup is complete. */
    int manualSetupStep;

    // ---- Tabs and the first-run setup

    int activeTab;
    boolean showFirstRunSetup;
    /** True when the phone is already live during first-run setup, offering an opt-in escape hatch to Home. */
    boolean canSkipSetup;
    boolean live;
    boolean paused;
    boolean notifOk;
    boolean accessOk;
    boolean listenerOk;
    boolean listenerGranted;
    boolean batteryOk;
    int done;
    int activeSetupIdx;
    boolean needRestricted;

    // ---- The connection step, shown by the first-run setup and by the system checks

    String tsTitle;
    int tsState;
    String tsSubDone;
    String tsSubProgress;

    // ---- Home: the status banner

    Status status;
    String statusTitle;
    String statusDetail;
    String statusAction;
    boolean statusPrimary;
    Action statusRun;

    // ---- Home: the warning under the banner

    boolean warningVisible;
    String warningText;
    String warningAction;
    Action warningRun;
    /** Missing local permissions listed inside the persistent Home checklist card. */
    List<MissingCheck> missingChecks = Collections.emptyList();

    // ---- Home: pairing, address and clients

    String codeText;
    /** Null while pairing is not locked. */
    String pairingLockText;
    String urlText;
    boolean hasUrl;
    String agentHint;
    String setupPrompt;
    String firstPrompt;
    String clientsText;
    /** Revoke All is offered while any client has access. */
    boolean canRevoke;
    /** The one state this pass was computed from; whatever else the pass draws reads it too. */
    BridgeState st;
    List<BridgeState.ConnectedClient> clientList;
    boolean guardOn;
    boolean overlayOn;

    // ---- Settings

    String webhookBadge;
    Tone webhookBadgeTone;
    String webhookLine;
    Tone webhookLineTone;
    boolean webhookTestEnabled;
    boolean showChecks;
    String checksSummary;
    Tone checksTone;

    // ---- Updates: the card on Home, and the line in Settings

    boolean updateVisible;
    String updateTitle;
    String updateDetail;
    Tone updateDetailTone;
    /** Null while there is nothing to tap. */
    String updateAction;
    Action updateRun;
    String updateStatus;
    /** Home's last line: the version, and when it was last updated. */
    String homeVersion;
    Tone updateStatusTone;
    String updateStatusAction;
    Action updateStatusRun;
    /** Whether Android still has to be asked to let the app install its updates. */
    boolean updatePermissionMissing;

    private MainUi() {
    }

    static MainUi of(Inputs in) {
        MainUi ui = new MainUi();
        UiStrings s = in.strings != null ? in.strings : UiStrings.english();
        BridgeState st = in.st;
        boolean live = st.funnelReady;
        boolean paused = in.paused;

        boolean notifOk = in.notifOk;
        boolean accessOk = in.accessOk;
        boolean listenerOk = in.listenerOk;
        boolean listenerGranted = in.listenerGranted;
        boolean batteryOk = in.batteryOk;

        boolean[] flags = {notifOk, accessOk, listenerOk, batteryOk, live};
        int done = 0;
        int firstTodo = -1;
        for (int i = 0; i < flags.length; i++) {
            if (flags[i]) done++;
            else if (firstTodo < 0) firstTodo = i;
        }

        boolean setupCompletedOnce = in.setupCompletedOnce;
        int manualSetupStep = in.manualSetupStep;
        if (done == 5 && !setupCompletedOnce) {
            ui.markSetupCompleted = true;
            setupCompletedOnce = true;
            manualSetupStep = -1;
        }
        ui.manualSetupStep = manualSetupStep;

        ui.activeTab = in.activeTab;
        ui.showFirstRunSetup = in.activeTab == TAB_HOME && !setupCompletedOnce && done < 5;
        ui.canSkipSetup = ui.showFirstRunSetup && live;
        ui.live = live;
        ui.paused = paused;
        ui.notifOk = notifOk;
        ui.accessOk = accessOk;
        ui.listenerOk = listenerOk;
        ui.listenerGranted = listenerGranted;
        ui.batteryOk = batteryOk;
        ui.done = done;

        // ---- The connection step (used by both First-Run Setup and Settings System Checks)
        ui.tsTitle = s.get(UiStrings.Key.RELAY_STEP_TITLE);
        if (live) {
            ui.tsState = DONE;
        } else {
            ui.tsState = WAITING;
            ui.tsSubProgress = s.get(st.tsOnline ? UiStrings.Key.RELAY_CONNECTED : UiStrings.Key.RELAY_CONNECTING);
            if (st.certProvisioning) {
                ui.tsSubDone = s.get(UiStrings.Key.RELAY_CONNECTED);
                ui.tsSubProgress = st.certError.isEmpty()
                        ? certWait(s.get(UiStrings.Key.TS_STEP_SUB_CERT_PREFIX), st.certProvisioningSince, in.elapsedNow, s)
                        : certErrorDetail(st.certError, in.wallNow, s);
            }
        }

        // First-Run Setup focus step
        ui.activeSetupIdx = (manualSetupStep >= 0 && manualSetupStep < 5 && !flags[manualSetupStep])
                ? manualSetupStep : firstTodo;
        ui.needRestricted = in.sdk >= 33 && (!accessOk || (!listenerOk && !listenerGranted));

        // ---- Home Hero Banner
        int clients = st.clientCount;
        String names = st.clientNames;
        String lastStatus = "Starting…".equals(st.lastStatus) ? s.get(UiStrings.Key.STATUS_STARTING) : st.lastStatus;
        if (paused) {
            ui.status = Status.PAUSED;
            ui.statusTitle = s.get(UiStrings.Key.BANNER_PAUSED_TITLE);
            ui.statusDetail = s.get(in.remoteResume
                    ? UiStrings.Key.BANNER_PAUSED_DETAIL_AI : UiStrings.Key.BANNER_PAUSED_DETAIL);
            if (st.pauseUnsaved) ui.statusDetail += "\n" + s.get(UiStrings.Key.PAUSE_NOT_SAVED);
            ui.statusButton(s.get(UiStrings.Key.ACTION_RESUME), true, new Action(Act.RESUME));
        } else if (!st.tsOnline) {
            // A dropped relay clears funnelReady but keeps the public address.
            // The cached address does not mean the listener can be reached.
            ui.status = Status.OFFLINE;
            ui.statusTitle = s.get(UiStrings.Key.BANNER_RECONNECTING_TITLE);
            ui.statusDetail = s.get(UiStrings.Key.RELAY_OFFLINE);
            ui.statusButton(s.get(UiStrings.Key.ACTION_PAUSE), false, new Action(Act.PAUSE));
        } else if (live) {
            ui.status = Status.CONNECTED;
            ui.statusTitle = s.get(UiStrings.Key.BANNER_LIVE_TITLE);
            String clientSummary = clients < 0 ? s.get(UiStrings.Key.BANNER_CLIENTS_CHECKING)
                    : (clients == 0 ? s.get(UiStrings.Key.BANNER_CLIENTS_NONE)
                            : s.plural(UiStrings.PluralKey.BANNER_CLIENTS_COUNT, clients, clients));
            ui.statusDetail = s.get(UiStrings.Key.BANNER_LIVE_DETAIL, s.get(UiStrings.Key.RELAY_MODE), clientSummary);
            if (done == flags.length) {
                ui.statusDetail += "\n" + s.get(UiStrings.Key.STANDALONE_READY);
            }
            ui.statusButton(s.get(UiStrings.Key.ACTION_PAUSE), false, new Action(Act.PAUSE));
        } else if (st.certProvisioning) {
            if (!st.certError.isEmpty()) {
                ui.status = Status.RETRYING;
                ui.statusTitle = s.get(UiStrings.Key.BANNER_CERT_RETRYING_TITLE);
                ui.statusDetail = certErrorDetail(st.certError, in.wallNow, s);
            } else {
                ui.status = Status.WAITING;
                ui.statusTitle = s.get(UiStrings.Key.BANNER_CERT_TITLE);
                ui.statusDetail = certWait(s.get(UiStrings.Key.TS_STEP_SUB_CERT_PREFIX), st.certProvisioningSince, in.elapsedNow, s);
            }
            ui.statusButton(s.get(UiStrings.Key.ACTION_PAUSE), false, new Action(Act.PAUSE));
        } else {
            ui.status = Status.WAITING;
            ui.statusTitle = s.get(!st.mcpUrl.isEmpty()
                    ? UiStrings.Key.BANNER_STARTING_LISTENER_TITLE
                    : UiStrings.Key.RELAY_CONNECTING);
            ui.statusDetail = lastStatus;
            ui.statusButton(s.get(UiStrings.Key.ACTION_PAUSE), false, new Action(Act.PAUSE));
        }

        // Home warning banner when one or more permissions drop, or Android
        // killed the app.
        List<MissingCheck> missing = new ArrayList<>();
        if (!accessOk) {
            missing.add(new MissingCheck("accessibility",
                    s.get(UiStrings.Key.SETUP_STEP_ACCESSIBILITY_TITLE),
                    s.get(UiStrings.Key.ACTION_OPEN),
                    new Action(Act.OPEN_ACCESSIBILITY)));
        }
        if (!listenerOk) {
            missing.add(new MissingCheck("notification_access",
                    s.get(listenerGranted
                            ? UiStrings.Key.SETUP_STEP_NOTIFICATION_ACCESS_UNBOUND_TITLE
                            : UiStrings.Key.SETUP_STEP_NOTIFICATION_ACCESS_TITLE),
                    s.get(UiStrings.Key.ACTION_OPEN),
                    new Action(Act.OPEN_NOTIFICATION_ACCESS)));
        }
        if (!notifOk) {
            missing.add(new MissingCheck("notifications",
                    s.get(UiStrings.Key.SETUP_STEP_NOTIFICATIONS_TITLE),
                    s.get(UiStrings.Key.ACTION_ALLOW),
                    new Action(Act.REQUEST_NOTIFICATIONS)));
        }
        if (!batteryOk) {
            missing.add(new MissingCheck("battery",
                    s.get(UiStrings.Key.SETUP_STEP_BATTERY_TITLE),
                    s.get(UiStrings.Key.ACTION_ALLOW),
                    new Action(Act.REQUEST_BATTERY)));
        }
        if (!missing.isEmpty()) {
            ui.warningVisible = true;
            ui.warningText = s.get(UiStrings.Key.WARNING_SETUP_INCOMPLETE, done);
            ui.warningAction = s.get(UiStrings.Key.ACTION_CHECKS);
            ui.warningRun = new Action(Act.SHOW_CHECKS);
            ui.missingChecks = Collections.unmodifiableList(missing);
        } else if (!st.recentBackgroundKillNotice.isEmpty()) {
            ui.warningVisible = true;
            ui.warningText = UiStrings.bgKillNotice(st.recentBackgroundKillNotice, s);
            ui.warningAction = s.get(UiStrings.Key.ACTION_DISMISS);
            ui.warningRun = new Action(Act.DISMISS_KILL_NOTICE);
        } else if (in.backgroundRestricted) {
            ui.warningVisible = true;
            ui.warningText = s.get(UiStrings.Key.WARNING_BACKGROUND_RESTRICTED);
            ui.warningAction = s.get(UiStrings.Key.ACTION_OPEN);
            ui.warningRun = new Action(Act.OPEN_BATTERY_PAGE);
        }

        // Home Connect & Access cards
        String code = in.pairingCode;
        ui.codeText = code == null || code.length() != 6 ? "" : code.substring(0, 3) + " " + code.substring(3);
        long lockMs = st.pairingLockedUntilElapsed <= 0L ? 0L
                : Math.max(0L, st.pairingLockedUntilElapsed - in.elapsedNow);
        if (st.pairingLockedUntilElapsed == Long.MAX_VALUE) {
            ui.pairingLockText = s.get(UiStrings.Key.PAIRING_RESET_REQUIRED);
        } else if (lockMs > 0) {
            if (lockMs < 60_000L) {
                ui.pairingLockText = s.get(UiStrings.Key.PAIRING_LOCK_LESS_THAN_MINUTE);
            } else {
                int minutes = (int) ((lockMs + 59_999L) / 60_000L);
                ui.pairingLockText = s.plural(UiStrings.PluralKey.PAIRING_LOCK_MINUTES, minutes, minutes);
            }
        }

        String url = st.mcpUrl;
        ui.hasUrl = !url.isEmpty();
        ui.urlText = ui.hasUrl ? url : s.get(UiStrings.Key.MCP_URL_PLACEHOLDER);

        if (live && st.tsOnline && !paused && ui.hasUrl) {
            if (lockMs == 0) ui.setupPrompt = s.get(UiStrings.Key.RELAY_SETUP_PROMPT, url);
            if (clients > 0) {
                ui.firstPrompt = s.get(UiStrings.Key.PROMPT_FIRST);
            }
            ui.agentHint = s.get(clients > 0 ? UiStrings.Key.AGENT_HINT_PAIRED : UiStrings.Key.AGENT_HINT_FUNNEL);
        }

        List<BridgeState.ConnectedClient> clientList = st.connectedClients;
        if (clients < 0) {
            ui.clientsText = s.get(UiStrings.Key.CLIENTS_CHECKING);
        } else if (clients == 0) {
            ui.clientsText = s.get(UiStrings.Key.CLIENTS_NONE);
        } else if (!clientList.isEmpty() || names.isEmpty()) {
            ui.clientsText = s.get(UiStrings.Key.CLIENTS_CONNECTED_COUNT, clients);
        } else {
            ui.clientsText = s.get(UiStrings.Key.CLIENTS_CONNECTED_WITH_NAMES, clients, names);
        }
        ui.canRevoke = clients > 0;
        ui.st = st;
        ui.clientList = clientList;
        ui.guardOn = in.guardOn;
        ui.overlayOn = in.overlayOn;

        // ---- Settings views
        ui.webhook(in.webhookConfigured, paused, in.webhookTesting, st.webhookLast, st.webhookLastOk, s);

        ui.showChecks = in.checksExpanded || done < 5;
        ui.checksSummary = s.get(ui.showChecks ? UiStrings.Key.CHECKS_SUMMARY_HIDE : UiStrings.Key.CHECKS_SUMMARY_SHOW,
                done);
        ui.checksTone = done == 5 ? Tone.ACCENT : Tone.AMBER;

        ui.updates(in, s);
        return ui;
    }

    private void updates(Inputs in, UiStrings s) {
        homeVersion = in.lastUpdatedTime.isEmpty() ? s.get(UiStrings.Key.HOME_VERSION, in.appVersion)
                : s.get(UiStrings.Key.HOME_VERSION_UPDATED, in.appVersion, in.lastUpdatedTime);
        boolean official = !UpdateRules.NOT_OFFICIAL.equals(in.updateBlocker);
        updatePermissionMissing = UpdateRules.PERMISSION_MISSING.equals(in.updateBlocker);
        updateVisible = !st.updateLatest.isEmpty();
        if (updateVisible) {
            updateTitle = s.get(UiStrings.Key.UPDATE_AVAILABLE_TITLE, st.updateLatest);
            updateDetailTone = Tone.DIM;
            switch (st.updatePhase) {
                case UpdateRules.DOWNLOADING:
                    updateDetail = s.get(UiStrings.Key.UPDATE_DOWNLOADING, st.updatePercent);
                    break;
                case UpdateRules.INSTALLING:
                    updateDetail = s.get(UiStrings.Key.UPDATE_INSTALLING);
                    break;
                case UpdateRules.CONFIRM:
                    updateDetail = s.get(UiStrings.Key.UPDATE_WAITING);
                    updateAction = s.get(UiStrings.Key.ACTION_CONTINUE);
                    updateRun = new Action(Act.CONTINUE_UPDATE);
                    break;
                default:
                    if (!official) {
                        updateDetail = s.get(UiStrings.Key.UPDATE_NOT_OFFICIAL);
                        updateAction = s.get(UiStrings.Key.ACTION_RELEASE_PAGE);
                        updateRun = new Action(Act.OPEN_WEB, UpdateRules.LATEST);
                    } else if (!st.updateError.isEmpty()) {
                        updateDetail = updateErrorText(st.updateError, s);
                        updateDetailTone = Tone.AMBER;
                        updateAction = s.get(UiStrings.Key.ACTION_RETRY);
                        updateRun = new Action(Act.START_UPDATE);
                    } else {
                        updateDetail = s.get(UiStrings.Key.UPDATE_AVAILABLE_DETAIL, in.appVersion);
                        updateAction = s.get(UiStrings.Key.ACTION_UPDATE);
                        updateRun = new Action(Act.START_UPDATE);
                    }
            }
        }

        updateStatusTone = Tone.DIM;
        updateStatusAction = s.get(UiStrings.Key.ACTION_CHECK_NOW);
        updateStatusRun = st.updateChecking ? null : new Action(Act.CHECK_UPDATE);
        if (updateVisible) {
            updateStatus = updateTitle + "\n" + updateDetail;
            updateStatusTone = updateDetailTone;
            if (updateAction != null) updateStatusAction = updateAction;
            updateStatusRun = updateRun;
        } else if (st.updateChecking) {
            updateStatus = s.get(UiStrings.Key.UPDATE_STATUS_CHECKING);
        } else if (st.updateCheckFailed) {
            updateStatus = s.get(UiStrings.Key.UPDATE_STATUS_FAILED);
            updateStatusTone = Tone.AMBER;
        } else if (st.updateCheckedAt > 0L) {
            updateStatus = s.get(UiStrings.Key.UPDATE_STATUS_CURRENT, in.appVersion, in.updateCheckedTime);
        } else {
            updateStatus = s.get(UiStrings.Key.UPDATE_STATUS_NEVER, in.appVersion);
        }
    }

    private static String updateErrorText(String code, UiStrings s) {
        switch (code) {
            case UpdateRules.DOWNLOAD_FAILED:
                return s.get(UiStrings.Key.UPDATE_ERROR_DOWNLOAD);
            case UpdateRules.NO_APK:
                return s.get(UiStrings.Key.UPDATE_ERROR_NO_APK);
            case UpdateRules.VERIFY_FAILED:
                return s.get(UiStrings.Key.UPDATE_ERROR_VERIFY);
            case UpdateRules.STORAGE_FULL:
                return s.get(UiStrings.Key.UPDATE_ERROR_STORAGE);
            case UpdateRules.DECLINED:
                return s.get(UiStrings.Key.UPDATE_ERROR_DECLINED);
            case UpdateRules.CANCELLED:
                return s.get(UiStrings.Key.UPDATE_ERROR_CANCELLED);
            case UpdateRules.NOT_APPROVED:
                return s.get(UiStrings.Key.UPDATE_ERROR_NOT_APPROVED);
            case UpdateRules.BUSY:
                return s.get(UiStrings.Key.UPDATE_ERROR_BUSY);
            default:
                return s.get(UiStrings.Key.UPDATE_ERROR_INSTALL);
        }
    }

    private void statusButton(String label, boolean primary, Action run) {
        this.statusAction = label;
        this.statusPrimary = primary;
        this.statusRun = run;
    }

    private void webhook(boolean configured, boolean paused, boolean testing, String last, boolean lastOk, UiStrings s) {
        webhookBadge = s.get(!configured ? UiStrings.Key.WEBHOOK_BADGE_OFF
                : (paused ? UiStrings.Key.WEBHOOK_BADGE_PAUSED : UiStrings.Key.WEBHOOK_BADGE_ON));
        webhookBadgeTone = !configured ? Tone.DIM : (paused ? Tone.AMBER : Tone.ACCENT);

        webhookLineTone = Tone.DIM;
        if (testing) {
            webhookLine = s.get(UiStrings.Key.WEBHOOK_STATUS_TESTING);
        } else if (!configured) {
            webhookLine = s.get(UiStrings.Key.WEBHOOK_STATUS_OFF);
        } else if (last.isEmpty()) {
            webhookLine = s.get(paused ? UiStrings.Key.WEBHOOK_STATUS_PAUSED_IDLE : UiStrings.Key.WEBHOOK_STATUS_ACTIVE_IDLE);
        } else {
            webhookLine = paused ? s.get(UiStrings.Key.WEBHOOK_STATUS_PAUSED_LAST, last) : last;
            webhookLineTone = lastOk ? Tone.ACCENT : Tone.AMBER;
        }
        webhookTestEnabled = !testing;
    }

    /** How long the certificate has been on its way, for a line that starts with prefix. */
    static String certWait(String prefix, long since, long elapsedNow) {
        return certWait(prefix, since, elapsedNow, UiStrings.english());
    }

    static String certWait(String prefix, long since, long elapsedNow, UiStrings s) {
        long sec = since > 0L ? Math.max(0L, (elapsedNow - since) / 1000L) : 0L;
        if (sec >= 60L) {
            return s.get(UiStrings.Key.CERT_WAIT_SLOW, prefix, sec);
        }
        return sec > 0L
                ? s.get(UiStrings.Key.CERT_WAIT_ELAPSED, prefix, sec)
                : s.get(UiStrings.Key.CERT_WAIT_INITIAL, prefix);
    }

    private static final int MAX_CERT_ERROR_CHARS = 140;

    /** What tsfunnel says while a certificate authority's limit holds (relay/client/cert.go). */
    private static final java.util.regex.Pattern LIMIT_UNTIL =
            java.util.regex.Pattern.compile("rate limit reached; retry after (\\S+Z)");

    /** A wait up to this long is "soon", not a number of hours. */
    private static final long LIMIT_SOON_MS = 30 * 60_000L;

    /** The plain words for a used-up limit and the hours left, or "" when raw does not say when it ends. */
    static String certLimitNotice(String raw, long wallNow, UiStrings s) {
        java.util.regex.Matcher m = LIMIT_UNTIL.matcher(raw == null ? "" : raw);
        if (!m.find()) return "";
        long until;
        try {
            until = java.time.Instant.parse(m.group(1)).toEpochMilli();
        } catch (java.time.DateTimeException e) {
            return "";
        }
        if (until - wallNow <= LIMIT_SOON_MS) return s.get(UiStrings.Key.CERT_ERROR_RATE_LIMIT);
        long hours = Math.max(1L, (until - wallNow + 3_599_999L) / 3_600_000L);
        return s.get(UiStrings.Key.CERT_ERROR_RATE_LIMIT_HOURS, hours);
    }

    static String certErrorDetail(String rawError, long wallNow, UiStrings s) {
        String limit = certLimitNotice(rawError, wallNow, s);
        if (!limit.isEmpty()) return limit;
        String clean = rawError == null ? "" : rawError.trim();
        if (clean.isEmpty()) return s.get(UiStrings.Key.CERT_ERROR_GENERIC);
        String lower = clean.toLowerCase(java.util.Locale.US);
        String hint;
        if (lower.contains("429") || lower.contains("too many requests")
                || lower.contains("ratelimited") || lower.contains("rate limit")) {
            hint = s.get(UiStrings.Key.CERT_ERROR_RATE_LIMIT);
        } else if (lower.contains("timeout") || lower.contains("deadline")
                || lower.contains("lookup") || lower.contains("no such host")
                || lower.contains("unreachable") || lower.contains("refused")
                || lower.contains("reset") || lower.contains("no route")
                || lower.contains("dial") || lower.contains("eof")) {
            hint = s.get(UiStrings.Key.CERT_ERROR_NETWORK);
        } else {
            hint = s.get(UiStrings.Key.CERT_ERROR_GENERIC);
        }
        String clipped = clean.length() > MAX_CERT_ERROR_CHARS
                ? clean.substring(0, MAX_CERT_ERROR_CHARS) + "…"
                : clean;
        return hint + "\n" + clipped;
    }
}
