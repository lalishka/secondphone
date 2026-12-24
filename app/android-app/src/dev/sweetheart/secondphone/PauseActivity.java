package dev.sweetheart.secondphone;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.KeyguardManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;
import android.widget.Button;
import android.widget.Toast;
import java.util.Collections;
import java.util.HashSet;
import java.util.Set;

/**
 * Asks the owner, who just pressed Pause, whether to stay paused. SecondPhone is paused already when this comes
 * up ({@link BridgeService#pauseByOwner}) and only Cancel changes that: closing it, leaving it, the screen going
 * off or the app dying all leave the phone paused, with nothing else to keep.
 *
 * <p>It also carries the notification's Resume: an activity, so that a locked phone asks for the owner first.
 *
 * <p>An AI answers neither. While paused no input goes out, SecondPhone's own windows take none anyway, and a tap
 * that was already on its way is ignored: on Cancel by {@link OwnerTap}, on the notification's Resume, which Android
 * opens without saying who tapped, by {@link RpcDispatcher#inputJustRan}.
 */
public final class PauseActivity extends Activity {
    static final String ACTION_RESUME = "dev.sweetheart.secondphone.RESUME";
    /** How long the window may take to come up; after that it is taken not to have. */
    private static final long OPENING_MS = 3000L;
    /** The second tap of a double tap on the notification's Pause would land on Resume. */
    private static final long DOUBLE_TAP_MS = 1000L;

    /** Uptime when the owner last pressed Pause; 0 for not. */
    private static volatile long pressedAt;
    /** The press that is being saved; its question opens after that, however long it takes. Null for none. */
    private static volatile Object saving;
    /** The press whose window is on its way. Null for none. */
    private static volatile Object opening;
    /** The questions that are on screen. */
    private static final Set<PauseActivity> showing = Collections.synchronizedSet(new HashSet<>());

    private static final String EXTRA_PAUSE = "pause";

    private AlertDialog question;
    /** The pause this window is about ({@link Prefs#pauseNumber}). It ends no other. */
    private long pause;
    /** Resume was pressed on a locked phone. */
    private boolean locked;

    /**
     * The question comes up as soon as the pause is saved. Said before the pause is, so that no AI ends the pause in
     * between. {@link #ask} must follow with the same press, whatever happens: only that takes it back.
     */
    static void willAsk(Object press) {
        saving = press;
    }

    /** Opens the question, where there is a place for it. Without one the phone just stays paused. */
    static void ask(Context from, Object press) {
        pressedAt = SystemClock.uptimeMillis();
        opening = press;
        if (saving == press) saving = null;
        if (!open(from)) {
            opening = null;
            return;
        }
        // Android may hold up this thread once more before the window can come up (for writes of other settings).
        // So the time starts when it is free again, and ends on it too: after the window, if that came first.
        Handler screen = new Handler(Looper.getMainLooper());
        screen.post(() -> screen.postDelayed(() -> {
            if (opening == press) opening = null;
        }, OPENING_MS));
    }

    /** The pause was saved after all, or was not: the open question says what holds now. */
    static void refreshWarning() {
        new Handler(Looper.getMainLooper()).post(() -> {
            for (PauseActivity a : showing.toArray(new PauseActivity[0])) a.question.setMessage(a.message());
        });
    }

