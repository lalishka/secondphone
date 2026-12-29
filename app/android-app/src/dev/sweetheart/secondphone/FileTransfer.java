package dev.sweetheart.secondphone;

import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ProviderInfo;
import android.database.Cursor;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.os.PowerManager;
import android.os.StatFs;
import android.os.SystemClock;
import android.provider.DocumentsContract;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.system.ErrnoException;
import android.system.OsConstants;
import android.webkit.MimeTypeMap;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.Inet4Address;
import java.security.MessageDigest;
import java.text.SimpleDateFormat;
import java.util.Collections;
import java.util.Date;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.CountDownLatch;
import java.util.regex.Pattern;
import org.json.JSONObject;

/**
 * The app's side of phone_file. tsfunnel moves the bytes between the computer and a folder of the app's own
 * (tsfunnel/files.go); this puts a file that arrived where the gallery and Files show it, and brings one that was
 * chosen in Android's own picker into that folder. Neither needs a permission: the app writes only files it makes, and
 * reads only the one file that was picked.
 */
final class FileTransfer {
    private FileTransfer() {}

    static final String FOLDER = "SecondPhone";
    /** How long the picker stays open. */
    static final long WINDOW_MS = 3 * 60_000L;
    private static final long ANSWER_MS = 8000L;
    /** A copy stops when less than this is left (half of fileSpare in files.go), and looks after so many bytes. */
    private static final long KEEP_FREE = 250L << 20;
    private static final long CHECK_EVERY = 8L << 20;
    /** tsfunnel asks again every 30 seconds while bytes are on their way. */
    private static final long AWAKE_MS = 90_000L;
    private static final Pattern ID = Pattern.compile("f[0-9a-f]{16}");

    /** A window of the picker, for one file. Only the latest one counts. */
    static final class Window {
        final String id;
        /** null: choose a file to take. Otherwise the name to save the file under (Android 8 and 9). */
        final String saveAs;
        final String mime;
        final long max;
        /** The AI that asked and its turn at the screen: the window goes with either. */
        final String caller;
        final long turn;
        final Long pause = PauseGate.number();
        /** The last tap of that AI in the picker. */
        volatile Tap tap;
        private JSONObject state = state("picking");
        volatile FilePickActivity activity;
        /** Android's window has been asked for and is in front of ours. */
        volatile boolean shown;

        Window(String id, String saveAs, String mime, long max, String caller, long turn) {
            this.id = id;
            this.saveAs = saveAs;
            this.mime = mime;
            this.max = max;
            this.caller = caller;
            this.turn = turn;
        }

        synchronized void set(JSONObject now) {
            // What was refused or dropped stays so.
            if (open()) state = now;
        }

        synchronized boolean open() {
            String s = state.optString("state");
            return "picking".equals(s) || "copying".equals(s);
        }

        synchronized boolean picking() {
            return "picking".equals(state.optString("state"));
        }

        synchronized JSONObject get() {
            return state;
        }

        void refuse(String code, String message) {
            try {
                set(state("refused").put("error_code", code).put("error", message));
            } catch (Exception ignored) {
            }
        }
    }

    /** A tap of the AI: what the row it landed on says, and until when a choice can come from it. */
    static final class Tap {
        final Set<String> row;
        volatile long until = Long.MAX_VALUE;

        Tap(Set<String> row) {
            this.row = row;
        }
    }

    private static final String NOT_BY_AI = "picked_by_owner";
    private static final String NOT_BY_AI_WHY = "The phone could not tell that this connection's own tap chose the file, so it was not taken.";

    private static volatile Window window;
    private static PowerManager.WakeLock awake;

    static Window window() {
        return window;
    }

