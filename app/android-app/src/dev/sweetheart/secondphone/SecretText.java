package dev.sweetheart.secondphone;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Typeface;
import android.util.TypedValue;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;

/**
 * One line of text that the owner sees and no picture of the screen shows. It has a secure surface of its own, which
 * Android leaves black in every screenshot, recording and recents picture, while the window around it is captured as
 * usual. No accessibility tree holds the text either: it is only drawn.
 */
final class SecretText extends SurfaceView implements SurfaceHolder.Callback {
    private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final int background;
    private String text = "";
    /** Android has a surface up to draw on. */
    private boolean ready;

    SecretText(Context ctx, int sp, int color, int background) {
        super(ctx);
        this.background = background;
        paint.setColor(color);
        paint.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
        paint.setLetterSpacing(0.055f);
        paint.setTextSize(TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, sp, getResources().getDisplayMetrics()));
        setSecure(true);
        setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        getHolder().addCallback(this);
    }

    void setText(String s) {
        if (text.equals(s)) return;
        text = s;
        requestLayout();
        draw(getHolder());
    }

    @Override protected void onMeasure(int widthSpec, int heightSpec) {
        Paint.FontMetrics f = paint.getFontMetrics();
        setMeasuredDimension(resolveSize((int) Math.ceil(paint.measureText(text)), widthSpec),
                resolveSize((int) Math.ceil(f.bottom - f.top), heightSpec));
    }

    void paint(Canvas c) {
        c.drawColor(background);
        c.drawText(text, 0, -paint.getFontMetrics().top, paint);
    }

    private void draw(SurfaceHolder holder) {
        if (!ready) return;
        Canvas c = holder.lockCanvas();
        if (c == null) return;
        try {
            paint(c);
        } finally {
            holder.unlockCanvasAndPost(c);
        }
    }

    @Override public void surfaceCreated(SurfaceHolder holder) {
        ready = true;
        draw(holder);
    }

    @Override public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {
        draw(holder);
    }

    @Override public void surfaceDestroyed(SurfaceHolder holder) {
        ready = false;
    }
}
