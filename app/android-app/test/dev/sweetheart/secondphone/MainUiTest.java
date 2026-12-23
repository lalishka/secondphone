package dev.sweetheart.secondphone;

/** What the main screen shows for a given state, worked out without a view. */
final class MainUiTest {
    private static final long NOW = 1_765_500_000L;

    static void run() {
        relayStates();
        certificate();
        setup();
        cards();
        updates();
        localized();
        BridgeState.update(bs -> reset(bs));
    }

    private static void reset(BridgeState.Editor bs) {
        bs.funnelReady = false;
        bs.mcpUrl = "";
        bs.lastStatus = "Starting…";
        bs.setupError = "";
        bs.certProvisioning = false;
        bs.certProvisioningSince = 0L;
        bs.certError = "";
        bs.tsOnline = true;
        bs.recentBackgroundKillNotice = "";
        bs.clientCount = -1;
        bs.ownerSessionCount = -1;
        bs.clientNames = "";
        bs.pairingLockedUntilElapsed = 0L;
        bs.webhookLast = "";
        bs.webhookLastOk = true;
        bs.updateLatest = "";
        bs.updateCheckedAt = 0L;
        bs.updateChecking = false;
        bs.updateCheckFailed = false;
        bs.updatePhase = UpdateRules.IDLE;
        bs.updatePercent = 0;
        bs.updateError = "";
    }

    /** A phone with every permission granted, in the state setup prepares. */
    private static MainUi.Inputs inputs(BridgeState.Edit setup) {
        MainUi.Inputs in = new MainUi.Inputs();
        in.st = BridgeState.update(bs -> {
            reset(bs);
            setup.apply(bs);
        });
        in.relayMode = true;
        in.notifOk = true;
        in.accessOk = true;
        in.listenerOk = true;
        in.batteryOk = true;
        in.setupCompletedOnce = true;
        in.activeTab = MainUi.TAB_HOME;
        in.manualSetupStep = -1;
        in.sdk = 36;
        in.elapsedNow = 100_000L;
        in.nowSeconds = NOW;
        in.pairingCode = "123456";
        in.appVersion = "0.7.19";
        in.updateBlocker = "";
        in.updateCheckedTime = "noon";
        return in;
    }

    private static void relayStates() {
        MainUi.Inputs in = inputs(bs -> {
            bs.mcpUrl = "https://example.org/mcp";
            bs.clientCount = 1;
            bs.funnelReady = true;
            TsEvents.apply(bs, "RELAY_OFFLINE", false, true, 0, UiStrings.english());
        });
        MainUi ui = MainUi.of(in);
        Check.eq("Offline", ui.statusTitle, "a dropped relay is offline even when an address remains");
        Check.eq("1 paired", ui.clientsText, "paired grants can persist offline");
        Check.eq(null, ui.setupPrompt, "offline cannot invite a new agent");
        in.paused = true;
        ui = MainUi.of(in);
        Check.eq("Paused", ui.statusTitle, "pause has priority");
        Check.that(ui.statusPrimary && ui.statusRun.act == MainUi.Act.TOGGLE_PAUSE, "and puts Resume forward");
        in.paused = false;
        in.st = BridgeState.update(bs -> TsEvents.apply(bs, "RELAY_ONLINE", false, true, 0, UiStrings.english()));
        Check.that(!MainUi.of(in).live, "wait for the certificate before showing connected");
        in.st = BridgeState.update(bs -> TsEvents.apply(bs, "RELAY_READY", false, true, 0, UiStrings.english()));
        Check.eq("Connected", MainUi.of(in).statusTitle, "relay and TLS ready");
    }

    /** A phone that cannot get its certificate yet: what is wrong, and when it is tried again. */
    private static void certificate() {
        MainUi.Inputs in = inputs(bs -> {
            bs.certProvisioning = true;
            bs.certProvisioningSince = 30_000L;
        });
        Check.that(MainUi.of(in).statusDetail.contains("70s"), "a slow certificate shows how long it has taken");
        in.st = BridgeState.update(bs -> bs.certError = "acme.GetReg: i/o timeout");
        MainUi ui = MainUi.of(in);
        Check.eq(MainUi.Status.RETRYING, ui.status, "a failure is retried");
        Check.that(ui.statusDetail.contains("i/o timeout"), "and shows the root error");
        Check.eq(ui.statusDetail, ui.tsSubProgress, "in the setup step too");

        in.st = BridgeState.update(bs -> bs.certError = "certificate authority rate limit reached; retry after 2026-12-22T14:00:00Z");
        in.wallNow = java.time.Instant.parse("2026-12-22T10:30:00Z").toEpochMilli();
        Check.that(MainUi.of(in).statusDetail.contains("in about 4 h"), "a used-up limit says how long");
        in.wallNow = java.time.Instant.parse("2026-12-23T00:00:00Z").toEpochMilli();
        Check.that(MainUi.of(in).statusDetail.contains("in about 1 h"), "a time that has passed is never zero or negative");
        for (String odd : new String[] {null, "rate limit reached; retry after 2026-99-99T00:00:00Z"}) {
            Check.eq("", MainUi.certLimitNotice(odd, 0L, UiStrings.english()), "no time to show: " + odd);
        }
    }

