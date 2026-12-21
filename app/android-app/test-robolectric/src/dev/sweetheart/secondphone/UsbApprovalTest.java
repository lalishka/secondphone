package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.content.ContentResolver;
import android.net.Uri;
import android.os.Bundle;
import android.os.Process;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowBinder;

/**
 * Approval over the USB cable: only the adb shell (uid 2000) reaches
 * UsbApprovalProvider, and it only forwards a request it can name.
 */
@RunWith(RobolectricTestRunner.class)
public class UsbApprovalTest {
    private final Uri URI = Uri.parse("content://dev.sweetheart.secondphone.usbapproval");
    private final List<JSONObject> sent = new ArrayList<>();
    private JSONObject answer;
    private ContentResolver resolver;

    @Before public void setUp() {
        TestApp.reset();
        resolver = TestApp.app().getContentResolver();
        answer = new JSONObject();
        UsbApprovalProvider.control = body -> {
            sent.add(body);
            return answer;
        };
    }

    @After public void tearDown() {
        ShadowBinder.setCallingUid(Process.myUid());
        UsbApprovalProvider.control = UsbApprovalProvider.DEFAULT_CONTROL;
    }

    private static JSONObject json(Bundle b) throws Exception {
        return new JSONObject(b.getString("json"));
    }

    private static final String TICKET = "{\"ticket\":\"" + "ab".repeat(32) + "\"}";

