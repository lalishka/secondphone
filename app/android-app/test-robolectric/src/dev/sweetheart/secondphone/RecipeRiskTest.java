package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.app.AlertDialog;
import android.widget.Button;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;
import org.robolectric.util.ReflectionHelpers.ClassParameter;

@RunWith(RobolectricTestRunner.class)
public class RecipeRiskTest {
    /** A built-in recipe: one on/off switch carrying the hash shown, and no Delete or Approve. */
    @Test public void aRecipeIsOnlySwitched() throws Exception {
        TestApp.reset();
        try (FakeTsfunnel bridge = new FakeTsfunnel()) {
            bridge.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"kakao_share_send\",\"code\":\"return true;\"},\"code_hash\":\"shown\"}");
            bridge.answer("/control/script-update", 200, "{\"ok\":true}");
            Transcript log = new Transcript(bridge);
            Screen screen = Screen.launch(log);
            BridgeState.SavedScript recipe = new BridgeState.SavedScript(
                    "kakao_share_send", "", "", true, false, 0, 0, "stale");
            ReflectionHelpers.callInstanceMethod(screen.activity, "showScript",
                    ClassParameter.from(BridgeState.SavedScript.class, recipe));
            screen.then("code loaded");
            AlertDialog d = log.dialog();
            Button delete = d.getButton(AlertDialog.BUTTON_NEGATIVE);
            assertTrue("a recipe is never deleted",
                    delete == null || delete.getVisibility() != android.view.View.VISIBLE);
            d.getButton(AlertDialog.BUTTON_POSITIVE).performClick();
            TestApp.settle();
            String requests = bridge.takeRequests();
            assertTrue(requests.contains("\"code_hash\":\"shown\""));
            assertTrue(requests.contains("\"enabled\":true"));
            assertFalse(requests.contains("\"approved\""));
        }
    }

    @Test public void aSavedScriptCanBeDeleted() throws Exception {
        TestApp.reset();
        try (FakeTsfunnel bridge = new FakeTsfunnel()) {
            bridge.answer("/control/script-get", 200,
                    "{\"ok\":true,\"script\":{\"name\":\"job\",\"code\":\"return 1;\"},\"code_hash\":\"shown\"}");
            Transcript log = new Transcript(bridge);
            Screen screen = Screen.launch(log);
            BridgeState.SavedScript job = new BridgeState.SavedScript("job", "", "", false, true, 0, 0, "shown");
            ReflectionHelpers.callInstanceMethod(screen.activity, "showScript",
                    ClassParameter.from(BridgeState.SavedScript.class, job));
            screen.then("code loaded");
            Button delete = log.dialog().getButton(AlertDialog.BUTTON_NEGATIVE);
            assertNotNull(delete);
            assertEquals(android.view.View.VISIBLE, delete.getVisibility());
        }
    }
}
