package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;

import android.text.InputType;
import android.widget.TextView;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.util.ReflectionHelpers;

/** The Settings tab. */
@RunWith(RobolectricTestRunner.class)
public class SettingsScreenTest {
    @Before
    public void installedAndSetUp() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().putBoolean(Prefs.KEY_SETUP_COMPLETED, true).commit();
    }

    /** The URL carries a token: no keyboard may learn it. */
    @Test
    public void theKeyboardDoesNotLearnTheWebhookUrl() throws Exception {
        try (FakeTsfunnel tsfunnel = new FakeTsfunnel()) {
            Screen s = Screen.launch(new Transcript(tsfunnel));
            s.tap("Settings");
            TextView url = ReflectionHelpers.getField(s.activity, "webhookUrlInput");
            assertEquals(InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD,
                    url.getInputType() & InputType.TYPE_MASK_VARIATION);
        }
    }
}
