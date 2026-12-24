package dev.sweetheart.secondphone;

import android.content.Context;
import android.os.SystemClock;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicBoolean;
import org.json.JSONArray;
import org.json.JSONObject;

/** The app's side of tsfunnel's loopback control API: connected clients, revoke, pause, pairing lock. */
final class ControlClient {
    private static final String LOCAL_CONTROL_BASE = "http://127.0.0.1:" + BridgeService.LOCAL_CONTROL_PORT;

    static final ExecutorService controlPool = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "droidpod-control");
        t.setDaemon(true);
        return t;
    });
    /** The pause goes its own way: a status answer that takes seconds must not hold it up. */
    private static final ExecutorService pausePool = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "droidpod-pause");
        t.setDaemon(true);
        return t;
    });
    private static final int PAUSE_TRIES = 3;
    /** Held while tsfunnel is told whether to pause, so an older answer never lands after a newer one. */
    private static final Object pauseOrder = new Object();
    private static final AtomicBoolean controlSyncQueued = new AtomicBoolean();
    /** Tracks the last delivery already described in BridgeState; reset on locale change. */
    private static volatile long webhookLastAt = -1;

    static void resetWebhookLocaleCache() {
        webhookLastAt = -1;
    }

    /** Refreshes {@link BridgeState#clientCount} in the background; at most one refresh waits at a time. */
    public static void pollControl(Context ctx) {
        Context app = ctx.getApplicationContext();
        if (!controlSyncQueued.compareAndSet(false, true)) return;
        controlPool.execute(() -> {
            controlSyncQueued.set(false);
            syncControl(app);
        });
    }

    /** Starts the thread that tells of a pause, so that the first press does not wait for it. */
    static void prepare() {
        pausePool.execute(() -> { });
    }

    /**
     * Tells tsfunnel of a pause or its end without asking first how it is. It hears of a pause even if the owner has
     * cancelled by now: what runs there ends with the press. It does not hear of an end that is over again.
     * {@link #syncControl} then puts right what has changed since.
     */
    static void tellPause(Context app, boolean paused) {
        pausePool.execute(() -> {
            for (int i = 0; i < PAUSE_TRIES; i++) {
                try {
                    synchronized (pauseOrder) {
                        if (!paused && Prefs.isPaused(app)) break;
                        control("POST", "/control/pause", new JSONObject().put("paused", paused));
                    }
                    break;
                } catch (Exception e) {
                    // Perhaps not running; it is told the setting when it starts.
                    if (i + 1 < PAUSE_TRIES) BridgeService.sleepMs(100);
                }
            }
            controlPool.execute(() -> syncControl(app));
        });
    }

    /** Reads tsfunnel's state and makes its pause flag match the preference. */
    static void syncControl(Context ctx) {
        try {
            JSONObject st = control("GET", "/control/status", null);
            synchronized (pauseOrder) {
                boolean want = Prefs.isPaused(ctx);
                if (st.optBoolean("paused", false) != want) {
                    control("POST", "/control/pause", new JSONObject().put("paused", want));
                }
            }
            boolean hub = Prefs.hubUpdatesEnabled(ctx);
            if (st.optBoolean("hub_updates", true) != hub) {
                control("POST", "/control/update", new JSONObject().put("action", "policy").put("hub_updates", hub));
            }
            boolean resume = Prefs.remoteResumeEnabled(ctx);
            if (st.optBoolean("remote_resume", resume) != resume) {
                control("POST", "/control/remote-resume", new JSONObject().put("allow", resume));
            }
            boolean byAi = Prefs.agentConnectionsEnabled(ctx);
            if (st.optBoolean("agent_connections", false) != byAi) {
                control("POST", "/control/agent-connections", new JSONObject().put("allow", byAi));
            }
            StringBuilder names = new StringBuilder();
            List<BridgeState.ConnectedClient> list = new ArrayList<>();
            JSONArray clients = st.optJSONArray("clients");
            for (int i = 0; clients != null && i < clients.length(); i++) {
                JSONObject item = clients.getJSONObject(i);
                String id = item.optString("client_id", "").trim();
                String name = DisplayText.name(item.optString("client_name", ""));
                long createdAt = item.optLong("created_at", 0L);
                if (name.isEmpty()) name = id;
                if (!id.isEmpty()) {
                    list.add(new BridgeState.ConnectedClient(id, name, createdAt,
                            DisplayText.name(item.optString("approved_by", ""))));
                }
                if (name.isEmpty()) continue;
                if (names.length() > 0) names.append(", ");
                names.append(name);
            }
            JSONObject pairing = st.optJSONObject("pairing");
            BridgeState.PhoneApproval phoneApproval = parsePhoneApproval(st.optJSONObject("phone_approval"));
            long lockedForMs = pairing == null ? 0L : pairing.optLong("locked_for_ms", 0L);
            List<BridgeState.SavedScript> scripts = new ArrayList<>();
            JSONArray saved = st.optJSONArray("scripts");
            for (int i = 0; saved != null && i < saved.length(); i++) {
                JSONObject item = saved.getJSONObject(i);
                String name = item.optString("name", "").trim();
                if (name.isEmpty()) continue;
                scripts.add(new BridgeState.SavedScript(name, item.optString("description", ""),
                        item.optString("created_by", ""), item.optBoolean("recipe", false),
                        item.optBoolean("enabled", false), item.optLong("run_count", 0L),
                        item.optLong("last_run_at", 0L), item.optString("code_hash", "")));
            }
            JSONObject hook = st.optJSONObject("webhook");
            JSONObject last = hook == null ? null : hook.optJSONObject("last");
            // Only notification deliveries are picked up here: a test reports
            // its own result, with more detail, in sendTestWebhook.
            String hookLine = null;
            boolean hookOk = false;
            if (last != null && "notification".equals(last.optString("event"))
                    && last.optLong("at") != webhookLastAt) {
                webhookLastAt = last.optLong("at");
                hookOk = last.optBoolean("ok", false);
                hookLine = Webhooks.describeDelivery(ctx, "notification", hookOk, last.optInt("status", 0),
                        last.optString("error", ""), webhookLastAt);
            }
            JSONObject activity = st.optJSONObject("activity");
            final String line = hookLine;
            final boolean ok = hookOk;
            // One answer, one change: a reader never sees the clients of this
            // answer with the scripts of the last one.
            BridgeState.update(bs -> {
                bs.connectedClients = Collections.unmodifiableList(list);
                bs.clientNames = names.toString();
                bs.clientCount = st.optInt("client_count", list.size());
                bs.hubPinCount = st.optInt("hub_pins", 0);
                bs.pairingFailures = pairing == null ? 0 : pairing.optInt("failures", 0);
                bs.phoneApproval = phoneApproval;
                bs.pairingLockedUntilElapsed = pairing != null && pairing.optBoolean("owner_reset_required")
                        ? Long.MAX_VALUE : lockedForMs > 0 ? SystemClock.elapsedRealtime() + lockedForMs : 0L;
                bs.scriptsKnown = true;
                bs.savedScripts = Collections.unmodifiableList(scripts);
                bs.activityLastAt = activity == null ? 0L : activity.optLong("last_at", 0L);
                bs.activityLastClient = activity == null ? "" : activity.optString("last_client", "");
                if (line != null) {
                    bs.webhookLastOk = ok;
                    bs.webhookLast = line;
                }
            });
        } catch (Exception e) {
            // tsfunnel is starting or restarting; the next poll asks again.
            BridgeState.update(bs -> {
                bs.clientCount = -1;
                bs.clientNames = "";
                bs.connectedClients = Collections.emptyList();
                bs.scriptsKnown = false;
                bs.savedScripts = Collections.emptyList();
            });
        }
        BridgeService.refreshPowerAndDataState(ctx);
        BridgeService.refreshAlertNotification(ctx);
    }

    /**
     * Revokes one client's registration, tokens, pending approvals and active
     * screen lease in tsfunnel. Blocking; call it off the main thread.
     *
     * @return true if the client was revoked, false if it was already gone
     */
    public static boolean revokeClient(Context ctx, String clientId) throws Exception {
        JSONObject res;
        try {
            res = controlCall("POST", "/control/revoke", new JSONObject().put("client_id", clientId), 4000);
        } finally {
            // Whatever the answer: tsfunnel also cuts a client off when it cannot write that down.
            Updater.cancelAgentUpdate(clientId);
        }
        int status = res.optInt("http_status", 0);
        if (status == 404) {
            dropCachedClient(clientId);
            return false;
        }
        if (notSaved(res)) {
            endControlOnScreen(ctx);
            throw new RevokeNotSavedException();
        }
        if (status != 200 || !res.optBoolean("ok", false)) {
            throw new IOException("revoke failed (" + status + "): " + res.optString("error", "unknown"));
        }
        dropCachedClient(clientId);
        endControlOnScreen(ctx);
        return true;
    }

    /**
     * tsfunnel ended the access but could not write that down, so a restart
     * may bring it back. It keeps the client on its list and tries again; the
     * app must not call it revoked before that.
     */
    static final class RevokeNotSavedException extends IOException {
        RevokeNotSavedException() {
            super("persist_failed");
        }
    }

    private static boolean notSaved(JSONObject res) {
        return res.optInt("http_status", 0) == 500 && "persist_failed".equals(res.optString("error"));
    }

    /** A client an AI revoked through phone_connections: tsfunnel is done with it, this ends what the app holds. */
    static void revokedByAgent(Context ctx, String clientId, boolean onScreen, boolean saved) {
        Updater.cancelAgentUpdate(clientId);
        if (saved) dropCachedClient(clientId);
        // Someone else's control goes on.
        if (onScreen) endControlOnScreen(ctx);
        pollControl(ctx);
    }

    private static void endControlOnScreen(Context ctx) {
        PhoneAccessibilityService.releaseScreenHold();
        PhoneAccessibilityService.hideOverlayNow();
        if (ctx != null) LegacyScreenCapture.release(ctx);
        PhoneAccessibilityService.clearScreenshotsNow();
    }

    private static void dropCachedClient(String clientId) {
        BridgeState.update(bs -> {
            List<BridgeState.ConnectedClient> next = new ArrayList<>(bs.connectedClients.size());
            StringBuilder names = new StringBuilder();
            for (BridgeState.ConnectedClient c : bs.connectedClients) {
                if (c.clientId.equals(clientId)) continue;
                next.add(c);
                if (!c.clientName.isEmpty()) {
                    if (names.length() > 0) names.append(", ");
                    names.append(c.clientName);
                }
            }
            bs.connectedClients = Collections.unmodifiableList(next);
            bs.clientNames = names.toString();
            bs.clientCount = next.size();
        });
    }

    /**
     * Tells tsfunnel the hub window switch; open starts its hour now. Runs on
     * the control thread; a failure is only logged, the next opening repeats it.
     */
    /** Tells tsfunnel the owner's Resume by an AI switch. A failure is only logged; {@link #syncControl} repeats it. */
    public static void setRemoteResume(boolean allow) {
        controlPool.execute(() -> {
            try {
                control("POST", "/control/remote-resume", new JSONObject().put("allow", allow));
            } catch (Exception e) {
                android.util.Log.w("ControlClient", "remote-resume: " + e.getMessage());
            }
        });
    }

    public static void setHubWindow(boolean limit, boolean open) {
        controlPool.execute(() -> {
            try {
                control("POST", "/control/hub-window", new JSONObject().put("limit", limit).put("open", open));
            } catch (Exception e) {
                if (open) HubWindow.forget();
                android.util.Log.w("ControlClient", "hub-window: " + e.getMessage());
            }
        });
    }

    /** The waiting consent in /control/status, or null when there is none or it is malformed. */
    static BridgeState.PhoneApproval parsePhoneApproval(JSONObject p) {
        if (p == null) return null;
        String ref = p.optString("ref", "").trim();
        JSONArray raw = p.optJSONArray("choices");
        List<String> choices = new ArrayList<>();
        for (int i = 0; raw != null && i < raw.length(); i++) {
            String c = raw.optString(i, "");
            if (c.matches("[1-9][0-9]")) choices.add(c);
        }
        String returnsTo = p.optString("returns_to", "");
        if (ref.isEmpty() || choices.size() != 3 || !DisplayText.isPlainAddress(returnsTo)) return null;
        return new BridgeState.PhoneApproval(ref, DisplayText.name(p.optString("client_name", "")),
                returnsTo, p.optString("scope", "").trim(), choices);
    }

    /**
     * Answers a waiting consent: pick is the number the owner tapped, or "" to decline.
     * Returns whether tsfunnel approved it. Blocking; call it off the main thread.
     */
    public static boolean decidePhoneApproval(String ref, String pick) throws Exception {
        JSONObject res = control("POST", "/control/phone-approval",
                new JSONObject().put("ref", ref).put("pick", pick));
        BridgeState.update(bs -> bs.phoneApproval = null);
        if (!res.optBoolean("ok", false)) {
            throw new IOException("phone-approval failed: " + res.optString("error", "unknown"));
        }
        return res.optBoolean("approved", false);
    }

    /**
     * Forwards one UsbApprovalProvider call to /control/usb-approval and returns
     * tsfunnel's answer, refusals included. Blocking; the provider runs on a
     * binder thread.
     */
    static JSONObject usbApproval(JSONObject body) throws Exception {
        return controlCall("POST", "/control/usb-approval", body, 4000);
    }

    /**
     * Lifts the pairing lockout and clears the wrong-code count in tsfunnel.
     * Blocking; call it off the main thread.
     */
    public static void unlockPairing() throws Exception {
        JSONObject res = control("POST", "/control/pairing_unlock", new JSONObject());
        if (!res.optBoolean("ok", false)) {
            throw new IOException("pairing_unlock failed: " + res.optString("error", "unknown"));
        }
        BridgeState.update(bs -> {
            bs.pairingLockedUntilElapsed = 0L;
            bs.pairingFailures = 0;
        });
    }

    /**
     * Revokes every client, token and pending approval in tsfunnel. Blocking;
     * call it off the main thread.
     *
     * @return how many connected clients lost access
     */
    public static int revokeAll(Context ctx) throws Exception {
        JSONObject res;
        try {
            res = controlCall("POST", "/control/revoke_all", new JSONObject(), 4000);
        } finally {
            Updater.cancelAgentUpdate(null);
        }
        if (notSaved(res)) {
            endControlOnScreen(ctx);
            throw new RevokeNotSavedException();
        }
        int status = res.optInt("http_status", 0);
        if (status != 200) throw new IOException("control /control/revoke_all answered " + status);
        if (!res.optBoolean("ok", false)) {
            throw new IOException("revoke_all failed: " + res.optString("error", "unknown"));
        }
        BridgeState.update(bs -> {
            bs.clientCount = 0;
            bs.clientNames = "";
            bs.connectedClients = Collections.emptyList();
        });
        endControlOnScreen(ctx);
        return res.optInt("revoked_clients", 0);
    }

    /**
     * The script was replaced (or deleted) since the phone read it: the change
     * was not made, and the owner must look at the new code first.
     */
    static final class ScriptChangedException extends IOException {
        ScriptChangedException() {
            super("script_changed");
        }
    }

    /**
     * Switches a saved script or built-in recipe on or off. codeHash is the hash of the code the owner was shown:
     * tsfunnel changes nothing when the script holds other code now
     * ({@link ScriptChangedException}). Blocking; call it off the main thread.
     */
    public static void updateScript(String name, String codeHash, boolean enabled) throws Exception {
        JSONObject body = new JSONObject().put("name", name).put("code_hash", codeHash == null ? "" : codeHash)
                .put("enabled", enabled);
        JSONObject res = controlCall("POST", "/control/script-update", body, 4000);
        int status = res.optInt("http_status", 0);
        if (status == 409) throw new ScriptChangedException();
        if (status != 200) throw new IOException("script-update answered " + status);
        JSONObject s = res.optJSONObject("script");
        if (s == null) return;
        boolean en = s.optBoolean("enabled", false);
        String hash = s.optString("code_hash", codeHash);
        BridgeState.update(bs -> {
            List<BridgeState.SavedScript> next = new ArrayList<>(bs.savedScripts.size());
            for (BridgeState.SavedScript c : bs.savedScripts) {
                next.add(c.name.equals(name)
                        ? new BridgeState.SavedScript(c.name, c.description, c.createdBy, c.recipe, en, c.runCount,
                                c.lastRunAt, hash)
                        : c);
            }
            bs.savedScripts = Collections.unmodifiableList(next);
        });
    }

    /**
     * Deletes a saved script, if it still holds the code with hash codeHash
     * ({@link ScriptChangedException} otherwise). Blocking; call it off the
     * main thread.
     */
    public static void deleteScript(String name, String codeHash) throws Exception {
        JSONObject body = new JSONObject().put("name", name).put("code_hash", codeHash == null ? "" : codeHash);
        JSONObject res = controlCall("POST", "/control/script-delete", body, 4000);
        int status = res.optInt("http_status", 0);
        if (status == 409) throw new ScriptChangedException();
        if (status != 200 && status != 404) throw new IOException("script-delete answered " + status);
        BridgeState.update(bs -> {
            List<BridgeState.SavedScript> next = new ArrayList<>(bs.savedScripts.size());
            for (BridgeState.SavedScript c : bs.savedScripts) if (!c.name.equals(name)) next.add(c);
            bs.savedScripts = Collections.unmodifiableList(next);
        });
    }

    /** A saved script's code and the hash of that code. */
    static final class ScriptCode {
        final String code;
        final String hash;

        ScriptCode(String code, String hash) {
            this.code = code;
            this.hash = hash;
        }
    }

    /**
     * A saved script's code, for the owner to read on the phone, with its
     * hash: an approval given after reading it is bound to that code.
     * Blocking; call it off the main thread.
     */
    public static ScriptCode scriptCode(String name) throws Exception {
        JSONObject res = control("POST", "/control/script-get", new JSONObject().put("name", name));
        JSONObject s = res.optJSONObject("script");
        if (s == null) return new ScriptCode("", "");
        String hash = res.optString("code_hash", "");
        if (hash.isEmpty()) hash = s.optString("code_hash", "");
        return new ScriptCode(s.optString("code", ""), hash);
    }

    /** The activity log, latest first. Blocking; call it off the main thread. */
    public static List<ActivityLog.Entry> activity() throws Exception {
        return ActivityLog.parse(control("GET", "/control/activity", null));
    }

    /** Deletes the activity log. Blocking; call it off the main thread. */
    public static void clearActivity() throws Exception {
        control("POST", "/control/activity-clear", new JSONObject());
        BridgeState.update(bs -> {
            bs.activityLastAt = 0L;
            bs.activityLastClient = "";
        });
    }

    /** A control call that must answer 200. */
    /**
     * Asks tsfunnel to stop taking screen work for an update, in the same lock
     * that hands out the screen: true when it did, false when a client holds
     * the screen, a script runs or an approval waits. exceptClient's own hold
     * does not count (it asked for the update); ignoreReads lets a client that
     * only watches the screen be cut off (after 72 hours of waiting).
     */
    static boolean beginUpdate(String exceptClient, boolean ignoreReads) {
        try {
            JSONObject res = controlCall("POST", "/control/update", new JSONObject().put("action", "begin")
                    .put("except_client", exceptClient == null ? "" : exceptClient)
                    .put("ignore_reads", ignoreReads), 4000);
            return res.optInt("http_status") == 200 && res.optBoolean("ok", false);
        } catch (Exception e) {
            // No tsfunnel listening: no client can be in the middle of anything.
            for (Throwable t = e; t != null; t = t.getCause()) {
                if (t instanceof java.net.ConnectException) return true;
            }
            return false;
        }
    }

    /** Takes screen work again after an update that did not replace the app. */
    static void endUpdate() {
        controlPool.execute(() -> {
            try {
                controlCall("POST", "/control/update", new JSONObject().put("action", "end"), 4000);
            } catch (Exception ignored) {
                // tsfunnel ends the stop by itself after 15 minutes.
            }
        });
    }

    private static JSONObject control(String method, String path, JSONObject body) throws Exception {
        JSONObject res = controlCall(method, path, body, 4000);
        int status = res.optInt("http_status", 0);
        if (status != 200) throw new IOException("control " + path + " answered " + status);
        return res;
    }

    /**
     * Calls tsfunnel's control API over the sealed local link and returns its
     * JSON answer, with the status as http_status. Nothing is sent unless the
     * process on the control port proves it holds this launch's secret.
     */
    static JSONObject controlCall(String method, String path, JSONObject body, int readTimeoutMs)
            throws Exception {
        byte[] payload = body == null ? new byte[0] : body.toString().getBytes(StandardCharsets.UTF_8);
        LocalLink.Answer answer = BridgeService.localLink.call(LOCAL_CONTROL_BASE, method, path, payload, 1500, readTimeoutMs);
        String text = new String(answer.body, StandardCharsets.UTF_8);
        JSONObject res = text.trim().isEmpty() ? new JSONObject() : new JSONObject(text);
        return res.put("http_status", answer.status);
    }

    private ControlClient() {
    }
}
