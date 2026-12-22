package dev.sweetheart.secondphone;

import static org.junit.Assert.*;

import android.os.SystemClock;
import android.view.MotionEvent;
import android.widget.Switch;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/**
 * The owner's hub window: off by default (hub calls whenever the hub names
 * this phone). On, the phone takes hub calls for an hour after the owner
 * switches it on or taps SecondPhone; tsfunnel keeps the hour.
 */
@RunWith(RobolectricTestRunner.class)
public class HubWindowTest {
    @Before public void reset() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
        HubWindow.forget();
        // Each test has a clock of its own.
        ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", 0L);
    }

    private static String hubWindowRequests(FakeTsfunnel tsfunnel) throws Exception {
        ControlClient.controlPool.submit(() -> { }).get();
        StringBuilder out = new StringBuilder();
        for (String line : tsfunnel.takeRequests().split("\n")) {
            if (line.contains("/control/hub-window")) out.append(line.trim()).append('\n');
        }
        return out.toString();
    }

    @Test public void offByDefaultAndSwitchingOnOpensAnHour() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            assertFalse(Prefs.hubWindowEnabled(TestApp.app()));
            Screen s = Screen.launch(new Transcript(tsfunnel));
            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("off: nothing is sent", "", hubWindowRequests(tsfunnel));

            Switch toggle = ReflectionHelpers.getField(s.activity, "hubWindowSwitch");
            assertFalse(toggle.isChecked());
            toggle.performClick();
            assertTrue(Prefs.hubWindowEnabled(TestApp.app()));
            assertEquals("sent to tsfunnel: POST /control/hub-window {\"limit\":true,\"open\":true}\n",
                    hubWindowRequests(tsfunnel));

            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("opening only repeats the switch", NO_HOUR, hubWindowRequests(tsfunnel));

            toggle.performClick();
            assertFalse(Prefs.hubWindowEnabled(TestApp.app()));
            assertEquals("sent to tsfunnel: POST /control/hub-window {\"limit\":false,\"open\":false}\n",
                    hubWindowRequests(tsfunnel));
        }
    }

    private static final String HOUR = "sent to tsfunnel: POST /control/hub-window {\"limit\":true,\"open\":true}\n";
    private static final String NO_HOUR = "sent to tsfunnel: POST /control/hub-window {\"limit\":true,\"open\":false}\n";

    private static void touch(Screen s, int... actions) {
        for (int action : actions) {
            long now = SystemClock.uptimeMillis();
            MotionEvent e = MotionEvent.obtain(now, now, action, 5, 5, 0);
            s.activity.dispatchTouchEvent(e);
            e.recycle();
        }
    }

    /** Coming to the front is not the owner's hand, whatever happened before. A tap on SecondPhone's own screen is. */
    @Test public void onlyATapStartsTheHour() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            Prefs.setHubWindow(TestApp.app(), true);
            Screen s = Screen.launch(new Transcript(tsfunnel));
            assertFalse("launching it", hubWindowRequests(tsfunnel).contains(HOUR));
            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("opened", NO_HOUR, hubWindowRequests(tsfunnel));

            // A swipe Android takes over (to Home) is not a tap on SecondPhone.
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_CANCEL);
            assertEquals("a cancelled touch", "", hubWindowRequests(tsfunnel));
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("the owner's tap", HOUR, hubWindowRequests(tsfunnel));

            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("opened after a tap", NO_HOUR, hubWindowRequests(tsfunnel));
            SystemClock.sleep(3_600_000L);
            ReflectionHelpers.callInstanceMethod(s.activity, "noteOpened");
            assertEquals("opened much later", NO_HOUR, hubWindowRequests(tsfunnel));
        }
    }

    @Test public void tapsAreSentOnceAMinute() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            Prefs.setHubWindow(TestApp.app(), true);
            Screen s = Screen.launch(new Transcript(tsfunnel));
            hubWindowRequests(tsfunnel);
            for (int i = 0; i < 5; i++) touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("five taps", HOUR, hubWindowRequests(tsfunnel));
            SystemClock.sleep(61_000L);
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("a tap a minute later", HOUR, hubWindowRequests(tsfunnel));
        }
    }

    /** A tap that did not reach tsfunnel does not use up the minute. */
    @Test public void aTapThatWasNotSentIsSentWithTheNext() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 500, "{\"ok\":false,\"error\":\"persist_failed\"}");
            Prefs.setHubWindow(TestApp.app(), true);
            Screen s = Screen.launch(new Transcript(tsfunnel));
            hubWindowRequests(tsfunnel);
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("not kept", HOUR, hubWindowRequests(tsfunnel));
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("the next tap", HOUR, hubWindowRequests(tsfunnel));
        }
    }

    /** An AI's gesture that was on its way when SecondPhone came up is not the owner's. */
    @Test public void aTouchDuringAnInputDoesNotCount() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            tsfunnel.answer("/control/hub-window", 200, "{\"ok\":true}");
            Prefs.setHubWindow(TestApp.app(), true);
            Screen s = Screen.launch(new Transcript(tsfunnel));
            hubWindowRequests(tsfunnel);
            ReflectionHelpers.setStaticField(RpcDispatcher.class, "lastInputEnd", SystemClock.uptimeMillis());
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("just after an input", "", hubWindowRequests(tsfunnel));
            SystemClock.sleep(1_500L);
            touch(s, MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP);
            assertEquals("later", HOUR, hubWindowRequests(tsfunnel));
        }
    }
}
