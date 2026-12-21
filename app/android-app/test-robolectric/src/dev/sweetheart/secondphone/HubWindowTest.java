package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.widget.Switch;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/**
 * The owner's hub window: off by default (hub calls whenever the hub names
 * this phone). On, the phone takes hub calls for an hour after SecondPhone is
 * opened; tsfunnel keeps the hour, the app tells it the switch and each opening.
 */
@RunWith(RobolectricTestRunner.class)
public class HubWindowTest {
    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
    }

    private static String hubWindowRequests(FakeTsfunnel tsfunnel) throws Exception {
        ControlClient.controlPool.submit(() -> { }).get();
        StringBuilder out = new StringBuilder();
        for (String line : tsfunnel.takeRequests().split("\n")) {
            if (line.contains("/control/hub-window")) out.append(line.trim()).append('\n');
        }
        return out.toString();
    }

    @Test public void offByDefaultAndOnOpensAnHourAtEachOpening() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            assertFalse(Prefs.hubWindowEnabled(TestApp.app()));
            Screen s = Screen.launch(new Transcript(tsfunnel));
            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("off: nothing is sent at opening", "", hubWindowRequests(tsfunnel));

            Switch toggle = ReflectionHelpers.getField(s.activity, "hubWindowSwitch");
            assertFalse(toggle.isChecked());
            toggle.performClick();
            assertTrue(Prefs.hubWindowEnabled(TestApp.app()));
            assertEquals("sent to tsfunnel: POST /control/hub-window {\"limit\":true,\"open\":true}\n",
                    hubWindowRequests(tsfunnel));

            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("each opening starts another hour",
                    "sent to tsfunnel: POST /control/hub-window {\"limit\":true,\"open\":true}\n",
                    hubWindowRequests(tsfunnel));

            toggle.performClick();
            assertFalse(Prefs.hubWindowEnabled(TestApp.app()));
            assertEquals("sent to tsfunnel: POST /control/hub-window {\"limit\":false,\"open\":false}\n",
                    hubWindowRequests(tsfunnel));
        }
    }
}
