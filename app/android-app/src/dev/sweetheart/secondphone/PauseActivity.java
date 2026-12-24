package dev.sweetheart.secondphone;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.os.SystemClock;
import android.util.Log;
import android.widget.Toast;

/**
 * Asks the owner, who just pressed Pause, whether to stay paused. SecondPhone is paused already when this comes
 * up ({@link BridgeService#pauseByOwner}) and only Cancel changes that: closing it, leaving it, the screen going
 * off or the app dying all leave the phone paused, with nothing else to keep.
 *
 * <p>It also carries the notification's Turn back on: an activity, so that a locked phone asks for the owner first.
 *
 * <p>An AI answers neither. While paused no input goes out, SecondPhone's own windows take none anyway, and a tap
 * that was already on its way is ignored ({@link RpcDispatcher#inputJustRan}).
 */
public final class PauseActivity extends Activity {
    static final String ACTION_RESUME = "dev.sweetheart.secondphone.RESUME";
    /** How long the window may take to come up; after that it is taken not to have. */
    private static final long OPENING_MS = 3000L;
    /** The second tap of a double tap on the notification's Pause would land on Turn back on. */
    private static final long DOUBLE_TAP_MS = 1000L;

    /** Uptimes: when the owner last pressed Pause, and until when its window is on its way; 0 for not. */
    private static volatile long pressedAt;
    private static volatile long openingUntil;
    private static volatile boolean showing;

    private AlertDialog question;

    /** Opens the question, where there is a place for it. Without one the phone just stays paused. */
    static void ask(Context from) {
        pressedAt = SystemClock.uptimeMillis();
        // Over a lock screen anyone could answer. The notification's button is there once the phone is open.
        if (LockScreen.isShowing(from)) return;
        Intent open = new Intent(from, PauseActivity.class);
        try {
            if (from instanceof Activity) {
                from.startActivity(open);
            } else {
                // Android lets an app open a window from the background only through its accessibility service.
                PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
                if (ax == null) return;
                ax.closeShade();
                ax.startActivity(open.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_MULTIPLE_TASK
                        | Intent.FLAG_ACTIVITY_NO_ANIMATION | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS));
            }
            openingUntil = SystemClock.uptimeMillis() + OPENING_MS;
        } catch (RuntimeException e) {
            Log.w("SecondPhone", "Pause question did not open: " + e.getClass().getSimpleName());
        }
    }

    /** Whether the owner is being asked now. Until there is an answer, no AI ends the pause (phone_resume). */
    static boolean isAsking() {
        return showing || SystemClock.uptimeMillis() < openingUntil;
    }

    static PendingIntent resumeIntent(Context ctx) {
        return PendingIntent.getActivity(ctx, 0, new Intent(ctx, PauseActivity.class).setAction(ACTION_RESUME)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (ACTION_RESUME.equals(getIntent().getAction())) {
            boolean doubleTap = pressedAt > 0L && SystemClock.uptimeMillis() - pressedAt < DOUBLE_TAP_MS;
            if (Prefs.isPaused(this) && !doubleTap && !anAisTap()) resume();
            finishAndRemoveTask();
            return;
        }
        if (!Prefs.isPaused(this)) {
            // Resumed over the cable meanwhile, or an old window that Android brought back.
            finishAndRemoveTask();
            return;
        }
        question = new AlertDialog.Builder(this, R.style.Dialog)
                .setTitle(R.string.pause_question_title)
                .setMessage(getString(R.string.pause_question_now) + "\n\n" + getString(Prefs.remoteResumeEnabled(this)
                        ? R.string.pause_question_ends_ai : R.string.pause_question_ends_here))
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.pause_question_yes, (d, which) -> d.cancel())
                .setOnCancelListener(d -> stayPaused())
                .show();
        // Set here, because the builder's own listener would close the window on a tap that does not count.
        question.getButton(AlertDialog.BUTTON_NEGATIVE).setOnClickListener(v -> {
            if (anAisTap()) return;
            resume();
            finishAndRemoveTask();
        });
    }

    private void stayPaused() {
        // Still paused, unless the cable resumed it while the question was open: the owner's answer is the later one.
        if (!Prefs.isPaused(this)) BridgeService.setPaused(this, true);
        Toast.makeText(getApplicationContext(), R.string.toast_paused, Toast.LENGTH_SHORT).show();
        finishAndRemoveTask();
    }

    private void resume() {
        BridgeService.setPaused(this, false);
        Toast.makeText(getApplicationContext(), R.string.toast_resumed, Toast.LENGTH_SHORT).show();
    }

    private boolean anAisTap() {
        if (!RpcDispatcher.inputJustRan()) return false;
        Toast.makeText(getApplicationContext(), R.string.toast_ai_is_tapping, Toast.LENGTH_SHORT).show();
        return true;
    }

    @Override
    protected void onStart() {
        super.onStart();
        showing = question != null;
        openingUntil = 0L;
    }

    @Override
    protected void onStop() {
        super.onStop();
        showing = false;
        // Left without an answer.
        finishAndRemoveTask();
    }

    @Override
    protected void onDestroy() {
        showing = false;
        if (question != null) question.dismiss();
        super.onDestroy();
    }
}
