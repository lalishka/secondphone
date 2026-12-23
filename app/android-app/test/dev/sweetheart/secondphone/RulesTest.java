package dev.sweetheart.secondphone;

import java.util.List;

/** The rules the service follows without asking Android anything: events, the alert, status issues. */
final class RulesTest {
    static void run() {
        events();
        alerts();
        issues();
        BridgeState.update(bs -> reset(bs));
    }

    private static void reset(BridgeState.Editor bs) {
        bs.funnelReady = false;
        bs.mcpUrl = "";
        bs.certProvisioning = false;
        bs.certProvisioningSince = 0L;
        bs.certError = "";
        bs.tsOnline = true;
        bs.recentBackgroundKillNotice = "";
    }

    /** Applies one event to a state prepared by setup, and hands back what the service is told to do. */
    private static TsEvents.Outcome apply(BridgeState.Edit setup, String event) {
        TsEvents.Outcome[] out = new TsEvents.Outcome[1];
        BridgeState.update(bs -> {
            reset(bs);
            setup.apply(bs);
            out[0] = TsEvents.apply(bs, event, 5000L, null);
        });
        return out[0];
    }

    private static void events() {
        TsEvents.Outcome o = apply(bs -> { }, "MCP_URL= https://p.ts.net/mcp ");
        Check.eq("https://p.ts.net/mcp", BridgeState.get().mcpUrl, "MCP_URL keeps the trimmed link");
        Check.that(!o.refreshAlert, "and no alert refresh");

        o = apply(bs -> { }, "CERT_PROVISIONING=p.ts.net");
        Check.that(BridgeState.get().certProvisioning, "CERT_PROVISIONING marks the certificate as on its way");
        Check.eq(5000L, BridgeState.get().certProvisioningSince, "from the time of the first such event");
        o = apply(bs -> bs.certProvisioningSince = 1000L, "CERT_PROVISIONING=p.ts.net");
        Check.eq(1000L, BridgeState.get().certProvisioningSince, "a second one keeps the first time");
        o = apply(bs -> bs.certProvisioning = true, "CERT_ERROR=acme.GetReg: i/o timeout");
        Check.eq("acme.GetReg: i/o timeout", BridgeState.get().certError, "CERT_ERROR records the last error");
        Check.eq("Certificate request failed, retrying: acme.GetReg: i/o timeout", o.status, "and the status names it");
        o = apply(bs -> bs.certProvisioning = true, "CERT_ERROR=certificate authority rate limit reached; retry after "
                + java.time.Instant.now().plusSeconds(5 * 3600 - 60));
        Check.that(o.status.startsWith("The certificate authority's limit is reached") && o.status.contains("in about 5 h"),
                "a used-up limit says when the phone tries again: " + o.status);
        o = apply(bs -> {
            bs.certProvisioning = true;
            bs.certError = "acme.GetReg: i/o timeout";
        }, "CERT_PROVISIONING=p.ts.net");
        Check.eq("acme.GetReg: i/o timeout", BridgeState.get().certError,
                "a retry keeps the last cert error visible until it succeeds");
        o = apply(bs -> {
            bs.certProvisioning = true;
            bs.certError = "acme.GetReg: i/o timeout";
        }, "CERT_READY=p.ts.net");
        Check.eq("", BridgeState.get().certError, "CERT_READY clears the cert error");

        o = apply(bs -> bs.certError = "x", "noise MCP_URL=https://p.ts.net/mcp");
        Check.eq("", BridgeState.get().mcpUrl, "a marker that does not open the line is no event");
        Check.eq("x", BridgeState.get().certError, "and leaves the state alone");
        Check.that(o.status == null && !o.refreshAlert, "and asks for nothing");
    }

    private static Alerts.Alert pick(BridgeState.Edit setup, boolean setupDone, boolean batteryOk) {
        return Alerts.pick(BridgeState.update(bs -> {
            reset(bs);
            setup.apply(bs);
        }), setupDone, batteryOk);
    }

    private static void alerts() {
        Check.eq(null, pick(bs -> { }, false, false), "nothing to say before setup is done");
        Check.eq("battery_opt", pick(bs -> { }, true, false).key, "battery optimization after setup");
        Check.eq(null, pick(bs -> { }, true, true), "nothing to say when all is well");
        Check.eq("bg_kill:stopped", pick(bs -> bs.recentBackgroundKillNotice = "stopped", true, true).key, "the stop notice comes last");
    }

    private static String codes(List<StatusIssues.Issue> issues) {
        StringBuilder sb = new StringBuilder();
        for (StatusIssues.Issue i : issues) sb.append(sb.length() > 0 ? "," : "").append(i.code);
        return sb.toString();
    }

    private static void issues() {
        BridgeState ok = BridgeState.update(bs -> reset(bs));
        Check.eq("", codes(StatusIssues.collect(ok, true, true, true, true, true)), "nothing to report when all is well");
        Check.eq("accessibility_disabled,notification_listener_disabled,battery_optimization_active,post_notifications_denied",
                codes(StatusIssues.collect(ok, false, false, false, false, false)), "the four checks, in order");
        Check.eq("notification_listener_unbound",
                codes(StatusIssues.collect(ok, true, false, true, true, true)),
                "granted but not connected is its own issue");
        Check.eq("",
                codes(StatusIssues.collect(ok, true, true, false, true, true)),
                "revoked but still connected works, so nothing to report");
        BridgeState bad = BridgeState.update(bs -> {
            bs.recentBackgroundKillNotice = "stopped";
        });
        List<StatusIssues.Issue> got = StatusIssues.collect(bad, true, true, true, true, true);
        Check.eq("background_kill_detected", codes(got), "Android stopped the app");
        Check.eq("stopped", got.get(0).userAction, "the stop notice is passed on as written");
    }
}
