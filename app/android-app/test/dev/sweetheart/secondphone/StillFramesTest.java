package dev.sweetheart.secondphone;

import java.util.Arrays;

final class StillFramesTest {
    /** A grey picture of w x h pixels with one box of another grey on it. */
    private static byte[] cells(int w, int h, double[] region, int back, int x, int y, int bw, int bh, int grey) {
        StillFrames.Area a = StillFrames.Area.of(w, h, region);
        return StillFrames.cells(a, (left, top, width, out) -> {
            for (int i = 0; i < width; i++) {
                int px = left + i;
                boolean in = px >= x && px < x + bw && top >= y && top < y + bh;
                int g = in ? grey : back;
                out[i] = 0xFF000000 | g << 16 | g << 8 | g;
            }
        });
    }

    private static byte[] plain(int grey) {
        return cells(1080, 2400, null, grey, 0, 0, 0, 0, 0);
    }

    static void run() {
        StillFrames.Area full = StillFrames.Area.of(1080, 2400, null);
        Check.eq(StillFrames.LONG_SIDE, full.rows, "the long side sets the grid");
        Check.eq(43, full.cols, "the short side keeps the shape");
        StillFrames.Area part = StillFrames.Area.of(1000, 2000, new double[] {0.5, 0.25, 0.5, 0.1});
        Check.eq("500,500,500,200", part.left + "," + part.top + "," + part.width + "," + part.height, "fractions to pixels");
        StillFrames.Area dot = StillFrames.Area.of(1080, 2400, new double[] {0.9999, 0.9999, 0.0001, 0.0001});
        Check.that(dot.width >= 1 && dot.height >= 1 && dot.left + dot.width <= 1080 && dot.top + dot.height <= 2400,
                "a tiny region stays inside the screen");
        Check.that(dot.cols >= 1 && dot.rows >= 1, "a tiny region has a cell");

        Check.that(plain(200)[0] == (byte) 200, "grey is kept");
        Check.eq(0.0, StillFrames.changedPercent(plain(100), plain(100)), "same picture");
        Check.eq(100.0, StillFrames.changedPercent(plain(0), plain(255)), "all changed");
        Check.eq(0.0, StillFrames.changedPercent(plain(100), plain(104)), "a slight shade is no change");
        Check.eq(100.0, StillFrames.changedPercent(plain(0), new byte[3]), "another size is a change");

        // What a text cursor, a small spinner and a moved card do at the default tolerance.
        double caret = StillFrames.changedPercent(plain(255), cells(1080, 2400, null, 255, 300, 800, 4, 60, 0));
        double spinner = StillFrames.changedPercent(
                cells(1080, 2400, null, 255, 480, 1140, 120, 60, 40), cells(1080, 2400, null, 255, 480, 1200, 120, 60, 40));
        Check.that(caret <= StillFrames.DEFAULT_TOLERANCE, "a blinking cursor does not count: " + caret);
        Check.that(spinner > StillFrames.DEFAULT_TOLERANCE, "a loading spinner counts: " + spinner);

        // The same small change fills a region around it.
        double[] box = {0.4, 0.4, 0.2, 0.2};
        double inRegion = StillFrames.changedPercent(cells(1080, 2400, box, 255, 480, 1140, 120, 60, 40),
                cells(1080, 2400, box, 255, 480, 1200, 120, 60, 40));
        Check.that(inRegion > spinner * 10, "a region makes a small change big: " + inRegion);
        Check.that(Arrays.equals(cells(1080, 2400, box, 255, 0, 0, 1080, 400, 0), cells(1080, 2400, box, 255, 0, 0, 1080, 300, 0)),
                "what moves outside the region is not seen");

        // Still once the picture has held for quietMs, not at the first equal pair.
        StillFrames s = new StillFrames(0.2, 800);
        Check.that(!s.add(plain(10), 0), "one frame says nothing");
        Check.that(!s.add(plain(10), 400), "400 ms of 800");
        Check.that(s.add(plain(10), 800), "held for 800 ms");
        Check.eq(3, s.frames, "frames");

        s = new StillFrames(0.2, 800);
        s.add(plain(10), 0);
        s.add(plain(10), 400);
        Check.that(!s.add(plain(90), 800), "a change starts the count again");
        Check.eq(100.0, s.changedPercent, "the last change is reported");
        Check.that(!s.add(plain(90), 1200), "400 ms since the change");
        Check.that(s.add(plain(90), 1600), "held again");

        // A slow fade never differs much from the frame before it.
        s = new StillFrames(0.2, 800);
        boolean still = false;
        for (int i = 0; i < 20; i++) still |= s.add(plain(i * 6), i * 400L);
        Check.that(!still, "a slow fade is not still");

        // tolerance lets a moving background pass; 100 accepts anything.
        s = new StillFrames(100, 400);
        s.add(plain(0), 0);
        Check.that(s.add(plain(255), 400), "tolerance 100");
    }
}
