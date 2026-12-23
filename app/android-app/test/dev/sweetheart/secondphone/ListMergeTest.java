package dev.sweetheart.secondphone;

import java.util.ArrayList;
import java.util.List;

/** The sliding-window merge read_list uses to return each row once. */
final class ListMergeTest {
    static void run() {
        wholeListOnce();
    }

    private static void wholeListOnce() {
        // A list of 30 rows with many repeats, seen 6 at a time, scrolled 4 rows per step.
        List<String> rows = new ArrayList<>();
        for (int i = 0; i < 30; i++) rows.add(i % 7 == 0 ? "Today" : "row" + (i % 5));
        List<String> out = new ArrayList<>();
        List<String> prev = null;
        for (int top = 0; ; top += 4) {
            int end = Math.min(top + 6, rows.size());
            List<String> screen = new ArrayList<>(rows.subList(Math.max(0, end - 6), end));
            if (prev == null) {
                out.addAll(screen);
            } else {
                ListMerge.Result r = ListMerge.merge(prev, screen);
                out.addAll(screen.subList(r.fresh, screen.size()));
            }
            prev = screen;
            if (end == rows.size()) break;
        }
        Check.eq(rows, out, "each row once, repeats kept");
    }
}
