package dev.sweetheart.secondphone;

import android.app.Activity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.Checkable;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.ProgressBar;
import android.widget.TextView;

/**
 * Writes what a screen shows as text, one line per view that is visible, so a
 * test can compare a whole screen with one that was recorded earlier.
 *
 * A line holds what the screen says and what can be done on it: the kind of
 * view, its text, whether it can be tapped, whether it is switched on. How it
 * looks (colours, sizes, padding) is left out: a new look is not a new
 * behaviour, and must not fail these tests.
 */
final class ScreenDump {
    private ScreenDump() {}

    /** The activity's content, from the view the activity set. */
    static String of(Activity activity) {
        ViewGroup content = activity.findViewById(android.R.id.content);
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < content.getChildCount(); i++) append(out, content.getChildAt(i), 0);
        return out.toString();
    }

    static String of(View view) {
        StringBuilder out = new StringBuilder();
        append(out, view, 0);
        return out.toString();
    }

    /** Whether the view and everything it sits in is visible. */
    static boolean shown(View v) {
        while (true) {
            if (v.getVisibility() != View.VISIBLE) return false;
            if (!(v.getParent() instanceof View)) return true;
            v = (View) v.getParent();
        }
    }

    private static void append(StringBuilder out, View v, int depth) {
        // A hidden view takes everything inside it off the screen.
        if (v.getVisibility() != View.VISIBLE) return;
        String said = said(v);
        // What only holds other views, or says nothing, is not the user's business.
        if (!said.isEmpty()) {
            for (int i = 0; i < depth; i++) out.append("  ");
            out.append(kind(v)).append(said).append('\n');
            depth++;
        }
        if (v instanceof ViewGroup) {
            ViewGroup g = (ViewGroup) v;
            for (int i = 0; i < g.getChildCount(); i++) append(out, g.getChildAt(i), depth);
        }
    }

    private static String said(View v) {
        StringBuilder out = new StringBuilder();
        if (v instanceof TextView) {
            TextView t = (TextView) v;
            if (t.length() > 0 || v instanceof EditText) out.append(' ').append(quote(t.getText()));
            if (v instanceof EditText && t.getHint() != null) out.append(" hint=").append(quote(t.getHint()));
        }
        if (v instanceof Checkable) out.append(((Checkable) v).isChecked() ? " on" : " off");
        if (v.getContentDescription() != null) out.append(" desc=").append(quote(v.getContentDescription()));
        // MainActivity marks a button, a tab or a segment as the highlighted one with a Boolean tag.
        if (v.getTag() instanceof Boolean) out.append((Boolean) v.getTag() ? " highlighted" : " plain");
        if (!v.isEnabled()) out.append(" disabled");
        if (v.hasOnClickListeners()) out.append(" tappable");
        if (v instanceof ProgressBar) out.append(" busy");
        return out.toString();
    }

    private static String kind(View v) {
        if (v instanceof EditText) return "Field";
        if (v instanceof Button && !(v instanceof Checkable)) return "Button";
        if (v instanceof ProgressBar) return "Spinner";
        if (v instanceof ImageView) return "Image";
        // The framework's own class, not a subclass of it in the app.
        Class<?> c = v.getClass();
        while (c.getSimpleName().isEmpty() || !c.getName().startsWith("android.")) c = c.getSuperclass();
        if (c == TextView.class) return "Text";
        return c.getSimpleName();
    }

    static String quote(CharSequence s) {
        return '"' + String.valueOf(s).replace("\\", "\\\\").replace("\n", "\\n").replace("\"", "\\\"") + '"';
    }
}