    private static boolean open(Context from) {
        // Over a lock screen anyone could answer. The notification's button is there once the phone is open.
        if (LockScreen.isShowing(from)) return false;
        Intent open = new Intent(from, PauseActivity.class).putExtra(EXTRA_PAUSE, Prefs.pauseNumber(from));
        try {
            if (from instanceof Activity) {
                from.startActivity(open);
            } else {
                // Android lets an app open a window from the background only through its accessibility service.
                PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
                if (ax == null) return false;
                ax.closeShade();
                ax.startActivity(open.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_MULTIPLE_TASK
                        | Intent.FLAG_ACTIVITY_NO_ANIMATION | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS));
            }
            return true;
        } catch (RuntimeException e) {
            Log.w("SecondPhone", "Pause question did not open: " + e.getClass().getSimpleName());
            return false;
        }
    }

    /** The second tap of a double tap on Pause, which must not land on what turns SecondPhone back on. */
    static boolean justPressed() {
        return pressedAt > 0L && SystemClock.uptimeMillis() - pressedAt < DOUBLE_TAP_MS;
    }

    /** Whether the owner is being asked now. Until there is an answer, no AI ends the pause (phone_resume). */
    static boolean isAsking() {
        return saving != null || opening != null || !showing.isEmpty();
    }

    /** Resume, for the pause of now. The number is in the address too, or Android would hand it to older buttons. */
    static PendingIntent resumeIntent(Context ctx) {
        long number = Prefs.pauseNumber(ctx);
        return PendingIntent.getActivity(ctx, 0, new Intent(ctx, PauseActivity.class).setAction(ACTION_RESUME)
                        .setData(Uri.fromParts("pause", Long.toString(number), null)).putExtra(EXTRA_PAUSE, number)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        pause = getIntent().getLongExtra(EXTRA_PAUSE, Prefs.pauseNumber(this));
        boolean current = Prefs.isPaused(this) && Prefs.pauseNumber(this) == pause;
        if (ACTION_RESUME.equals(getIntent().getAction())) {
            if (current && !justPressed() && !anAisTap()) {
                // Android asks for the unlock before it opens this. Should it not have, onResume does.
                locked = LockScreen.isShowing(this);
                if (locked) return;
                resume();
            } else if (!current && Prefs.isPaused(this)) {
                // A button from an earlier pause. The one that comes now is for this one.
                BridgeService.refreshNotification();
                Toast.makeText(getApplicationContext(), R.string.toast_paused, Toast.LENGTH_SHORT).show();
            }
            finishAndRemoveTask();
            return;
        }
        if (!current) {
            // Resumed over the cable meanwhile, or an old window that Android brought back.
            finishAndRemoveTask();
            return;
        }
        question = new AlertDialog.Builder(this, R.style.Dialog)
                .setTitle(R.string.pause_question_title)
                .setMessage(message())
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.pause_question_yes, (d, which) -> d.cancel())
                .setOnCancelListener(d -> stayPaused())
                .show();
        // Set here, because the builder's own listener would close the window on a tap that does not count.
        Button cancel = question.getButton(AlertDialog.BUTTON_NEGATIVE);
        OwnerTap tap = OwnerTap.on(cancel);
        cancel.setOnClickListener(v -> {
            if (!tap.isOwners()) {
                sayAnAiIsTapping();
                return;
            }
            resume();
            finishAndRemoveTask();
        });
    }

    private String message() {
        return getString(R.string.pause_question_now) + "\n\n" + getString(Prefs.remoteResumeEnabled(this)
                ? R.string.pause_question_ends_ai : R.string.pause_question_ends_here)
                + (BridgeState.get().pauseUnsaved ? "\n\n" + getString(R.string.pause_not_saved) : "");
    }

    private void stayPaused() {
        // Still paused, unless the cable resumed it while the question was open: the owner's answer is the later one.
        if (!Prefs.isPaused(this)) BridgeService.setPaused(this, true);
        Toast.makeText(getApplicationContext(), R.string.toast_paused, Toast.LENGTH_SHORT).show();
        finishAndRemoveTask();
    }

    private void resume() {
        if (BridgeService.endPause(this, pause)) {
            Toast.makeText(getApplicationContext(), R.string.toast_resumed, Toast.LENGTH_SHORT).show();
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (!locked) return;
        locked = false;
        KeyguardManager km = getSystemService(KeyguardManager.class);
        km.requestDismissKeyguard(this, new KeyguardManager.KeyguardDismissCallback() {
            @Override public void onDismissSucceeded() { unlocked(true); }
            @Override public void onDismissCancelled() { unlocked(false); }
            // Also when it was just about to go.
            @Override public void onDismissError() { unlocked(!LockScreen.isShowing(PauseActivity.this)); }
        });
    }

    private void unlocked(boolean open) {
        if (open) resume();
        finishAndRemoveTask();
    }

    private boolean anAisTap() {
        if (!RpcDispatcher.inputJustRan()) return false;
        sayAnAiIsTapping();
        return true;
    }

    private void sayAnAiIsTapping() {
        Toast.makeText(getApplicationContext(), R.string.toast_ai_is_tapping, Toast.LENGTH_SHORT).show();
    }

    @Override
    protected void onStart() {
        super.onStart();
        if (question == null) return;
        showing.add(this);
        opening = null;
    }

    @Override
    protected void onStop() {
        super.onStop();
        showing.remove(this);
        // Left without an answer.
        if (question != null) finishAndRemoveTask();
    }

    @Override
    protected void onDestroy() {
        showing.remove(this);
        if (question != null) question.dismiss();
        super.onDestroy();
    }
}
