package dev.sweetheart.secondphone;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;

/**
 * Holds Android's file picker for {@link FileTransfer}: only an activity gets the answer, and with it the right to
 * read that one file. It shows nothing of its own and goes when the picker does.
 */
public final class FilePickActivity extends Activity {
    static final String FILE = "file";
    private static final int PICK = 1;

    private final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable close = this::close;
    private FileTransfer.Window window;

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        FileTransfer.Window w = FileTransfer.window();
        // A late or repeated start must not claim another request.
        if (state != null || w == null || w.activity != null || !w.open()
                || !w.id.equals(getIntent().getStringExtra(FILE)) || PauseGate.stopped(this, w.pause)) {
            finishAndRemoveTask();
            return;
        }
        window = w;
        w.activity = this;
        Intent pick = new Intent(w.saveAs == null ? Intent.ACTION_OPEN_DOCUMENT : Intent.ACTION_CREATE_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE)
                .setType(w.mime)
                // Files on this phone, not the owner's cloud drives.
                .putExtra(Intent.EXTRA_LOCAL_ONLY, true);
        if (w.saveAs != null) pick.putExtra(Intent.EXTRA_TITLE, w.saveAs);
        try {
            startActivityForResult(pick, PICK);
            main.postDelayed(close, FileTransfer.WINDOW_MS);
        } catch (RuntimeException e) {
            close();
        }
    }

    @Override protected void onStop() {
        super.onStop();
        if (window != null) window.shown = true;
    }

    @Override protected void onPause() {
        super.onPause();
        if (window != null) window.shown = true;
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        if (request != PICK || window == null) return;
        if (result != RESULT_OK || data == null) {
            close();
            return;
        }
        FileTransfer.chosen(getApplicationContext(), window, data.getData(), () -> runOnUiThread(this::finishAndRemoveTask));
    }

    /** Ends the picker too, whoever closes this. */
    void close() {
        if (window != null) FileTransfer.cancelled(window);
        finishActivity(PICK);
        finishAndRemoveTask();
    }

    @Override protected void onDestroy() {
        main.removeCallbacks(close);
        super.onDestroy();
    }
}