    private static void setup() {
        MainUi.Inputs in = inputs(bs -> { });
        in.setupCompletedOnce = false;
        in.accessOk = false;
        in.listenerOk = false;
        MainUi ui = MainUi.of(in);
        Check.that(ui.showFirstRunSetup && !ui.markSetupCompleted, "an unfinished first run shows the setup");
        Check.that(!ui.canSkipSetup, "cannot skip before the relay is live");
        Check.eq(1, ui.activeSetupIdx, "opened at the first step still to do");
        Check.that(ui.needRestricted, "with the restricted-settings help on Android 13 and later");
        Check.eq("Setup incomplete · 2/5 ready", ui.warningText, "the Home warning counts ready checks");
        Check.eq(2, ui.missingChecks.size(), "and lists every missing permission");
        Check.eq(MainUi.Act.SHOW_CHECKS, ui.warningRun.act, "with a way to the checks");

        in.manualSetupStep = 2;
        Check.eq(2, MainUi.of(in).activeSetupIdx, "a step unfolded by hand stays open while it is to do");
        in.manualSetupStep = 0;
        Check.eq(1, MainUi.of(in).activeSetupIdx, "but not once it is done");
        in.sdk = 32;
        Check.that(!MainUi.of(in).needRestricted, "before Android 13 there is no restricted-settings help");

        in = inputs(bs -> bs.funnelReady = true);
        in.listenerOk = false;
        in.listenerGranted = true;
        ui = MainUi.of(in);
        Check.eq("Setup incomplete · 4/5 ready", ui.warningText, "a listener that is not connected is not ready");
        Check.eq("Notification access not connected", ui.missingChecks.get(0).label, "and is named as not connected");
        Check.that(!ui.needRestricted, "access is granted already, so there is no restricted-settings help");
        in.listenerGranted = false;
        ui = MainUi.of(in);
        Check.eq("Notification access", ui.missingChecks.get(0).label, "unlike access that is off");
        Check.that(ui.needRestricted, "which may need the restricted-settings help");

        in = inputs(bs -> bs.funnelReady = true);
        in.setupCompletedOnce = false;
        in.manualSetupStep = 3;
        ui = MainUi.of(in);
        Check.that(ui.markSetupCompleted && !ui.showFirstRunSetup, "five of five completes the setup");
        Check.eq(-1, ui.manualSetupStep, "and folds the step that was open");

        in.batteryOk = false;
        ui = MainUi.of(in);
        Check.that(!ui.markSetupCompleted && ui.showFirstRunSetup,
                "a live server does not skip first-run setup while permissions are still missing");
        Check.that(ui.canSkipSetup, "but offers an opt-in escape hatch once the relay is live");
        Check.eq(3, ui.manualSetupStep, "and leaves the open step alone");
    }

    private static void cards() {
        MainUi.Inputs in = inputs(bs -> {
            bs.pairingLockedUntilElapsed = 100_000L + 61_000L;
            bs.clientCount = 1;
            bs.clientNames = "Claude";
            bs.webhookLast = "Delivered";
            bs.webhookLastOk = false;
        });
        in.webhookConfigured = true;
        MainUi ui = MainUi.of(in);
        Check.eq("123 456", ui.codeText, "the pairing code is shown in two halves");
        Check.eq("Pairing is locked for 2 minutes after wrong codes. If that was not you, someone else is guessing.",
                ui.pairingLockText, "a lock shows the minutes left, rounded up");
        Check.eq("1 paired · Claude", ui.clientsText, "clients are counted and named");
        Check.that(ui.canRevoke && !ui.hasUrl, "they can be revoked; there is no address to copy yet");
        Check.that("Delivered".equals(ui.webhookLine) && ui.webhookLineTone == MainUi.Tone.AMBER,
                "and a failed delivery shows in amber");

        in = inputs(bs -> bs.pairingLockedUntilElapsed = 100_000L + 30_000L);
        ui = MainUi.of(in);
        Check.that(ui.pairingLockText.startsWith("Pairing is locked for less than a minute"), "a short lock says so");
        in.elapsedNow = 200_000L;
        Check.eq(null, MainUi.of(in).pairingLockText, "a lock that has run out is not shown");

        // A browser signed in to the owner pages is access too: Revoke All signs it out.
        in = inputs(bs -> {
            bs.clientCount = 0;
            bs.ownerSessionCount = 1;
        });
        ui = MainUi.of(in);
        Check.that(ui.canRevoke, "an owner browser alone still offers Revoke All");
        in = inputs(bs -> {
            bs.clientCount = 0;
            bs.ownerSessionCount = 0;
        });
        Check.that(!MainUi.of(in).canRevoke, "nobody with access: nothing to revoke");
        in = inputs(bs -> bs.ownerSessionCount = -1);
        Check.that(!MainUi.of(in).canRevoke, "unknown counts offer nothing either");
    }

