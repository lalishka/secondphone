package dev.sweetheart.secondphone;

import android.content.Context;
import android.content.SharedPreferences;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;

/**
 * Keeps what the last crash of the app was, for a problem report the owner may write later: the kind of error, the
 * place in our own code, the version and the day ({@link ProblemReport#crash}). The error's message is not kept,
 * since it can hold anything. It stays on the phone; nothing sends it.
 */
final class CrashNote implements Thread.UncaughtExceptionHandler {
    /** A file of its own: whether anything is in the settings says if this is a new install (DroidPodApplication). */
    static final String FILE = "last_crash";
    private static final String KEY = "note";

    private final Context app;
    private final Thread.UncaughtExceptionHandler next;

    private CrashNote(Context app, Thread.UncaughtExceptionHandler next) {
        this.app = app;
        this.next = next;
    }

    static void watch(Context app) {
        Thread.UncaughtExceptionHandler now = Thread.getDefaultUncaughtExceptionHandler();
        // Tests start the app many times in one process.
        if (now instanceof CrashNote) now = ((CrashNote) now).next;
        Thread.setDefaultUncaughtExceptionHandler(new CrashNote(app, now));
    }

    @Override
    public void uncaughtException(Thread thread, Throwable error) {
        try {
            String day = new SimpleDateFormat("yyyy-MM-dd", Locale.US).format(new Date());
            file(app).edit().putString(KEY, ProblemReport.crash(error) + " (" + Updater.currentVersion(app) + ", " + day + ")")
                    .commit();
        } catch (Throwable ignored) {
            // Android still has to hear of the crash itself.
        }
        if (next != null) next.uncaughtException(thread, error);
    }

    /** The last crash in one line, or "". */
    static String last(Context ctx) {
        return file(ctx).getString(KEY, "");
    }

    private static SharedPreferences file(Context ctx) {
        return ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE);
    }
}
