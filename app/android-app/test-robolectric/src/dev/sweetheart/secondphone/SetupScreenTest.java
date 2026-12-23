package dev.sweetheart.secondphone;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

/** The first-run setup screen, step by step, as the recorded file has it. */
@RunWith(RobolectricTestRunner.class)
public class SetupScreenTest {
    private static final String MCP = "https://k7x2m.sp.log8.kr/mcp";

    @Before
    public void freshInstall() {
        TestApp.reset();
    }

    @Test
    public void liveInstallWithoutPermissionsKeepsSetupUntilOptOut() {
        Transcript log = new Transcript();
        log.step("state: the listener is already up while local permissions are still missing");
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.mcpUrl = MCP;
            e.lastStatus = "Serving MCP through the relay.";
        });
        Screen s = Screen.launch(log);
        s.showAll("Setup stays visible until all 5 are ready, with an opt-in continue link");
        s.tap("Continue without all permissions →").showAll("Home, with a persistent multi-item checklist");
        s.tap("Accessibility service");
        s.tap("Notification access");
        s.tap("Checks").showAll("Checks opens Settings with System checks expanded");
        s.tap("Allow", 0);
        s.tap("Open Settings", 0);
        s.tap("Open Settings", 1);
        s.tap("Allow", 1);
        s.tap("Open App Info");
        s.tap("System checks").show("the checks stay open while something is missing");
        s.back().show("back goes Home");

        Golden.check("screen-setup-skipped", log.text());
    }
}
