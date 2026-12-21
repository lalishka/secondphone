package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.AlertDialog;
import android.widget.Button;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import org.robolectric.util.ReflectionHelpers.ClassParameter;

@RunWith(RobolectricTestRunner.class)
public class RecipeRiskTest {
    @Test public void recipeActivityUsesTheExistingLocalizedScriptLabels() throws Exception {
        TestApp.reset();
        for (String name : new String[]{"phone_recipes", "phone_recipe_run", "kakao_send", "kakao_read", "kakao_share_send"}) {
            JSONObject result = new JSONObject("{entries:[{kind:'call',tool:'" + name + "'}]}");
            int expected = name.equals("phone_recipes")
                    ? R.string.activity_tool_read_scripts : R.string.activity_tool_run_script;
            assertEquals(TestApp.app().getString(expected),
                    ActivityLog.title(TestApp.app(), ActivityLog.parse(result).get(0)));
        }
    }

    @Test public void enablingReadUsesTheHashActuallyShownAndLeavesApprovalAlone() throws Exception {
        TestApp.reset();
        try (FakeTsfunnel bridge = new FakeTsfunnel()) {
            bridge.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_read\",\"code\":\"return true;\"},\"code_hash\":\"shown\"}");
            bridge.answer("/control/script-update", 200, "{\"ok\":true}");
            Transcript log = new Transcript(bridge);
            Screen screen = Screen.launch(log);
            BridgeState.SavedScript saved = new BridgeState.SavedScript(
                    "kakao_read", "", "", false, false, 0, 0, "stale");
            ReflectionHelpers.callInstanceMethod(screen.activity, "showScript",
                    ClassParameter.from(BridgeState.SavedScript.class, saved));
            screen.then("code loaded");
            log.dialog().getButton(AlertDialog.BUTTON_NEUTRAL).performClick();
            screen.then("risk warning");
            assertFalse(log.text().contains("/control/script-update"));
            log.dialog().getButton(AlertDialog.BUTTON_POSITIVE).performClick();
            TestApp.settle();
            String requests = bridge.takeRequests();
            assertTrue(requests.contains("/control/script-update"));
            assertTrue(requests.contains("\"code_hash\":\"shown\""));
            assertTrue(requests.contains("\"enabled\":true"));
            assertFalse(requests.contains("\"approved\""));
        }
    }

    @Test public void anIntentReadsAsOpeningAnApp() throws Exception {
        TestApp.reset();
        JSONObject result = new JSONObject("{entries:[{kind:'call',tool:'phone_intent'}]}");
        assertEquals(TestApp.app().getString(R.string.activity_tool_open_app),
                ActivityLog.title(TestApp.app(), ActivityLog.parse(result).get(0)));
    }

    @Test public void enablingShareAsksAboutTheRiskFirst() throws Exception {
        TestApp.reset();
        try (FakeTsfunnel bridge = new FakeTsfunnel()) {
            bridge.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_share_send\",\"code\":\"return true;\"},\"code_hash\":\"shown\"}");
            bridge.answer("/control/script-update", 200, "{\"ok\":true}");
            Transcript log = new Transcript(bridge);
            Screen screen = Screen.launch(log);
            BridgeState.SavedScript saved = new BridgeState.SavedScript(
                    "kakao_share_send", "", "", true, false, 0, 0, "shown");
            ReflectionHelpers.callInstanceMethod(screen.activity, "showScript",
                    ClassParameter.from(BridgeState.SavedScript.class, saved));
            screen.then("code loaded");
            log.dialog().getButton(AlertDialog.BUTTON_NEUTRAL).performClick();
            screen.then("risk warning");
            assertFalse(bridge.takeRequests().contains("/control/script-update"));
            log.dialog().getButton(AlertDialog.BUTTON_POSITIVE).performClick();
            TestApp.settle();
            assertTrue(bridge.takeRequests().contains("\"enabled\":true"));
        }
    }

    @Test @Config(qualifiers = "ko-rKR")
    public void enableRequiresAnExplicitSecondDecisionAfterRiskDisclosure() throws Exception {
        TestApp.reset();
        try (FakeTsfunnel bridge = new FakeTsfunnel()) {
            bridge.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_send\",\"code\":\"return true;\"},\"code_hash\":\"mock\"}");
            Transcript log = new Transcript(bridge);
            Screen screen = Screen.launch(log);
            BridgeState.SavedScript saved = new BridgeState.SavedScript(
                    "kakao_send", "", "", true, false, 0, 0, "mock");
            ReflectionHelpers.callInstanceMethod(screen.activity, "showScript",
                    ClassParameter.from(BridgeState.SavedScript.class, saved));
            screen.then("fake code shown");
            AlertDialog detail = log.dialog();
            Button enable = detail.getButton(AlertDialog.BUTTON_NEUTRAL);
            assertTrue(enable.isEnabled());
            enable.performClick();
            screen.then("asked to enable");
            AlertDialog confirm = log.dialog();
            assertNotNull(confirm);
            assertNotSame(detail, confirm);
            String message = shadowOf(confirm).getMessage().toString();
            assertTrue(message.contains("내 계정") && message.contains("카카오톡"));
            assertFalse(message.contains("제한"));
            assertTrue(message.contains("모의"));
            assertTrue(confirm.getButton(AlertDialog.BUTTON_POSITIVE).getFilterTouchesWhenObscured());
            confirm.getButton(AlertDialog.BUTTON_NEGATIVE).performClick();
            TestApp.settle();
            assertFalse((log.text() + bridge.takeRequests()).contains("/control/script-update"));
        }
    }
}
