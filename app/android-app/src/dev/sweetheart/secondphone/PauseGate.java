package dev.sweetheart.secondphone;

import android.content.Context;

/**
 * Whether an AI's request may still act. Every pause has a number ({@link Prefs#pauseNumber}). A request takes the
 * number when it arrives and keeps it to its end, and whatever goes out to the phone asks here right before it does.
 * So a pause ends the request even if it was over again a moment later: the owner may have used the phone meanwhile.
 */
final class PauseGate {
    private PauseGate() {}

    /** The number the request on this thread arrived with; none on a thread that serves no request. */
    private static final ThreadLocal<Long> arrived = new ThreadLocal<>();

    static void enter(Context ctx) {
        arrived.set(Prefs.pauseNumber(ctx));
    }

    static void leave() {
        arrived.remove();
    }

    /** For a callback on another thread: what to give to {@link #stopped(Context, Long)} there. */
    static Long number() {
        return arrived.get();
    }

    static boolean stopped(Context ctx) {
        return stopped(ctx, arrived.get());
    }

    static boolean stopped(Context ctx, Long number) {
        return Prefs.isPaused(ctx) || (number != null && number != Prefs.pauseNumber(ctx));
    }

    /** Call right before an input, a start of an app or a send. */
    static void check(Context ctx) throws BridgeException {
        if (stopped(ctx)) throw BridgeException.guarded("paused", "SecondPhone was paused on the phone.");
    }
}
