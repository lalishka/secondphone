package dev.sweetheart.secondphone;

import android.content.Context;
import android.os.Bundle;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;

/**
 * Tells the owner's press on one control from an AI's. A click counts as the owner's when no AI's input runs or only
 * just ended ({@link RpcDispatcher#inputJustRan}), no AI's touch or key still waits for its click here, and our own
 * accessibility service did not make it. Whose a touch or key is goes by when it was made ({@link AiInputs}), and
 * nothing that comes after it changes that. What another accessibility tool does counts as the owner's hand.
 */
final class OwnerTap extends View.AccessibilityDelegate implements View.OnTouchListener, View.OnKeyListener {
    /** On every action our own service performs on a view of SecondPhone's (PhoneAccessibilityService.press). */
    static final String BY_AI = "dev.sweetheart.secondphone.by_ai";

    private final Context ctx;
    /** AIs' touches and keys on this control whose click may still come. */
    private int waiting;
    /** Those of them that were made while AIs were allowed on SecondPhone's own screen. */
    private int waitingOnOwnScreen;
    /** Our own service is clicking right now. */
    private boolean byAi;

    private OwnerTap(Context ctx) {
        this.ctx = ctx;
    }

    /** Watches v from now on. */
    static OwnerTap on(View v) {
        OwnerTap tap = new OwnerTap(v.getContext().getApplicationContext());
        v.setOnTouchListener(tap);
        v.setOnKeyListener(tap);
        v.setAccessibilityDelegate(tap);
        return tap;
    }

    @Override public boolean onTouch(View v, MotionEvent e) {
        if (e.getActionMasked() == MotionEvent.ACTION_UP) released(v, e.getDownTime());
        return false;
    }

    @Override public boolean onKey(View v, int code, KeyEvent e) {
        if (e.getAction() == KeyEvent.ACTION_UP) released(v, e.getDownTime());
        return false;
    }

    /** Only letting go makes a click: a key's at once, a touch's in a message that v posts to itself right after this. */
    private void released(View v, long made) {
        if (!AiInputs.near(made)) return;
        int onOwnScreen = AiInputs.nearOnOwnScreen(made) || Prefs.ownScreenOpen(ctx) ? 1 : 0;
        waiting++;
        waitingOnOwnScreen += onOwnScreen;
        // The second message comes after that one, so the owner's next press is judged by itself.
        v.post(() -> v.post(() -> {
            waiting--;
            waitingOnOwnScreen -= onOwnScreen;
        }));
    }

    /** The click comes within this call. */
    @Override public boolean performAccessibilityAction(View host, int action, Bundle args) {
        boolean before = byAi;
        byAi = args != null && args.getBoolean(BY_AI);
        try {
            return super.performAccessibilityAction(host, action, args);
        } finally {
            byAi = before;
        }
    }

    /** Whether the click that is being handled now is the owner's. If not, but it was them, they tap again. */
    boolean isOwners() {
        return !byAi && waiting == 0 && !RpcDispatcher.inputJustRan();
    }

    /** Whether it can be from an AI that was allowed on this screen when it pressed, also if it no longer is. */
    boolean madeWhileAIsMayUseIt() {
        return byAi || waitingOnOwnScreen > 0;
    }
}
