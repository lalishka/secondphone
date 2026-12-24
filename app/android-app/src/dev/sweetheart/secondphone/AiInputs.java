package dev.sweetheart.secondphone;

import android.os.SystemClock;
import java.util.ArrayDeque;

/** When AIs' inputs ran, to tell by the time a touch or key was made ({@code getDownTime}) whether it can be an AI's. */
final class AiInputs {
    static final class Input {
        private final long from;
        private long to = Long.MAX_VALUE;
        /** AIs were allowed on SecondPhone's own screen when it began. */
        private final boolean ownScreen;

        private Input(long from, boolean ownScreen) {
            this.from = from;
            this.ownScreen = ownScreen;
        }
    }

    private static final long KEEP_MS = 60_000L;
    private static final ArrayDeque<Input> inputs = new ArrayDeque<>();

    private AiInputs() {
    }

    static synchronized Input begin(boolean ownScreen) {
        long now = SystemClock.uptimeMillis();
        inputs.removeIf(i -> i.to < now - KEEP_MS);
        Input input = new Input(now, ownScreen);
        inputs.add(input);
        return input;
    }

    /** One that may have been sent counts a little longer, as in {@link RpcDispatcher#inputJustRan}. */
    static synchronized void end(Input input, boolean maybeSent) {
        input.to = SystemClock.uptimeMillis() + (maybeSent ? RpcDispatcher.INPUT_SETTLE_MS : 0L);
    }

    /** Whether a touch or key made at that uptime can be an AI's. */
    static synchronized boolean near(long made) {
        for (Input i : inputs) if (made >= i.from && made <= i.to) return true;
        return false;
    }

    /** The same, for an AI that was allowed on SecondPhone's own screen. */
    static synchronized boolean nearOnOwnScreen(long made) {
        for (Input i : inputs) if (i.ownScreen && made >= i.from && made <= i.to) return true;
        return false;
    }

    static synchronized void clear() {
        inputs.clear();
    }
}