    private static JSONObject state(String name) {
        try {
            return new JSONObject().put("state", name);
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    private static File file(Context ctx, JSONObject p) throws BridgeException {
        String id = p.optString("file", "");
        if (!ID.matcher(id).matches()) throw BridgeException.notSent("invalid_args", "No such file.");
        return new File(new File(ctx.getFilesDir(), "tsnet-state/transfers"), id);
    }

    /** What tsfunnel must know before it opens an address: the network, and whether a notice would show. */
    static JSONObject prepare(Context ctx) throws Exception {
        JSONObject out = new JSONObject();
        out.put("sdk", Build.VERSION.SDK_INT);
        out.put("notices", BridgeService.canNotice(ctx));
        ConnectivityManager cm = ctx.getSystemService(ConnectivityManager.class);
        Network network = cm.getActiveNetwork();
        out.put("metered", network != null && cm.isActiveNetworkMetered());
        NetworkCapabilities caps = network == null ? null : cm.getNetworkCapabilities(network);
        LinkProperties link = network == null ? null : cm.getLinkProperties(network);
        if (caps != null && link != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) {
            for (LinkAddress a : link.getLinkAddresses()) {
                if (a.getAddress() instanceof Inet4Address) out.put("wifi_ip", a.getAddress().getHostAddress());
            }
        }
        return out;
    }

    /** Keeps the processor on for a while, so that a file goes on with the screen off. It ends by itself. */
    static synchronized JSONObject awake(Context ctx) throws Exception {
        if (awake == null) {
            awake = ctx.getApplicationContext().getSystemService(PowerManager.class)
                    .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "SecondPhone:File");
            awake.setReferenceCounted(false);
        }
        awake.acquire(AWAKE_MS);
        return new JSONObject().put("ok", true);
    }

    // ---- to the gallery, Android 10 and newer ------------------------------------------

    private static final class Save {
        final CountDownLatch done = new CountDownLatch(1);
        volatile JSONObject result;
        volatile BridgeException error;
    }

    private static final ConcurrentHashMap<String, Save> saves = new ConcurrentHashMap<>();

    /** Starts to save the file, or waits on; {"saved":false} says to ask again. */
    static JSONObject save(Context ctx, JSONObject p) throws Exception {
        File from = file(ctx, p);
        String id = from.getName();
        String name = p.optString("name", "");
        String kind = p.optString("kind", "file");
        String mime = mime(name, p.optString("mime", ""));
        Long pause = PauseGate.number();
        Save fresh = new Save();
        Save save = saves.putIfAbsent(id, fresh);
        if (save == null) {
            save = fresh;
            new Thread(() -> {
                try {
                    fresh.result = insert(ctx, from, name, kind, mime, pause);
                } catch (BridgeException e) {
                    fresh.error = e;
                } catch (Exception e) {
                    fresh.error = failed(e, "save_failed", "The phone could not save the file.");
                } finally {
                    fresh.done.countDown();
                }
            }, "secondphone-file-save").start();
        }
        if (!save.done.await(ANSWER_MS, TimeUnit.MILLISECONDS)) return new JSONObject().put("saved", false);
        saves.remove(id, save);
        if (save.error != null) throw save.error;
        return save.result;
    }

    private static BridgeException failed(Exception e, String code, String message) {
        for (Throwable t = e; t != null; t = t.getCause()) {
            if (t instanceof ErrnoException && ((ErrnoException) t).errno == OsConstants.ENOSPC) {
                return BridgeException.notSent("storage_full", "The phone ran out of storage.");
            }
        }
        return BridgeException.notSent(code, message);
    }

    private static String mime(String name, String told) {
        if (!told.isEmpty()) return told;
        int dot = name.lastIndexOf('.');
        String known = dot < 0 ? null : MimeTypeMap.getSingleton()
                .getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
        return known != null ? known : "application/octet-stream";
    }

    /** Android looks for a free name when a file is shown, and does not hold it: two at once can get the same. */
    private static final Object NAMING = new Object();

    private static JSONObject insert(Context ctx, File from, String name, String kind, String mime, Long pause) throws Exception {
        Uri into;
        String folder;
        if ("image".equals(kind)) {
            into = MediaStore.Images.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY);
            folder = Environment.DIRECTORY_PICTURES;
        } else if ("video".equals(kind)) {
            into = MediaStore.Video.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY);
            folder = Environment.DIRECTORY_MOVIES;
        } else {
            into = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY);
            folder = Environment.DIRECTORY_DOWNLOADS;
        }
        folder += "/" + FOLDER;
        ContentResolver cr = ctx.getContentResolver();
        ContentValues v = new ContentValues();
        // On its way the file goes by the transfer's id: Android gives two of one name and one second the same path.
        int dot = name.lastIndexOf('.');
        v.put(MediaStore.MediaColumns.DISPLAY_NAME, from.getName() + (dot < 0 ? "" : name.substring(dot)));
        v.put(MediaStore.MediaColumns.MIME_TYPE, mime);
        v.put(MediaStore.MediaColumns.RELATIVE_PATH, folder);
        // Nobody sees the file before all of it is there.
        v.put(MediaStore.MediaColumns.IS_PENDING, 1);
        Uri row = cr.insert(into, v);
        if (row == null) throw new IOException("no row");
        boolean kept = false;
        Stop stop = () -> !from.exists() || PauseGate.stopped(ctx, pause);
        try {
            try (InputStream in = new FileInputStream(from); OutputStream out = cr.openOutputStream(row, "w")) {
                copy(ctx, in, out, null, Long.MAX_VALUE, stop);
            }
            // Closing can take a while: this is the last look before the file shows.
            if (stop.now()) throw ended();
            synchronized (NAMING) {
                if (show(cr, row, name) != 1) throw new IOException("the row is gone");
            }
            kept = true;
        } finally {
            if (!kept) cr.delete(row, null, null);
        }
        // Android 10 numbers the file and not always its display name.
        String path = text(cr, row, MediaStore.MediaColumns.DATA);
        String saved = path.isEmpty() ? displayName(cr, row) : path.substring(path.lastIndexOf('/') + 1);
        return new JSONObject().put("saved", true).put("name", saved.isEmpty() ? name : saved).put("folder", folder);
    }

    /** Android numbers files of one name up to 31 and then gives up: such a file gets the time in its name. */
    private static int show(ContentResolver cr, Uri row, String name) {
        ContentValues v = new ContentValues();
        v.put(MediaStore.MediaColumns.DISPLAY_NAME, name);
        v.put(MediaStore.MediaColumns.IS_PENDING, 0);
        try {
            return cr.update(row, v, null, null);
        } catch (RuntimeException e) {
            int dot = name.lastIndexOf('.');
            String stem = dot < 0 ? name : name.substring(0, dot);
            String time = new SimpleDateFormat("yyyyMMdd-HHmmss", Locale.ROOT).format(new Date());
            v.put(MediaStore.MediaColumns.DISPLAY_NAME, stem + " " + time + name.substring(stem.length()));
            return cr.update(row, v, null, null);
        }
    }

    private static String displayName(ContentResolver cr, Uri uri) {
        return text(cr, uri, OpenableColumns.DISPLAY_NAME);
    }

    private static String text(ContentResolver cr, Uri uri, String column) {
        try (Cursor c = cr.query(uri, new String[]{column}, null, null, null)) {
            String value = c != null && c.moveToFirst() ? c.getString(0) : null;
            return value == null ? "" : value;
        } catch (RuntimeException e) {
            return "";
        }
    }

    private interface Stop {
        boolean now();
    }

    private static long copy(Context ctx, InputStream in, OutputStream out, MessageDigest sum, long max, Stop stop) throws Exception {
        if (in == null || out == null) throw new IOException("not opened");
        byte[] buf = new byte[256 << 10];
        long all = 0;
        long looked = 0;
        for (int n; (n = in.read(buf)) >= 0; ) {
            if (stop.now()) break;
            all += n;
            if (all - looked >= CHECK_EVERY) {
                looked = all;
                if (new StatFs(ctx.getFilesDir().getPath()).getAvailableBytes() < KEEP_FREE) {
                    throw BridgeException.notSent("storage_full", "The phone ran out of storage.");
                }
            }
            if (all > max) throw BridgeException.notSent("file_too_big", "The file is too big.");
            out.write(buf, 0, n);
            if (sum != null) sum.update(buf, 0, n);
        }
        out.flush();
        if (stop.now()) throw ended();
        return all;
    }

    private static BridgeException ended() {
        return BridgeException.notSent("transfer_ended", "The transfer was ended.");
    }

    // ---- the picker ----------------------------------------------------------------------

    /** Opens the picker, or on Android 8 and 9 the window that asks where to save. */
    static JSONObject openWindow(Context ctx, JSONObject p, boolean save, long until) throws Exception {
        file(ctx, p);
        Window w = new Window(p.getString("file"), save ? p.optString("name", "file") : null,
                save ? mime(p.optString("name", ""), p.optString("mime", "")) : "*/*", p.optLong("max", 0),
                p.optString(RpcDispatcher.PARAM_CALLER_ID, ""), p.optLong(RpcDispatcher.PARAM_SCREEN_TURN, 0L));
        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        if (ax == null) {
            throw BridgeException.notSent("accessibility_disabled",
                    "The SecondPhone accessibility service is not enabled on the phone.");
        }
        PhoneAccessibilityService.Snapshot before = ax.snapshot();
        Window old = window;
        if (old != null) drop(old);
        PauseGate.check(ctx);
        window = w;
        try {
            ctx.startActivity(new Intent(ctx, FilePickActivity.class).putExtra(FilePickActivity.FILE, w.id)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_MULTIPLE_TASK
                            | Intent.FLAG_ACTIVITY_NO_ANIMATION | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS));
        } catch (RuntimeException e) {
            throw BridgeException.notSent("launch_failed", "The file window did not open.");
        }
        // The picker is another app: it is there once that app is in front.
        while (w.open() && !w.shown && SystemClock.uptimeMillis() < until) Thread.sleep(50);
        if (!w.open()) throw BridgeException.notSent("launch_failed", "The file window did not open.");
        JSONObject out = new JSONObject().put("outcome", BridgeException.SENT);
        ax.finishAction(out, before, SystemClock.uptimeMillis(), new JSONObject());
        return out;
    }

    static JSONObject picked(Context ctx, JSONObject p) throws Exception {
        file(ctx, p);
        Window w = window;
        return w != null && w.id.equals(p.optString("file")) ? w.get() : state("cancelled");
    }

    /**
     * The transfer is over: its window closes. This also comes while paused. With "picking" only the AI's turn at the
     * screen is over, and a file that was chosen already goes on.
     */
    static JSONObject drop(Context ctx, JSONObject p) throws Exception {
        File left = file(ctx, p);
        Window w = window;
        if (w != null && w.id.equals(left.getName()) && (w.picking() || !p.optBoolean("picking"))) drop(w);
        return new JSONObject().put("ok", true);
    }

    private static void drop(Window w) {
        w.set(state("cancelled"));
        FilePickActivity a = w.activity;
        if (a != null) a.runOnUiThread(a::close);
    }

    /** Another AI, or another turn of the same one, uses the screen: the picker is not theirs. */
    static void screenUsed(String caller, long turn) {
        Window w = window;
        if (w != null && w.picking() && !(w.caller.equals(caller) && w.turn == turn)) drop(w);
    }

    /** An AI is about to tap the row with these texts. */
    static void tapping(String caller, Set<String> row) {
        Window w = window;
        if (w != null && w.saveAs == null && w.caller.equals(caller)) w.tap = new Tap(row);
    }

    static boolean waitsForTap() {
        Window w = window;
        return w != null && w.saveAs == null && w.picking();
    }

    /** The input is over; what a tap opens may take a moment longer. */
    static void inputEnded(boolean maybeSent) {
        Window w = window;
        Tap tap = w == null ? null : w.tap;
        if (tap != null && tap.until == Long.MAX_VALUE) {
            tap.until = SystemClock.uptimeMillis() + (maybeSent ? RpcDispatcher.INPUT_SETTLE_MS : 0L);
        }
    }

    static void cancelled(Window w) {
        w.set(state("cancelled"));
    }

    /**
     * Something was chosen. The owner's own choice stays on the phone: only a tap of the AI that asked, on the row of
     * that very file, sends it out. The picker is Android's and does not say who tapped, so both have to fit: the time,
     * and the name the row showed. Where that cannot be told, the file stays.
     *
     * @param opened runs when the file is open and the activity, which holds the right to read it, may go
     */
    static void chosen(Context ctx, Window w, Uri uri, Runnable opened) {
        Tap tap = w.tap;
        Set<String> row = tap != null && SystemClock.uptimeMillis() <= tap.until ? tap.row : Collections.emptySet();
        if (w.saveAs == null && row.isEmpty()) {
            w.refuse(NOT_BY_AI, NOT_BY_AI_WHY);
        } else if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme()) || !allowed(ctx, uri)) {
            w.refuse("pick_not_allowed", "Files of this app are not taken.");
        }
        if (!w.open() || PauseGate.stopped(ctx, w.pause)) {
            cancelled(w);
            opened.run();
            return;
        }
        w.set(state("copying"));
        new Thread(() -> {
            try {
                if (w.saveAs == null) take(ctx, w, uri, row, opened);
                else saveTo(ctx, w, uri, opened);
            } catch (BridgeException e) {
                w.refuse(e.code, e.getMessage());
            } catch (Exception e) {
                BridgeException why = failed(e, w.saveAs == null ? "transfer_ended" : "save_failed", "The file could not be copied.");
                w.refuse(why.code, why.getMessage());
            } finally {
                opened.run();
            }
        }, "secondphone-file-pick").start();
    }

    /** A protected app's files are behind its own provider. What it saved to a shared folder cannot be told apart. */
    private static boolean allowed(Context ctx, Uri uri) {
        ProviderInfo from = ctx.getPackageManager().resolveContentProvider(String.valueOf(uri.getAuthority()), 0);
        if (from == null || BridgeService.PACKAGE.equals(from.packageName)) return false;
        return !Prefs.sensitiveGuardEnabled(ctx) || !Prefs.sensitiveApps(ctx).covers(from.packageName);
    }

    private static void take(Context ctx, Window w, Uri uri, Set<String> row, Runnable opened) throws Exception {
        ContentResolver cr = ctx.getContentResolver();
        String name = displayName(cr, uri);
        if (!row.contains(name.trim())) throw BridgeException.notSent(NOT_BY_AI, NOT_BY_AI_WHY);
        File to = file(ctx, new JSONObject().put("file", w.id));
        MessageDigest sum = MessageDigest.getInstance("SHA-256");
        long size;
        try (InputStream in = cr.openInputStream(uri)) {
            opened.run();
            try (OutputStream out = new FileOutputStream(to)) {
                size = copy(ctx, in, out, sum, w.max, () -> !w.open() || PauseGate.stopped(ctx, w.pause));
            }
        } catch (Exception e) {
            to.delete();
            throw e;
        }
        StringBuilder hex = new StringBuilder();
        for (byte b : sum.digest()) hex.append(String.format(Locale.ROOT, "%02x", b));
        w.set(state("ready").put("name", name).put("size", size).put("sha256", hex.toString()));
        if (!"ready".equals(w.get().optString("state"))) to.delete();
    }

    private static void saveTo(Context ctx, Window w, Uri uri, Runnable opened) throws Exception {
        ContentResolver cr = ctx.getContentResolver();
        File from = file(ctx, new JSONObject().put("file", w.id));
        boolean kept = false;
        // The right to delete it again goes with the activity, so that waits for the end here.
        Stop stop = () -> !w.open() || PauseGate.stopped(ctx, w.pause);
        try {
            try (InputStream in = new FileInputStream(from); OutputStream out = cr.openOutputStream(uri, "w")) {
                copy(ctx, in, out, null, Long.MAX_VALUE, stop);
            }
            if (stop.now()) throw ended();
            kept = true; // only once the file is closed without a word of complaint
        } finally {
            if (!kept) {
                try {
                    DocumentsContract.deleteDocument(cr, uri);
                } catch (Exception ignored) {
                }
            }
        }
        String name = displayName(cr, uri);
        w.set(state("saved").put("name", name.isEmpty() ? w.saveAs : name));
    }
}
