package dev.sweetheart.secondphone;

import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.shadows.ShadowBinder;

/** secondphone pause and resume over the cable: the adb shell only. */
@RunWith(RobolectricTestRunner.class)
public class ResumeProviderTest {
    private ResumeProvider provider;

    @Before
    public void setUp() {
        TestApp.reset();
        provider = Robolectric.setupContentProvider(ResumeProvider.class);
        ShadowBinder.setCallingUid(2000);
    }

    @After
    public void tearDown() {
        ShadowBinder.reset();
    }

    @Test
    public void adbPausesAndResumes() {
        assertFalse(Prefs.isPaused(TestApp.app()));
        assertTrue(provider.call("pause", null, null).getBoolean("ok"));
        assertTrue(Prefs.isPaused(TestApp.app()));
        assertTrue(provider.call("resume", null, null).getBoolean("ok"));
        assertFalse(Prefs.isPaused(TestApp.app()));
    }

    @Test
    public void onlyAdbAndNoArguments() {
        try {
            provider.call("pause", "x", null);
            fail("pause took an argument");
        } catch (IllegalArgumentException expected) {
        }
        ShadowBinder.setCallingUid(10123);
        try {
            provider.call("pause", null, null);
            fail("another app paused the phone");
        } catch (SecurityException expected) {
        }
        assertFalse(Prefs.isPaused(TestApp.app()));
    }
}
