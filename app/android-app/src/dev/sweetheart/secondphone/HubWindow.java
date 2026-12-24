package dev.sweetheart.secondphone;

import android.content.Context;
import android.os.SystemClock;

/**
 * Starts the hour of "Hub calls: 1 hour after opening". Only the owner's hand
 * does: switching it on, or a tap on SecondPhone's own screen, where an AI's
 * input does not count, whether or not AIs may use that screen. SecondPhone coming to the front does not.
 */
final class HubWindow {
    /** Taps within a minute of one that was sent are not sent again. */
    private static final long TAP_GAP_MS = 60_000L;
    private static final long NEVER = -TAP_GAP_MS;
    private static volatile long startedAt = NEVER;

    private HubWindow() {
    }

    static void switched(Context ctx, boolean on, boolean byOwner) {
        if (on && !byOwner) {
            limitedByAgent(ctx);
            return;
        }
        Prefs.setHubWindow(ctx, on);
        startedAt = on ? SystemClock.elapsedRealtime() : NEVER;
        ControlClient.setHubWindow(on, on);
    }

    /** An AI limited the hub's calls: only the owner's tap starts an hour. */
    static void limitedByAgent(Context ctx) {
        Prefs.setHubWindow(ctx, true);
        startedAt = NEVER;
        ControlClient.setHubWindow(true, false);
    }

    /** SecondPhone came to the front: tsfunnel hears the switch again, in case it missed it. */
    static void opened(Context ctx) {
        if (Prefs.hubWindowEnabled(ctx)) ControlClient.setHubWindow(true, false);
    }

    /** A finger that went down at that uptime left SecondPhone's own screen. */
    static void tapped(Context ctx, long downTime) {
        if (!Prefs.hubWindowEnabled(ctx) || RpcDispatcher.inputJustRan() || AiInputs.near(downTime)) return;
        long now = SystemClock.elapsedRealtime();
        if (now - startedAt < TAP_GAP_MS) return;
        startedAt = now;
        ControlClient.setHubWindow(true, true);
    }

    /** The start did not reach tsfunnel: the next tap sends it again. */
    static void forget() {
        startedAt = NEVER;
    }
}
