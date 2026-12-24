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
import java.util.Locale;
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
    /** tsfunnel asks again every 30 seconds while bytes are on their way. */
    private static final long AWAKE_MS = 90_000L;
    private static final Pattern ID = Pattern.compile("f[0-9a-f]{16}");

    /** A window of the picker, for one file. Only the latest one counts. */
    static final class Window {
        final String id;
        /** null: choose a file to take. Otherwise the name to save the file under (Android 9). */
        final String saveAs;
        final String mime;
        final long max;
        final Long pause = PauseGate.number();
        private JSONObject state = state("picking");
        volatile FilePickActivity activity;
        /** Android's window has been asked for and is in front of ours. */
        volatile boolean shown;

        Window(String id, String saveAs, String mime, long max) {
            this.id = id;
            this.saveAs = saveAs;
            this.mime = mime;
            this.max = max;
        }

        synchronized void set(JSONObject now) {
            // What was refused or dropped stays so.
            if (open()) state = now;
        }

        synchronized boolean open() {
            String s = state.optString("state");
            return "picking".equals(s) || "copying".equals(s);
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

    /** What tsfunnel must know before it opens an address: room, the network, and whether a notice would show. */
    static JSONObject prepare(Context ctx) throws Exception {
        JSONObject out = new JSONObject();
        out.put("free", new StatFs(ctx.getFilesDir().getPath()).getAvailableBytes());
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
        v.put(MediaStore.MediaColumns.DISPLAY_NAME, name);
        v.put(MediaStore.MediaColumns.MIME_TYPE, mime);
        v.put(MediaStore.MediaColumns.RELATIVE_PATH, folder);
        // Nobody sees the file before all of it is there.
        v.put(MediaStore.MediaColumns.IS_PENDING, 1);
        Uri row = cr.insert(into, v);
        if (row == null) throw new IOException("no row");
        boolean kept = false;
        try {
            try (InputStream in = new FileInputStream(from); OutputStream out = cr.openOutputStream(row, "w")) {
                copy(ctx, in, out, null, Long.MAX_VALUE, () -> !from.exists() || PauseGate.stopped(ctx, pause));
            }
            ContentValues show = new ContentValues();
            show.put(MediaStore.MediaColumns.IS_PENDING, 0);
            cr.update(row, show, null, null);
            kept = true;
        } finally {
            if (!kept) cr.delete(row, null, null);
        }
        String saved = displayName(cr, row);
        return new JSONObject().put("saved", true).put("name", saved.isEmpty() ? name : saved).put("folder", folder);
    }

    private static String displayName(ContentResolver cr, Uri uri) {
        try (Cursor c = cr.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            String name = c != null && c.moveToFirst() ? c.getString(0) : null;
            return name == null ? "" : name;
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
        for (int n; (n = in.read(buf)) >= 0; ) {
            if (stop.now()) break;
            all += n;
            if (all > max) throw BridgeException.notSent("file_too_big", "The file is too big.");
            out.write(buf, 0, n);
            if (sum != null) sum.update(buf, 0, n);
        }
        out.flush();
        if (stop.now()) throw BridgeException.notSent("transfer_ended", "The transfer was ended.");
        return all;
    }

    // ---- the picker ----------------------------------------------------------------------

    /** Opens the picker, or on Android 9 the window that asks where to save. */
    static JSONObject openWindow(Context ctx, JSONObject p, boolean save, long until) throws Exception {
        file(ctx, p);
        Window w = new Window(p.getString("file"), save ? p.optString("name", "file") : null,
                save ? mime(p.optString("name", ""), p.optString("mime", "")) : "*/*", p.optLong("max", 0));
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

    /** The transfer is over: its window closes. This also comes while paused. */
    static JSONObject drop(Context ctx, JSONObject p) throws Exception {
        File left = file(ctx, p);
        Window w = window;
        if (w != null && w.id.equals(left.getName())) drop(w);
        return new JSONObject().put("ok", true);
    }

    private static void drop(Window w) {
        w.set(state("cancelled"));
        FilePickActivity a = w.activity;
        if (a != null) a.runOnUiThread(a::close);
    }

    static void cancelled(Window w) {
        w.set(state("cancelled"));
    }

    /**
     * Something was chosen. The owner's own choice stays on the phone: only an AI's tap, which the owner sees and the
     * log names, sends a file out. The picker is Android's and does not say who tapped, so it goes by time, like a
     * press on SecondPhone's own controls ({@link OwnerTap}).
     *
     * @param opened runs when the file is open and the activity, which holds the right to read it, may go
     */
    static void chosen(Context ctx, Window w, Uri uri, Runnable opened) {
        boolean byOwner = !RpcDispatcher.inputJustRan();
        if (w.saveAs == null && byOwner) {
            w.refuse("picked_by_owner", "The user chose this file by hand, so it was not taken.");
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
                if (w.saveAs == null) take(ctx, w, uri, opened);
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

    private static void take(Context ctx, Window w, Uri uri, Runnable opened) throws Exception {
        ContentResolver cr = ctx.getContentResolver();
        File to = file(ctx, new JSONObject().put("file", w.id));
        MessageDigest sum = MessageDigest.getInstance("SHA-256");
        String name = displayName(cr, uri);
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
        w.set(state("ready").put("name", name.isEmpty() ? "file" : name).put("size", size).put("sha256", hex.toString()));
        if (!"ready".equals(w.get().optString("state"))) to.delete();
    }

    private static void saveTo(Context ctx, Window w, Uri uri, Runnable opened) throws Exception {
        ContentResolver cr = ctx.getContentResolver();
        File from = file(ctx, new JSONObject().put("file", w.id));
        boolean kept = false;
        // The right to delete it again goes with the activity, so that waits for the end here.
        try (InputStream in = new FileInputStream(from); OutputStream out = cr.openOutputStream(uri, "w")) {
            copy(ctx, in, out, null, Long.MAX_VALUE, () -> !w.open() || PauseGate.stopped(ctx, w.pause));
            kept = true;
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
