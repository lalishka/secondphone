package dev.sweetheart.secondphone;

import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotEquals;
import static org.junit.Assert.fail;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

@RunWith(RobolectricTestRunner.class)
public class IntentCallerTest {
    /** Every call carries the caller's id, a script's intent() too: it is no unknown argument. */
    @Test public void theCallerIdIsNoUnknownArgument() throws Exception {
        TestApp.reset();
        JSONObject p = new JSONObject().put(RpcDispatcher.PARAM_CALLER_ID, "client-a")
                .put("action", "android.intent.action.CALL").put("package", "com.android.server.telecom")
                .put("data", "tel:0");
        try {
            IntentTool.start(TestApp.app(), p, () -> {}, 0);
            fail("CALL must stay blocked");
        } catch (BridgeException e) {
            assertFalse(e.getMessage(), String.valueOf(e.getMessage()).contains("Unknown argument"));
            assertNotEquals(e.getMessage(), "invalid_args", e.code);
        }
    }
}
