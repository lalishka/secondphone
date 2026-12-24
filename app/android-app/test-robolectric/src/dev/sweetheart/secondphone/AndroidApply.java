package dev.sweetheart.secondphone;

import org.robolectric.annotation.Implements;

/**
 * Android's own apply(), which leaves the writing to another thread. Robolectric's waits until it is done, so with
 * it no test can see what the app does while the storage is slow.
 */
@Implements(className = "android.app.SharedPreferencesImpl$EditorImpl")
public class AndroidApply {
}
