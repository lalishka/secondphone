package dev.sweetheart.secondphone;

import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;

/**
 * Tells the owner's press on one control from an AI's. A click counts as the owner's when no AI's input runs or only
 * just ended ({@link RpcDispatcher#inputJustRan}) and no AI's touch or key still waits for its click here. Whose a
 * touch or key is goes by when it was made ({@link AiInputs}), and nothing that comes after it changes that.
 */
final class OwnerTap implements View.OnTouchListener, View.OnKeyListener {
    /** AIs' touches and keys on this control whose click may still come. */
    private int waiting;

    private OwnerTap() {
    }

    /** Watches v from now on. */
    static OwnerTap on(View v) {
        OwnerTap tap = new OwnerTap();
        v.setOnTouchListener(tap);
        v.setOnKeyListener(tap);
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
        waiting++;
        // The second message comes after that one, so the owner's next press is judged by itself.
        v.post(() -> v.post(() -> waiting--));
    }

    /** Whether the click that is being handled now is the owner's. If not, but it was them, they tap again. */
    boolean isOwners() {
        return waiting == 0 && !RpcDispatcher.inputJustRan();
    }
}
