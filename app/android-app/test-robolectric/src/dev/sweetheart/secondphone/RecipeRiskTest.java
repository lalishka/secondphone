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
