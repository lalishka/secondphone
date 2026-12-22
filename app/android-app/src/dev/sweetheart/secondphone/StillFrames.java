package dev.sweetheart.secondphone;

/**
 * Tells when a picture has stopped changing, for screens that have no nodes to
 * wait for (games, canvases, video). Each frame is reduced to a small grid of
 * grey cells. The picture is still once every frame for quietMs has matched the
 * first one of that stretch: comparing with that one, not with the frame
 * before, also notices a slow fade. Holds grids only, never a picture.
 */
final class StillFrames {
    /** Cells along the longer side of the area. */
    static final int LONG_SIDE = 96;
    /** Pixel rows averaged into one cell; every pixel of such a row counts. */
    private static final int ROWS_PER_CELL = 4;
    /** Grey levels (of 255) a cell may differ by and still be the same. */
    private static final int CELL_DELTA = 8;

    /** Percent of the area that may change. A blinking text cursor stays below it, a loading spinner does not. */
    static final double DEFAULT_TOLERANCE = 0.2;
    static final int DEFAULT_QUIET_MS = 800;
    static final int MIN_QUIET_MS = 300;
    static final int MAX_QUIET_MS = 5000;
    static final int DEFAULT_TIMEOUT_MS = 5000;
    static final int MAX_TIMEOUT_MS = 10000;

    /** Reads the ARGB pixels (left..left+width, y) into out. */
    interface Rows {
        void read(int left, int y, int width, int[] out);
    }

    /** The part of a frame that is compared, in pixels, and its grid. */
    static final class Area {
        final int left, top, width, height, cols, rows;

        private Area(int left, int top, int width, int height) {
            this.left = left;
            this.top = top;
            this.width = width;
            this.height = height;
            double cell = Math.max(1.0, Math.max(width, height) / (double) LONG_SIDE);
            cols = Math.max(1, (int) Math.round(width / cell));
            rows = Math.max(1, (int) Math.round(height / cell));
        }

        /** @param region x, y, width, height as fractions of the screen (0 to 1), or null for all of it */
        static Area of(int w, int h, double[] region) {
            if (region == null) return new Area(0, 0, w, h);
            int left = Math.min(w - 1, (int) (region[0] * w));
            int top = Math.min(h - 1, (int) (region[1] * h));
            int right = Math.min(w, (int) Math.ceil((region[0] + region[2]) * w - 1e-6));
            int bottom = Math.min(h, (int) Math.ceil((region[1] + region[3]) * h - 1e-6));
            return new Area(left, top, Math.max(1, right - left), Math.max(1, bottom - top));
        }
    }

    static byte[] cells(Area a, Rows src) {
        byte[] out = new byte[a.cols * a.rows];
        int[] line = new int[a.width];
        long[] sum = new long[a.cols];
        int[] count = new int[a.cols];
        for (int r = 0; r < a.rows; r++) {
            java.util.Arrays.fill(sum, 0);
            java.util.Arrays.fill(count, 0);
            int y0 = (int) ((long) r * a.height / a.rows), y1 = (int) ((long) (r + 1) * a.height / a.rows);
            int n = Math.min(ROWS_PER_CELL, y1 - y0);
            for (int i = 0; i < n; i++) {
                src.read(a.left, a.top + y0 + (int) ((i + 0.5) * (y1 - y0) / n), a.width, line);
                for (int x = 0; x < a.width; x++) {
                    int p = line[x], c = (int) ((long) x * a.cols / a.width);
                    sum[c] += (299 * (p >> 16 & 255) + 587 * (p >> 8 & 255) + 114 * (p & 255)) / 1000;
                    count[c]++;
                }
            }
            for (int c = 0; c < a.cols; c++) out[r * a.cols + c] = (byte) (sum[c] / Math.max(1, count[c]));
        }
        return out;
    }

    /** Percent of the cells that differ. Grids of different sizes (the screen turned) differ entirely. */
    static double changedPercent(byte[] a, byte[] b) {
        if (a.length != b.length) return 100;
        int changed = 0;
        for (int i = 0; i < a.length; i++) {
            if (Math.abs((a[i] & 255) - (b[i] & 255)) > CELL_DELTA) changed++;
        }
        return changed * 100.0 / a.length;
    }

    private final double tolerance;
    private final long quietMs;
    private byte[] first;
    private long firstAt;
    int frames;
    /** How much the last frame differed from the first of its stretch. */
    double changedPercent;

    StillFrames(double tolerance, long quietMs) {
        this.tolerance = tolerance;
        this.quietMs = quietMs;
    }

    /** Takes the next frame, captured at atMs. Returns whether the picture is still. */
    boolean add(byte[] cells, long atMs) {
        frames++;
        if (first != null) {
            changedPercent = changedPercent(first, cells);
            if (changedPercent <= tolerance) return atMs - firstAt >= quietMs;
        }
        first = cells;
        firstAt = atMs;
        return false;
    }
}
