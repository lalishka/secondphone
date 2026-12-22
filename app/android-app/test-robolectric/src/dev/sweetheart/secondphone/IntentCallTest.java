package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.Manifest;
import android.content.ComponentName;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;

/** CALL is tested only against a fake dialer: no real call is ever placed (owner decision 2026-12-22). */
@RunWith(RobolectricTestRunner.class)
public class IntentCallTest {
    private static final String DIALER = "com.example.fakedialer";

    private static void fakeDialer() throws Exception {
        PackageManager pm = TestApp.app().getPackageManager();
        ComponentName call = new ComponentName(DIALER, DIALER + ".Call");
        ActivityInfo info = shadowOf(pm).addActivityIfNotPresent(call);
        info.exported = true;
        info.permission = Manifest.permission.CALL_PHONE;
        IntentFilter f = new IntentFilter(Intent.ACTION_CALL);
        f.addCategory(Intent.CATEGORY_DEFAULT);
        f.addDataScheme("tel");
        shadowOf(pm).addIntentFilterForActivity(call, f);
    }

    private static JSONObject call() throws Exception {
        return new JSONObject().put("action", Intent.ACTION_CALL).put("package", DIALER).put("data", "tel:01000000000");
    }

    @Test public void withoutThePermissionCallSaysWhatIsMissing() throws Exception {
        TestApp.reset();
        fakeDialer();
        shadowOf(TestApp.app()).denyPermissions(Manifest.permission.CALL_PHONE);
        try {
            IntentTool.start(TestApp.app(), call(), () -> {}, 0);
            fail("started a call without CALL_PHONE");
        } catch (BridgeException e) {
            assertEquals("permission_needed", e.code);
            assertTrue(e.getMessage().contains("CALL_PHONE"));
        }
    }

    @Test public void withThePermissionCallIsNotBlocked() throws Exception {
        TestApp.reset();
        fakeDialer();
        shadowOf(TestApp.app()).grantPermissions(Manifest.permission.CALL_PHONE);
        try {
            IntentTool.start(TestApp.app(), call(), () -> {}, 0);
        } catch (BridgeException e) {
            // Without the accessibility service the start stops before launching; it must not be a block.
            for (String blocked : new String[]{"blocked_app", "blocked_scheme", "permission_needed", "no_handler"}) {
                assertNotEquals(e.getMessage(), blocked, e.code);
            }
        }
    }
}
