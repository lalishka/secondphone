package dev.sweetheart.secondphone;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;

import android.graphics.Color;
import android.graphics.drawable.ColorDrawable;
import android.view.View;
import android.widget.TextView;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
public class SurfaceTest {
    private Screen home() {
        TestApp.reset();
        TestApp.allow(true, true, true, true);
        TestApp.prefs().edit().remove(Prefs.KEY_LEGACY_NETWORK).commit();
        BridgeState.update(e -> {
            e.funnelReady = true;
            e.mcpUrl = "https://example.org/mcp";
        });
        return Screen.launch(new Transcript());
    }

    @Test @Config(qualifiers = "en-rUS-notnight")
    public void lightHomeAndSettings() {
        Screen s = home();
        ColorDrawable window = (ColorDrawable) s.activity.getWindow().getDecorView().getBackground();
        assertTrue(Color.luminance(window.getColor()) > .8);
        checkHome(s, "Connected");
        s.tap("Settings");
        TextView field = ReflectionHelpers.getField(s.activity, "webhookUrlInput");
        assertEquals(android.text.InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD,
                field.getInputType() & android.text.InputType.TYPE_MASK_VARIATION);
        s.back();
        checkHome(s, "Connected");
    }

    @Test @Config(qualifiers = "ko-rKR-night")
    public void darkHomeInKorean() {
        Screen s = home();
        ColorDrawable window = (ColorDrawable) s.activity.getWindow().getDecorView().getBackground();
        assertTrue(Color.luminance(window.getColor()) < .1);
        assertEquals("세컨폰", s.activity.getString(R.string.app_name));
        checkHome(s, "연결됨");
    }

    private void checkAction(Screen s, String field, int subject) {
        TextView action = ReflectionHelpers.getField(s.activity, field);
        assertEquals(s.activity.getString(subject) + " · " + action.getText(), action.getContentDescription());
        assertTrue(action.getMinHeight() >= 48 * action.getResources().getDisplayMetrics().density);
    }

    private void contrast(Screen s, int foreground, int background, double minimum) {
        double f = Color.luminance(s.activity.getColor(foreground));
        double b = Color.luminance(s.activity.getColor(background));
        double ratio = (Math.max(f, b) + .05) / (Math.min(f, b) + .05);
        assertTrue(s.activity.getResources().getResourceEntryName(foreground) + " contrast " + ratio, ratio >= minimum);
    }

    private void checkHome(Screen s, String connected) {
        contrast(s, R.color.accent, R.color.active, 4.5);
        contrast(s, R.color.ink, R.color.offline_surface, 4.5);
        contrast(s, R.color.caution, R.color.caution_surface, 4.5);
        contrast(s, R.color.hint, R.color.ground, 4.5);
        contrast(s, android.R.color.white, R.color.primary, 4.5);
        contrast(s, R.color.outline, R.color.ground, 3);
        TextView code = ReflectionHelpers.getField(s.activity, "codeText");
        assertEquals(View.IMPORTANT_FOR_ACCESSIBILITY_NO, code.getImportantForAccessibility());
        checkAction(s, "copyCodeLink", R.string.pairing_code_label);
        checkAction(s, "regenCodeLink", R.string.pairing_code_label);
        checkAction(s, "copyUrlLink", R.string.mcp_url_label);
        checkAction(s, "shareUrlLink", R.string.mcp_url_label);
        TextView title = ReflectionHelpers.getField(s.activity, "statusTitle");
        assertEquals(connected, title.getText().toString());
        assertTrue(title.isAccessibilityHeading());
        assertTrue(title.getTextSize() >= 24 * title.getResources().getDisplayMetrics().density);
        TextView action = ReflectionHelpers.getField(s.activity, "statusActionBtn");
        assertTrue(action.getMinHeight() >= 48 * action.getResources().getDisplayMetrics().density);
    }
}