    private static void updates() {
        MainUi ui = MainUi.of(inputs(bs -> { }));
        Check.that(!ui.updateVisible, "no new version: no card on Home");
        Check.eq(MainUi.Act.CHECK_UPDATE, ui.updateStatusRun.act, "a check can be started");
        Check.eq(null, MainUi.of(inputs(bs -> bs.updateChecking = true)).updateStatusRun, "one check at a time");
        ui = MainUi.of(inputs(bs -> { bs.updateCheckedAt = 1L; bs.updateCheckFailed = true; }));
        Check.eq(MainUi.Tone.AMBER, ui.updateStatusTone, "a failed check does not pass for an answer");

        ui = MainUi.of(inputs(bs -> bs.updateLatest = "0.8.0"));
        Check.that(ui.updateVisible && ui.updateRun.act == MainUi.Act.START_UPDATE, "a new version can be installed from Home");
        ui = MainUi.of(inputs(bs -> { bs.updateLatest = "0.8.0"; bs.updatePhase = UpdateRules.DOWNLOADING; }));
        Check.that(ui.updateRun == null && ui.updateStatusRun == null, "nothing to tap while it runs");
        ui = MainUi.of(inputs(bs -> { bs.updateLatest = "0.8.0"; bs.updatePhase = UpdateRules.CONFIRM; }));
        Check.eq(MainUi.Act.CONTINUE_UPDATE, ui.updateRun.act, "Android's question can be brought back");
        for (String code : new String[] {UpdateRules.DOWNLOAD_FAILED, UpdateRules.NO_APK, UpdateRules.VERIFY_FAILED,
                UpdateRules.STORAGE_FULL, UpdateRules.DECLINED, UpdateRules.CANCELLED, UpdateRules.INSTALL_FAILED}) {
            ui = MainUi.of(inputs(bs -> { bs.updateLatest = "0.8.0"; bs.updateError = code; }));
            Check.eq("Try again", ui.updateAction, code + " can be tried again");
        }

        MainUi.Inputs in = inputs(bs -> bs.updateLatest = "0.8.0");
        in.updateBlocker = UpdateRules.PERMISSION_MISSING;
        Check.eq(MainUi.Act.START_UPDATE, MainUi.of(in).updateRun.act, "Update asks for the missing permission");
        in.updateBlocker = UpdateRules.NOT_OFFICIAL;
        ui = MainUi.of(in);
        Check.eq(MainUi.Act.OPEN_WEB, ui.updateRun.act, "a copy that cannot update is only offered the release page");
        Check.eq("https://github.com/sweetheart-dev/secondphone/releases/latest", ui.updateRun.url, "which is a fixed address");
    }

    private static void localized() {
        java.io.File koFile = new java.io.File(UiStrings.XmlLoader.locateResDir(), "values-ko/strings.xml");
        MainUi.Inputs in = inputs(bs -> {
            bs.funnelReady = true;
            bs.clientCount = 2;
            bs.recentBackgroundKillNotice = BridgeState.BG_KILL_LOW_MEMORY;
        });
        in.strings = UiStrings.XmlLoader.load(koFile, UiStrings.english());
        MainUi ui = MainUi.of(in);
        Check.eq("연결됨", ui.statusTitle, "Korean text comes from strings.xml");
        Check.that(ui.statusDetail.contains("AI 2개"), "with its plurals");
        // The notice stays English in BridgeState (for phone_status) and is translated only where it is shown.
        Check.eq("메모리 부족으로 Android가 세컨폰을 중지했습니다. 배터리 사용을 제한 없음으로 유지하세요.",
                ui.warningText, "the stop notice is translated on the screen");
        Check.eq(BridgeState.BG_KILL_LOW_MEMORY,
                StatusIssues.collect(in.st, true, true, true, true, true, NOW).get(0).userAction,
                "and stays English for phone_status");
    }
}
