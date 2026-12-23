package dev.sweetheart.secondphone;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Notification;
import android.app.NotificationManager;
import android.os.SystemClock;
import android.view.View;
import android.widget.TextView;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
public class PairingWindowTest {
    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
    }

    @Test public void neverRestoresOrGeneratesACodeOnRead() {
        TestApp.prefs().edit().putString(Prefs.KEY_PAIRING_CODE, TestApp.PAIRING_CODE).commit();
        assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
        assertFalse(TestApp.prefs().contains(Prefs.KEY_PAIRING_CODE));
    }

    @Test public void codeExpiresAtTenMinutesAndIsNeverSaved() {
        String fresh = Prefs.rotatePairingCode(TestApp.app());
        assertTrue(fresh.matches("[0-9]{6}"));
        assertFalse(TestApp.prefs().contains(Prefs.KEY_PAIRING_CODE));
        assertFalse(Prefs.redactPairingCode(fresh).contains(fresh));
        SystemClock.sleep(599_999);
        assertTrue(fresh.equals(Prefs.getPairingCode(TestApp.app())));
        SystemClock.sleep(1);
        assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
        assertFalse(Prefs.redactPairingCode(fresh).contains(fresh));
    }

    @Test @Config(qualifiers = "ko-rKR")
    public void ownerOpensWindowAndCanSeePermanentLock() {
        Screen s = Screen.launch(new Transcript());
        TextView code = ReflectionHelpers.getField(s.activity, "codeText");
        TextView open = ReflectionHelpers.getField(s.activity, "regenCodeLink");
        View copy = ReflectionHelpers.getField(s.activity, "copyCodeLink");
        assertEquals("새 AI 연결", open.getText().toString());
        assertEquals(View.GONE, code.getVisibility());
        assertEquals(View.GONE, copy.getVisibility());
        assertTrue(open.performClick());
        assertTrue(code.getText().length() == 7);
        // Not in the accessibility tree, so no client reads the code off this screen.
        assertEquals(View.IMPORTANT_FOR_ACCESSIBILITY_NO, code.getImportantForAccessibility());
        assertEquals(View.VISIBLE, copy.getVisibility());
        BridgeState.update(bs -> bs.pairingLockedUntilElapsed = Long.MAX_VALUE);
        ReflectionHelpers.callInstanceMethod(s.activity, "updateUi");
        TextView lock = ReflectionHelpers.getField(s.activity, "pairingLockText");
        assertTrue(lock.getText().toString().contains("10"));
        assertEquals(View.GONE, copy.getVisibility());
        assertEquals(View.GONE, open.getVisibility());
    }

    @Test public void onlyAnApprovalEventRaisesThePrivateNotification() {
        BridgeService bridge = TestApp.service();
        NotificationManager nm = bridge.getSystemService(NotificationManager.class);
        bridge.handleTsEvent("CLIENT_APPROVED extra");
        assertNull(shadowOf(nm).getNotification(4));
        bridge.handleTsEvent("CLIENT_APPROVED");
        Notification n = shadowOf(nm).getNotification(4);
        assertNotNull(n);
        assertEquals(Notification.VISIBILITY_PRIVATE, n.visibility);
        assertTrue(n.contentIntent.isImmutable());
        assertFalse(n.extras.getString(Notification.EXTRA_TEXT).contains(TestApp.PAIRING_CODE));
    }
}
