package dev.sweetheart.secondphone;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

/** The Settings tab: network mode, hostname, the notification webhook and the system checks. */
@RunWith(RobolectricTestRunner.class)
public class SettingsScreenTest {
    // The order of the fields on the Settings tab.
    private static final int HOSTNAME = 0;
    private static final int WEBHOOK_URL = 1;
    private static final int WEBHOOK_SECRET = 2;
    private static final int WEBHOOK_APPS = 3;

    @Before
    public void installedSetUpAndLive() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.mcpUrl = "https://droidpod.tail1234.ts.net/mcp";
            e.lastStatus = "Serving MCP over Tailscale Funnel.";
            e.clientCount = 0;
        });
    }

    @Test
    public void networkAndChecks() {
        Transcript log = new Transcript();
        Screen s = Screen.launch(log);
        s.tap("Settings").showAll("Settings, everything in order");

        s.tap("System checks").show("checks opened");
        s.tap("System checks").show("checks closed");
        s.allow(true, false, true, false).show("two checks fail: they open by themselves");
        s.allow(true, true, true, true).show("and close again");
        s.listenerNotConnected().show("notification access is on but not connected");
        s.allow(true, true, true, true).show("connected again");

        s.tap("Public Funnel").show("the mode that is already on");
        s.tap("Tailnet Only").show("Tailnet Only");
        s.tap("Public Funnel").show("Public Funnel again");

        s.type(HOSTNAME, " My Phone_2! ");
        s.tap("Save & Restart").show("a hostname is cleaned before it is saved");
        s.type(HOSTNAME, "---");
        s.tap("Save & Restart").show("a hostname with nothing usable in it");

        s.state("the listener is down", e -> e.funnelReady = false).show("the Tailscale check opens while it is not live");

        s.note("preference: a saved Tailscale auth key");
        TestApp.prefs().edit().putString(Prefs.KEY_AUTHKEY, "tskey-auth-stale").commit();
        s.tap("Reset");
        s.dismissDialog();
        s.tap("Reset");
        s.confirmDialog().show("resetting the Tailscale node clears state and restarts");

        s.back().show("back goes Home");
        s.back();

        Golden.check("screen-settings", log.text());
    }

    @Test
    public void webhook() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.tap("Settings").showAll("Settings, webhook off");

            s.tap("Send Test").show("a test with no URL");
            s.type(WEBHOOK_URL, "example.com/hook");
            s.tap("Save").show("a URL without http or https");
            s.type(WEBHOOK_URL, "  https://hooks.example.com/droidpod?token=abc123  ");
            s.type(WEBHOOK_SECRET, " s3cret-value ");
            s.type(WEBHOOK_APPS, "com.whatsapp  com.kakao.talk,,org.telegram.*");
            s.tap("Save").show("saved");

            s.state("a notification was delivered", e -> {
                e.webhookLast = "Last notification: 200 OK · 08:15";
                e.webhookLastOk = true;
            }).show("the last delivery, accepted");
            s.state("a notification was refused", e -> {
                e.webhookLast = "Last notification failed: 503 Service Unavailable · 08:16";
                e.webhookLastOk = false;
            }).show("the last delivery, refused");
            s.note("preference: paused");
            TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
            s.refresh().show("paused, with a last delivery");
            s.state("no delivery yet", e -> {
                e.webhookLast = "";
                e.webhookLastOk = true;
            }).show("paused, nothing delivered");
            s.note("preference: not paused");
            TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, false).commit();
            s.refresh().show("active again");

            tsfunnel.answer("/control/webhook", 200, "{\"ok\":true,\"status\":204}").hold("/control/webhook");
            s.tap("Send Test").show("while the test is on its way");
            tsfunnel.release();
            s.then("the receiver accepts it").show("test accepted");

            tsfunnel.answer("/control/webhook", 200, "{\"ok\":false,\"status\":500,\"error\":\"500 Internal Server Error\"}");
            s.tap("Send Test").show("test refused by the receiver");
            tsfunnel.answer("/control/webhook", 200, "{\"ok\":false}");
            s.tap("Send Test").show("test with no answer from the receiver");
            tsfunnel.close();
            s.note("tsfunnel stops");
            s.tap("Send Test").show("test while the server is down");

            s.type(WEBHOOK_URL, "");
            s.tap("Save").show("an empty URL turns the webhook off");

            Golden.check("screen-settings-webhook", log.text());
        }
    }

    private static final String SHARE = "{\"name\":\"kakao_share_send\",\"description\":\"Shares one message\","
            + "\"created_by\":\"\",\"recipe\":true,\"enabled\":true,\"run_count\":3,"
            + "\"code_hash\":\"d41y0000\"}";
    private static final String TIDY = "{\"name\":\"tidy\",\"description\":\"\",\"created_by\":\"Claude\","
            + "\"recipe\":false,\"enabled\":true,\"run_count\":0,\"code_hash\":\"71d10000\"}";

    /** tsfunnel's control status with a built-in recipe and saved scripts. */
    private static String scriptsStatus(String... scripts) {
        return "{\"paused\":false,\"client_count\":0,\"scripts\":[" + String.join(",", scripts) + "]}";
    }

    /** Built-in recipes are only switched on and off; saved scripts run at once and can be deleted. */
    @Test
    public void scripts() throws Exception {
        java.util.TimeZone.setDefault(java.util.TimeZone.getTimeZone("UTC"));
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status(scriptsStatus(SHARE, TIDY));
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.tap("Settings");
            ControlClient.pollControl(TestApp.app());
            s.then("tsfunnel reports a recipe and a saved script").refresh().showAll("Settings, scripts listed");

            tsfunnel.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_share_send\",\"code\":\"return 1;\"},"
                            + "\"code_hash\":\"d41y0000\"}");
            tsfunnel.answer("/control/script-update", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_share_send\",\"enabled\":false,"
                            + "\"code_hash\":\"d41y0000\"}}");
            s.tap("kakao_share_send").then("the code arrives").show("a recipe: Disable, no Delete");
            android.widget.Button delete = log.dialog().getButton(android.app.AlertDialog.BUTTON_NEGATIVE);
            org.junit.Assert.assertTrue("a recipe is never deleted",
                    delete == null || delete.getVisibility() != android.view.View.VISIBLE);
            tsfunnel.status(scriptsStatus(SHARE.replace("\"enabled\":true", "\"enabled\":false"), TIDY));
            s.confirmDialog().then("tsfunnel switches it off").refresh().show("the recipe is off");

            tsfunnel.answer("/control/script-delete", 200, "{\"ok\":true}");
            tsfunnel.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"tidy\",\"code\":\"click('OK');\"},"
                            + "\"code_hash\":\"71d10000\"}");
            s.tap("tidy").then("the code arrives");
            tsfunnel.status(scriptsStatus(SHARE.replace("\"enabled\":true", "\"enabled\":false")));
            s.dismissDialog().show("delete asks first");
            s.confirmDialog().then("tsfunnel deletes it").refresh().show("deleted");

            Golden.check("screen-settings-scripts", log.text());
        }
    }
}
