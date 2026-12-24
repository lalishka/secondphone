package dev.sweetheart.secondphone;

import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.view.ViewTreeObserver;
import android.widget.Toast;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;

/**
 * Opens SecondPhone's own screen to AIs once the owner said so: first the code and the webhook's values are masked,
 * then every screen of SecondPhone that is up has to have shown a picture with the mask, and only then the switch
 * goes on. It belongs to no single screen, because Android makes them anew at any moment, such as when the phone is
 * turned; one that comes up meanwhile is masked from its first picture and waited for like the others.
 *
 * <p>For the main thread only.
 */
final class OwnScreenGate {
    /** Runs shown on the main thread after the window of that view has shown a picture drawn from now on. */
    interface Frames {
        void next(View decor, Runnable shown);
    }

    /** From the last picture handed to Android until it is surely the one on the display. */
    private static final long SETTLE_MS = 250L;
    private static final Runnable OPEN = OwnScreenGate::openNow;

    private static Frames frames = OwnScreenGate::nextFrame;
    private static final Set<MainActivity> screens = new LinkedHashSet<>();
    private static final Set<MainActivity> started = new LinkedHashSet<>();
    /** The started ones that have not shown the mask yet, each with the wait that counts. */
    private static final Map<MainActivity, Object> waiting = new HashMap<>();
    private static boolean opening;

    private OwnScreenGate() {
    }

    /** The owner turned the switch on, and it is about to be. Screens are masked from here on. */
    static boolean isOpening() {
        return opening;
    }

    static void open() {
        opening = true;
        for (MainActivity a : new ArrayList<>(screens)) a.updateUi();
        for (MainActivity a : started) await(a);
        next();
    }

    static void created(MainActivity a) {
        screens.add(a);
    }

    static void started(MainActivity a) {
        started.add(a);
        if (!opening) return;
        await(a);
        next();
    }

    static void stopped(MainActivity a) {
        started.remove(a);
        waiting.remove(a);
        next();
    }

    static void destroyed(MainActivity a) {
        screens.remove(a);
        stopped(a);
        // Android makes a screen anew within one go of this thread. If there is none after it, the owner left.
        main().post(() -> {
            if (screens.isEmpty()) opening = false;
        });
    }

    private static void await(MainActivity a) {
        Object wait = new Object();
        waiting.put(a, wait);
        frames.next(a.getWindow().getDecorView(), () -> {
            if (waiting.get(a) != wait) return;
            waiting.remove(a);
            next();
        });
    }

    private static void next() {
        main().removeCallbacks(OPEN);
        if (opening && waiting.isEmpty()) main().postDelayed(OPEN, SETTLE_MS);
    }

    private static void openNow() {
        if (!opening || !waiting.isEmpty() || screens.isEmpty()) return;
        MainActivity any = screens.iterator().next();
        boolean saved = Prefs.setOwnScreenOpen(any, true);
        opening = false;
        for (MainActivity a : new ArrayList<>(screens)) a.updateUi();
        if (!saved) Toast.makeText(any.getApplicationContext(), R.string.toast_setting_not_saved, Toast.LENGTH_LONG).show();
    }

    private static void nextFrame(View decor, Runnable shown) {
        // Runs once the window is up, if it is not yet.
        decor.post(() -> {
            ViewTreeObserver observer = decor.getViewTreeObserver();
            if (Build.VERSION.SDK_INT >= 29) {
                observer.registerFrameCommitCallback(() -> main().post(shown));
            } else {
                observer.addOnDrawListener(new ViewTreeObserver.OnDrawListener() {
                    @Override public void onDraw() {
                        // Not to be taken off while it is called.
                        main().post(() -> {
                            decor.getViewTreeObserver().removeOnDrawListener(this);
                            shown.run();
                        });
                    }
                });
            }
            decor.invalidate();
        });
    }

    private static Handler main() {
        return new Handler(Looper.getMainLooper());
    }

    static void resetForTest(Frames f) {
        opening = false;
        main().removeCallbacks(OPEN);
        screens.clear();
        started.clear();
        waiting.clear();
        frames = f == null ? OwnScreenGate::nextFrame : f;
    }
}
