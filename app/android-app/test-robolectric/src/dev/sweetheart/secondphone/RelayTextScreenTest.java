package dev.sweetheart.secondphone;

import java.util.Arrays;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/**
 * What a person reads on the default (relay) install: Finish setup, Home and
 * the approval prompt. Kept short on purpose; the recorded file shows how
 * much text each screen carries.
 */
@RunWith(RobolectricTestRunner.class)
public class RelayTextScreenTest {
    private static final String MCP = "https://k7x2m.sp.log8.kr/mcp";

    @Before
    public void freshRelayInstall() {
        TestApp.reset();
    }

    @Test
    public void relaySetupHomeAndApproval() {
        Transcript log = new Transcript();
        Screen s = Screen.launch(log);
        s.showAll("first launch on the relay, nothing allowed");
        s.tap("Allow Notifications");
        s.allow(true, false, false, false).show("notifications allowed");
        s.tap("Open Accessibility Settings");
        s.tap("Open App Info");
        s.allow(true, true, false, false).tap("Open Notification Access");
        s.listenerNotConnected().show("notification access is on but not connected yet");
        s.allow(true, true, true, false).show("only battery left");
        s.tap("Allow Background Use");
        s.allow(true, true, true, true);
        s.state("the relay is live", e -> {
            e.funnelReady = true;
            e.tsOnline = true;
            e.mcpUrl = MCP;
            e.lastStatus = "Serving MCP through the relay.";
        }).showAll("all ready: Home");
        s.tap("Connect a new AI");
        TestApp.openPairingFixture(); // the code is random: a fixed one keeps the record stable
        s.refresh().show("a code for a new AI");
        s.state("an AI waits for a tap on the phone", e -> e.phoneApproval = new BridgeState.PhoneApproval("ref1",
                "Claude Code (secondphone)", "localhost", "phone:read phone:control", Arrays.asList("27", "64", "13")));
        ReflectionHelpers.callInstanceMethod(s.activity, "showPhoneApproval");
        s.refresh();
        Golden.check("screen-relay-text", log.text());
    }

    @org.junit.After
    public void clearTheRequest() {
        // TestApp.reset does not clear it, and a later test would see it.
        BridgeState.update(e -> e.phoneApproval = null);
    }
}
