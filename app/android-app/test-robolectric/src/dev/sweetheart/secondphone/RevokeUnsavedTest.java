package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import java.util.Arrays;
import java.util.Collections;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/** A revoke tsfunnel could not write down: access has ended, but the app must not call it revoked. */
@RunWith(RobolectricTestRunner.class)
public class RevokeUnsavedTest {
    private static final String LISTED = "{\"ok\":true,\"client_count\":1,\"clients\":[{\"client_id\":\"c1\",\"client_name\":\"Claude\",\"created_at\":1}]}";
    private static final String UNSAVED = "{\"ok\":false,\"error\":\"persist_failed\"}";
    private static final String SAYS = "Access is cut off, but the phone could not save that. Free up storage and revoke again, or access may return after a restart.";

    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        BridgeState.update(e -> {
            e.serviceRunning = true;
            e.clientCount = 1;
            e.clientNames = "Claude";
            e.connectedClients = Collections.unmodifiableList(Arrays.asList(new BridgeState.ConnectedClient("c1", "Claude", 1L)));
        });
    }

    /** What the status answer filled in and TestApp.reset does not know of. */
    @After public void forget() {
        BridgeState.update(e -> {
            e.scriptsKnown = scriptsKnown;
            e.savedScripts = savedScripts;
        });
    }

    private final boolean scriptsKnown = BridgeState.get().scriptsKnown;
    private final java.util.List<BridgeState.SavedScript> savedScripts = BridgeState.get().savedScripts;

    private void revoke(String path, String button) throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.status(LISTED).answer(path, 500, UNSAVED);
            Transcript log = new Transcript(tsfunnel);
            Screen s = Screen.launch(log);
            s.tap(button);
            s.confirmDialog().refresh();
            TestApp.settle();
            log.effects();
            assertTrue(log.text(), log.text().contains("toast: \"" + SAYS + "\""));
            assertFalse(log.text(), log.text().contains("toast: \"Revoked"));
            assertEquals(1, BridgeState.get().clientCount);
            assertTrue("Revoke All stays available",
                    ((android.view.View) ReflectionHelpers.getField(s.activity, "revokeButton")).isEnabled());
        }
    }

    @Test public void oneClient() throws Exception {
        revoke("/control/revoke", "Revoke Claude");
    }

    @Test public void everyone() throws Exception {
        revoke("/control/revoke_all", "Revoke All");
    }
}