    /** F1: the cable arms with a ticket the computer keeps, and the pairing window stays shut. */
    @Test public void shellArmForwardsTheTicketAndLeavesThePairingWindowShut() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("http_status", 200);
        assertTrue(json(resolver.call(URI, "arm", TICKET, null)).getBoolean("ok"));
        assertTrue("arming opens no window a stranger could use", Prefs.getPairingCode(TestApp.app()).isEmpty());
        assertEquals("arm", sent.get(0).getString("action"));
        assertEquals("ab".repeat(32), sent.get(0).getString("ticket"));
    }

    @Test public void armNeedsAWellFormedTicket() {
        ShadowBinder.setCallingUid(2000);
        for (String arg : new String[] {null, "{}", "{\"ticket\":\"short\"}", "{\"ticket\":\"" + "AB".repeat(32) + "\"}",
                "{\"ticket\":\"" + "ab".repeat(32) + "\",\"x\":1}"}) {
            assertThrows(arg, IllegalArgumentException.class, () -> resolver.call(URI, "arm", arg, null));
        }
        assertTrue(sent.isEmpty());
    }

    @Test public void disarmLeavesTheOwnersWindowAlone() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("http_status", 200);
        String owners = Prefs.rotatePairingCode(TestApp.app());
        assertTrue(json(resolver.call(URI, "disarm", null, null)).getBoolean("ok"));
        assertEquals(owners, Prefs.getPairingCode(TestApp.app()));
    }

    @Test public void shellApproveForwardsTheNamedRequest() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("approved", true).put("http_status", 200);
        String arg = new JSONObject().put("ref", "ref-1").put("client_name", "Claude Code (secondphone)").toString();
        JSONObject out = json(resolver.call(URI, "approve", arg, null));
        assertTrue(out.getBoolean("approved"));
        JSONObject body = sent.get(0);
        assertEquals("approve", body.getString("action"));
        assertEquals("ref-1", body.getString("ref"));
        assertFalse("the name plays no part", body.has("client_name"));
    }

    @Test public void shellApproveTakesTheRefAlone() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("approved", true).put("http_status", 200);
        assertTrue(json(resolver.call(URI, "approve", "{\"ref\":\"r\"}", null)).getBoolean("approved"));
        assertEquals("r", sent.get(0).getString("ref"));
    }

    @Test public void shellApproveRefusedWhenTsfunnelRefuses() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", false).put("error", "not_pending").put("http_status", 409);
        String arg = new JSONObject().put("ref", "ref-1").put("client_name", "X").toString();
        JSONObject out = json(resolver.call(URI, "approve", arg, null));
        assertFalse(out.getBoolean("ok"));
        assertFalse(out.optBoolean("approved", false));
        assertEquals("not_pending", out.getString("error"));
    }

    @Test public void approveNeedsARef() {
        ShadowBinder.setCallingUid(2000);
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "approve", null, null));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "approve", "ref-1", null));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "approve", "{\"client_name\":\"X\"}", null));
        assertThrows(IllegalArgumentException.class,
                () -> resolver.call(URI, "approve", "{\"ref\":\"r\",\"client_name\":\"X\",\"pick\":\"47\"}", null));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "revoke", null, null));
        assertTrue(sent.isEmpty());
    }

    // The app's own uid (a shell the app starts runs as this uid) and any
    // other app are refused before anything is forwarded.
    @Test public void appUidAndOtherAppsAreRefused() {
        String arg = "{\"ref\":\"ref-1\",\"client_name\":\"X\"}";
        for (int uid : new int[] {Process.myUid(), 10123, 0}) {
            ShadowBinder.setCallingUid(uid);
            assertThrows(SecurityException.class, () -> resolver.call(URI, "arm", TICKET, null));
            assertThrows(SecurityException.class, () -> resolver.call(URI, "approve", arg, null));
        }
        assertTrue(sent.isEmpty());
        assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
    }

    @Test public void shellHubPinForwardsOnlyKnownFields() throws Exception {
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("http_status", 200);
        String arg = new JSONObject().put("name", "sp1").put("key", "K").put("host", "h.sp.log8.kr").put("self", "mp1").toString();
        assertTrue(json(resolver.call(URI, "hub_pin", arg, null)).getBoolean("ok"));
        JSONObject body = sent.get(0);
        assertEquals("hub_pin", body.getString("action"));
        assertEquals("sp1", body.getString("name"));
        assertEquals("K", body.getString("key"));
        assertEquals("the phone's own name goes along", "mp1", body.getString("self"));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "hub_pin",
                "{\"name\":\"sp1\",\"key\":\"K\",\"host\":\"h\",\"scope\":\"x\"}", null));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "hub_pin", "{\"key\":\"K\"}", null));
        assertThrows(IllegalArgumentException.class, () -> resolver.call(URI, "hub_info", "x", null));
        assertEquals(1, sent.size());
    }

    // Only the adb shell can pin a hub: a remote AI or another app cannot.
    @Test public void hubActionsRefuseAppUids() {
        for (int uid : new int[] {Process.myUid(), 10123}) {
            ShadowBinder.setCallingUid(uid);
            assertThrows(SecurityException.class, () -> resolver.call(URI, "hub_pin",
                    "{\"name\":\"sp1\",\"key\":\"K\",\"host\":\"h\"}", null));
            assertThrows(SecurityException.class, () -> resolver.call(URI, "hub_info", null, null));
        }
        assertTrue(sent.isEmpty());
    }

    // While paused a hub can be removed or looked at, never added.
    @Test public void hubPinRefusedWhilePausedButUnpinWorks() throws Exception {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        ShadowBinder.setCallingUid(2000);
        answer = new JSONObject().put("ok", true).put("removed", true);
        JSONObject out = json(resolver.call(URI, "hub_pin", "{\"name\":\"sp1\",\"key\":\"K\",\"host\":\"h\"}", null));
        assertEquals("paused", out.getString("error"));
        assertTrue(sent.isEmpty());
        assertTrue(json(resolver.call(URI, "hub_unpin", "{\"name\":\"sp1\"}", null)).getBoolean("removed"));
        assertEquals("hub_unpin", sent.get(0).getString("action"));
    }

    @Test public void armRefusedWhilePaused() throws Exception {
        TestApp.prefs().edit().putBoolean(Prefs.KEY_PAUSED, true).commit();
        ShadowBinder.setCallingUid(2000);
        JSONObject out = json(resolver.call(URI, "arm", TICKET, null));
        assertFalse(out.getBoolean("ok"));
        assertTrue(Prefs.getPairingCode(TestApp.app()).isEmpty());
        assertTrue(sent.isEmpty());
    }
}
