package dev.sweetheart.secondphone;

import android.Manifest;
import android.app.NotificationManager;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.Build;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.locks.ReentrantLock;
import org.json.JSONArray;
import org.json.JSONObject;

/** Runs the actions tsfunnel asks for over the local RPC link, one input at a time. */
final class RpcDispatcher {
    private static final String TAG = "SecondPhone";
    private final Context ctx;

    RpcDispatcher(Context ctx) {
        this.ctx = ctx;
    }

    /** Where the RPC handler puts the calling client's id among an action's parameters. */
    static final String PARAM_CALLER_ID = "_caller_id";
    /** Which turn at the screen the caller has (the lease of tsfunnel); 0 when it has none. */
    static final String PARAM_SCREEN_TURN = "_screen_turn";
    private static final Set<String> MUTATING = new HashSet<>(Arrays.asList(
            "click", "type", "clipboard", "scroll", "drag", "pinch", "key", "global_action", "open_app", "open_url",
            "intent", "reply_notification", "read_list", "update", "resume", "restore_access", "file_pick", "file_save_as"));
    private static final Set<String> OVERLAY_ACTIONS = new HashSet<>(Arrays.asList(
            "get_tree", "screenshot", "wait", "wait_still", "click", "type", "clipboard", "scroll", "drag", "pinch", "key", "global_action",
            "open_app", "open_url", "intent", "read_list", "update", "file_pick", "file_save_as"));

    /** Actions that capture or touch whatever is on screen right now. */
    private static final Set<String> SCREEN_INPUTS = new HashSet<>(Arrays.asList(
            "screenshot", "wait_still", "click", "type", "clipboard", "scroll", "drag", "pinch", "key", "read_list"));
    // The condition can clear before the input returns; the original refusal still ends the hold.
    private static final Set<String> HOLD_CANCELLATIONS = new HashSet<>(Arrays.asList(
            "paused", "screen_off", "device_locked", "blocked_app", "protected_ui", "blocked_notification"));
    private static final Set<String> CLIPBOARD_KEYS = new HashSet<>(Arrays.asList("action", "text"));
    private static final Set<String> NO_KEYS = java.util.Collections.emptySet();
    private static final Set<String> LIST_APPS_KEYS = new HashSet<>(Arrays.asList("query"));
    private static final Set<String> OPEN_APP_KEYS = new HashSet<>(Arrays.asList(
            "app", "timeout_ms", "return_tree", "settle"));
    private static final Set<String> OPEN_URL_KEYS = new HashSet<>(Arrays.asList(
            "url", "wait_package", "timeout_ms", "return_tree", "settle"));
    private static final Set<String> RELEASE_KEYS = java.util.Collections.emptySet();
    /**
     * How long open_app and open_url wait for an app to come up. A cold start
     * or a link that passes through a browser takes more than 5 s on a slow
     * phone. The wait ends as soon as the app is there.
     */
    private static final long OPEN_WAIT_MS = 8000;
    private static final long OPEN_WAIT_MAX_MS = 10000;
    private static final Set<String> NOTIFICATIONS_KEYS = new HashSet<>(Arrays.asList(
            "package_filter", "limit", "only_replyable"));
    private static final int JOURNAL_SIZE = 5;

    /**
     * One input at a time. A second caller is turned away at once instead of
     * queueing, because two agents driving the same screen would each act on a
     * tree the other has already changed.
     */
    private static final ReentrantLock inputLock = new ReentrantLock();
    private static volatile String busyWith = "";
    /** When an input that may have reached the screen last ended, as an uptime; 0 for never. */
    private static volatile long lastInputEnd = 0L;
    static final long INPUT_SETTLE_MS = 1000L;
    /** The client whose call last used the screen; the display hold and the indicator are that one's. */
    private static volatile String screenCaller = "";

    private static final class JournalEntry {
        String tool;
        long ts;
        String outcome = "in_flight";
        String summary;
        String errorCode;
        long tookMs = -1;
    }

    /** The last few inputs, so a client that got "unknown" can see what really happened. */
    private static final ArrayDeque<JournalEntry> journal = new ArrayDeque<>();

    /**
     * Runs one RPC and always answers with a result object: failures are
     * structured (outcome / error_code) rather than thrown, so the MCP client
     * can tell "nothing happened" from "something may have happened".
     */
    JSONObject dispatch(String action, JSONObject p, long deadline, String callerName, long leaseTtlMs) {
        PauseGate.enter(ctx);
        try {
            return run(action, p, deadline, callerName, leaseTtlMs);
        } finally {
            PauseGate.leave();
        }
    }

    private JSONObject run(String action, JSONObject p, long deadline, String callerName, long leaseTtlMs) {
        boolean mutating = MUTATING.contains(action);
        boolean showOverlay = OVERLAY_ACTIONS.contains(action);
        String callerId = p.optString(PARAM_CALLER_ID, "");
        long turn = p.optLong(PARAM_SCREEN_TURN, 0L);
        if (!action.startsWith("file_")) p.remove(PARAM_SCREEN_TURN);
        PhoneAccessibilityService ax = showOverlay ? PhoneAccessibilityService.instance : null;
        // A read can carry the previous control's full TTL. Never renew from the read path.
        ControlScreenHold hold = ax == null || !mutating || leaseTtlMs <= 0
                || ("global_action".equals(action) && "wake".equalsIgnoreCase(p.optString("action")))
                ? null : ax.screenHold;
        // Capture before checking pause so a quick pause/resume also invalidates this request.
        long ticket = hold == null ? 0 : hold.generation();
        // tsfunnel tells what an AI did through phone_connections. Not an MCP tool, and it
        // reads nothing, so a Pause that came right after does not hide it from the owner.
        if ("connection_notice".equals(action)) {
            try {
                return connectionNotice(p, callerName(callerName, callerId));
            } catch (Exception e) {
                Log.w(TAG, "connection notice: " + e.getClass().getSimpleName());
                return BridgeException.failed("internal_error", "The notice was not shown.").toJson(false);
            }
        }
        // tsfunnel hands over what an AI changed through phone_settings. Not an MCP tool either.
        if ("apply_setting".equals(action)) {
            try {
                return applySetting(p, callerName(callerName, callerId));
            } catch (Exception e) {
                Log.w(TAG, "apply setting: " + e.getClass().getSimpleName());
                return BridgeException.failed("internal_error", "The setting was not changed.").toJson(false);
            }
        }
        // tsfunnel ended a file transfer, which a Pause does too: its window closes.
        if ("file_drop".equals(action)) {
            try {
                return FileTransfer.drop(ctx, p);
            } catch (Exception e) {
                return BridgeException.failed("internal_error", "The window was not closed.").toJson(false);
            }
        }
        // Go answers paused status without reading the phone. Keep that data
        // sealed even when this preference changes before Go sees the pause.
        if (Prefs.isPaused(ctx) && !"pairing_code".equals(action) && !"resume".equals(action)) {
            PhoneAccessibilityService.clearScreenshotsNow();
            return BridgeException.guarded("paused", "SecondPhone is paused on the phone.").toJson(true);
        }
        if (showOverlay) FileTransfer.screenUsed(callerId, turn);
        if (!mutating) {
            if (showOverlay) screenCaller = callerId;
            boolean overlayStarted = startOverlay(ax, callerName, callerId, action);
            JSONObject result;
            try {
                result = dispatchInner(action, p, deadline);
            } catch (BridgeException e) {
                result = failure(e, p, false);
            } catch (Throwable t) {
                Log.e(TAG, "RPC " + action + " failed", t);
                result = BridgeException.failed("internal_error", String.valueOf(t)).toJson(false);
            }
            if (overlayStarted) finishOverlay(ax, result, leaseTtlMs);
            return result;
        }

        if (!inputLock.tryLock()) {
            return BridgeException.notSent("busy",
                    "Another input (phone_" + busyWith + ") is still running on the phone.").toJson(true);
        }
        if (Updater.installing()) {
            inputLock.unlock();
            return BridgeException.notSent(UpdateRules.RUNNING,
                    "SecondPhone is installing an update and is about to restart.").toJson(true);
        }
        JournalEntry entry = journalBegin(action, p);
        AiInputs.Input input = AiInputs.begin(Prefs.ownScreenOpen(ctx));
        JSONObject result = null;
        boolean overlayStarted = false;
        boolean provisional = false;
        try {
            busyWith = action;
            if (showOverlay) screenCaller = callerId;
            // Node ids from before this input are no longer added to by a find.
            PhoneAccessibilityService service = PhoneAccessibilityService.instance;
            if (service != null) service.noteInput();
            overlayStarted = startOverlay(ax, callerName, callerId, action);
            if (hold != null && overlayStarted) provisional = hold.begin(ticket, leaseTtlMs);
            try {
                if ("resume".equals(action)) {
                    PhoneAccessibilityService.rejectUnknownKeys(p, NO_KEYS, true, "phone_resume", null);
                    if (callerId.isEmpty()) throw BridgeException.notSent("insufficient_scope", "Missing caller.");
                    BridgeService.resumeByAi(ctx, callerName(callerName, callerId));
                    result = new JSONObject().put("ok", true).put("paused", false).put("outcome", BridgeException.SENT);
                } else {
                    result = dispatchInner(action, p, deadline);
                }
            } catch (BridgeException e) {
                result = failure(e, p, true);
            } catch (Throwable t) {
                // An unexpected failure mid-action says nothing about delivery.
                Log.e(TAG, "RPC " + action + " failed", t);
                result = BridgeException.unknown("internal_error", String.valueOf(t)).toJson(true);
            }
        } finally {
            if (hold != null && overlayStarted) {
                if (result != null && BridgeException.SENT.equals(result.optString("outcome"))) {
                    hold.sent(ticket, leaseTtlMs);
                } else if (provisional || result == null || HOLD_CANCELLATIONS.contains(result.optString("error_code"))) {
                    hold.cancel();
                } else {
                    // Keep only the previous timeout, and only while the display is still eligible.
                    hold.checkWindow(null);
                }
            }
            boolean maybeSent = result == null || !BridgeException.NOT_SENT.equals(result.optString("outcome"));
            if (maybeSent) lastInputEnd = SystemClock.uptimeMillis();
            AiInputs.end(input, maybeSent);
            FileTransfer.inputEnded(maybeSent);
            busyWith = "";
            inputLock.unlock();
        }
        if (overlayStarted) finishOverlay(ax, result, leaseTtlMs);
        journalEnd(entry, result);
        return result;
    }

    /**
     * Shows the control indicator for an action, unless a protected app is on
     * screen. In that case an indicator still up from an earlier action comes
     * down at once rather than lingering over the protected app until its
     * lease runs out.
     */
    private static boolean startOverlay(PhoneAccessibilityService ax, String callerName, String callerId, String action) {
        if (ax == null) return false;
        if (LegacyScreenCapture.consentPending() || ax.sensitiveOnScreen() != null) {
            ax.screenHold.cancel();
            ax.hideOverlay();
            return false;
        }
        ax.overlayActionStart(callerName(callerName, callerId), action);
        return true;
    }

    private static String callerName(String callerName, String callerId) {
        // The trusted local RPC envelope supplies the caller. Never infer an
        // owner from the first paired client or from a tool argument.
        String name = callerName == null ? "" : callerName.trim();
        if (name.isEmpty() || name.equals(callerId)) {
            name = "";
            for (BridgeState.ConnectedClient client : BridgeState.get().connectedClients) {
                if (client.clientId.equals(callerId) && !callerId.equals(client.clientName)) {
                    name = client.clientName;
                    break;
                }
            }
        }
        return name;
    }

    private void finishOverlay(PhoneAccessibilityService ax, JSONObject result, long leaseTtlMs) {
        String code = result != null ? result.optString("error_code", "") : "";
        if ("blocked_app".equals(code) || "paused".equals(code) || "protected_ui".equals(code)
                || LegacyScreenCapture.consentPending() || ax.sensitiveOnScreen() != null) {
            ax.screenHold.cancel();
            ax.hideOverlay();
            return;
        }
        ax.overlayActionEnd(leaseTtlMs);
    }

    private JSONObject failure(BridgeException e, JSONObject p, boolean mutating) {
        JSONObject out = e.toJson(mutating);
        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        if (!p.optBoolean("return_tree", true)) {
            out.remove("screen");
        } else if (e.attachScreen && ax != null && !out.has("screen")) {
            try {
                out.put("screen", ax.captureAfterFailure(p));
            } catch (Exception ignored) {
            }
        }
        return out;
    }

    /** Whether a touch now could still be an AI's: an input runs, or one that was sent only just ended. */
    static boolean inputJustRan() {
        long end = lastInputEnd;
        return inputLock.isLocked() || (end > 0L && SystemClock.uptimeMillis() - end < INPUT_SETTLE_MS);
    }

    /**
     * Runs r while no input does. The updater marks the start of an install
     * this way: the input before it can finish and report what it did, and
     * the ones after it are turned away.
     */
    static void betweenInputs(Runnable r) {
        inputLock.lock();
        try {
            r.run();
        } finally {
            inputLock.unlock();
        }
    }

    private static JournalEntry journalBegin(String action, JSONObject p) {
        JournalEntry e = new JournalEntry();
        e.tool = "phone_" + action;
        e.ts = System.currentTimeMillis();
        e.summary = summarize(action, p);
        synchronized (journal) {
            journal.addLast(e);
            while (journal.size() > JOURNAL_SIZE) journal.removeFirst();
        }
        return e;
    }

    private static void journalEnd(JournalEntry e, JSONObject result) {
        synchronized (journal) {
            e.outcome = result.optString("outcome", BridgeException.UNKNOWN);
            e.errorCode = result.has("error_code") ? result.optString("error_code") : null;
            e.tookMs = System.currentTimeMillis() - e.ts;
            String pkg = result.optString("package", "");
            if (!pkg.isEmpty() && !e.summary.contains(pkg)) e.summary += " -> " + pkg;
        }
    }

    private static JSONArray journalJson() throws Exception {
        JSONArray arr = new JSONArray();
        synchronized (journal) {
            for (JournalEntry e : journal) {
                JSONObject o = new JSONObject();
                o.put("tool", e.tool);
                o.put("ts", e.ts);
                o.put("outcome", e.outcome);
                o.put("summary", e.summary);
                if (e.errorCode != null) o.put("error_code", e.errorCode);
                if (e.tookMs >= 0) o.put("took_ms", e.tookMs);
                arr.put(o);
            }
        }
        return arr;
    }

    private static String shorten(String s) {
        return s.length() > 40 ? s.substring(0, 40) + "…" : s;
    }

    /** What the input was, without its payload: typed text and reply bodies stay out of the journal. */
    private static String summarize(String action, JSONObject p) {
        switch (action) {
            case "clipboard":
                if ("read".equals(p.opt("action"))) return "clipboard read";
                if ("write".equals(p.opt("action"))) return "clipboard write";
                return "clipboard";
            case "click": {
                String how;
                if (p.has("node_id")) how = "node_id=" + p.optInt("node_id");
                else if (p.has("text")) how = "text=\"" + shorten(p.optString("text")) + "\"";
                else if (p.has("res_id")) how = "res_id=" + p.optString("res_id");
                else if (p.has("desc")) how = "desc=\"" + shorten(p.optString("desc")) + "\"";
                else if (p.has("text_regex")) how = "text_regex";
                else if (p.has("class")) how = "class=" + shorten(p.optString("class"));
                else how = "(" + p.optInt("x") + "," + p.optInt("y") + ")"
                        + ("screenshot".equals(p.optString("coord_space")) ? " screenshot px" : " screen px");
                if (p.has("text") && p.has("res_id")) how += " res_id=" + p.optString("res_id");
                if (p.has("within")) how += " within";
                if (p.has("index")) how += " index=" + p.optInt("index");
                return (p.optBoolean("double_click") ? "double-click "
                        : p.optBoolean("long_click") ? "long-click " : "click ") + how;
            }
            case "drag": {
                String from = p.has("from_node_id") ? "node_id=" + p.optInt("from_node_id")
                        : p.has("from") ? "from"
                        : "(" + p.optInt("x1") + "," + p.optInt("y1") + ")";
                String to = p.has("to_node_id") ? "node_id=" + p.optInt("to_node_id")
                        : p.has("to") ? "to"
                        : "(" + p.optInt("x2") + "," + p.optInt("y2") + ")";
                return "drag " + from + "->" + to
                        + ("screenshot".equals(p.optString("coord_space")) ? " screenshot px" : "");
            }
            case "pinch": {
                double sc = p.optDouble("scale", Double.NaN);
                String s = Double.isNaN(sc) ? "pinch" : "pinch scale=" + sc;
                if (p.has("node_id")) s += " node_id=" + p.optInt("node_id");
                else if (p.has("center_x")) s += " (" + p.optInt("center_x") + "," + p.optInt("center_y") + ")";
                return s;
            }
            case "key": {
                int rep = p.optInt("repeat", 1);
                return "key " + p.optString("key") + (rep > 1 ? " x" + rep : "");
            }
            case "type": {
                String s = p.has("text") && !p.isNull("text")
                        ? (p.optBoolean("append") ? "append " : "set ") + p.optString("text").length() + " chars"
                        : "no text";
                if (p.has("node_id")) s += " node_id=" + p.optInt("node_id");
                else if (p.has("target")) s += " target";
                if (p.optBoolean("submit")) s += " +submit";
                return s;
            }
            case "scroll":
                if (p.has("x1")) {
                    return "swipe (" + p.optInt("x1") + "," + p.optInt("y1") + ")->("
                            + p.optInt("x2") + "," + p.optInt("y2") + ")"
                            + ("screenshot".equals(p.optString("coord_space")) ? " screenshot px" : " screen px");
                }
                return p.optString("direction", "down")
                        + (p.has("until_text") ? " until \"" + shorten(p.optString("until_text")) + "\"" : "");
            case "read_list":
                return p.optString("direction", "down")
                        + " max_scrolls=" + p.optInt("max_scrolls", 10)
                        + (p.has("item_res_id") ? " item_res_id=" + shorten(p.optString("item_res_id")) : "");
            case "global_action":
                return p.optString("action");
            case "open_app":
                return p.optString("app");
            case "open_url": {
                Uri u = Uri.parse(p.optString("url"));
                return String.valueOf(u.getScheme()) + "://" + (u.getHost() == null ? "" : u.getHost());
            }
            case "intent":
                // Which app and action only; never the text, subject or URL.
                return p.optString("action").replace("android.intent.action.", "") + " " + p.optString("package");
            case "reply_notification":
                return p.optString("message").length() + " chars"
                        + (p.has("operation_id") ? " op=" + shorten(p.optString("operation_id")) : "");
            default:
                return action;
        }
    }

    /** The name of the AI that did it comes with the envelope, like every caller's. */
    private static final long RELAY_RESTART_DELAY_MS = 3000L;

    private JSONObject connectionNotice(JSONObject p, String caller) throws Exception {
        String kind = p.optString("kind", "");
        String clientId = p.optString("client_id", "");
        String name = DisplayText.name(p.optString("client_name", ""));
        if (name.isEmpty()) name = clientId;
        String by = AgentOverlay.sanitizeOwner(ctx, caller);
        // Names nobody checked: each on a line of its own, never in the title.
        List<String> lines = new ArrayList<>();
        boolean phone = "phone_added".equals(kind) || "phone_removed".equals(kind);
        boolean hub = "hub_joined".equals(kind) || "hub_left".equals(kind);
        lines.add(ctx.getString(phone ? R.string.connection_line_phone : hub ? R.string.connection_line_hub
                : R.string.connection_line_client, name));
        int title;
        switch (kind) {
            case "approved":
                title = R.string.connection_approved_title;
                lines.add(ctx.getString(R.string.connection_line_by, by));
                // One window lets one AI in: the owner's code goes with it.
                Prefs.closePairing(ctx);
                ControlClient.pollControl(ctx);
                break;
            case "phone_added":
            case "phone_removed":
                title = "phone_added".equals(kind) ? R.string.hub_phone_added_title : R.string.hub_phone_removed_title;
                lines.add(ctx.getString(R.string.connection_line_by, by));
                break;
            case "hub_joined":
                title = R.string.hub_joined_title;
                lines.add(ctx.getString(R.string.connection_line_by, by));
                ControlClient.pollControl(ctx);
                break;
            case "hub_left":
                title = R.string.hub_left_title;
                ControlClient.pollControl(ctx);
                break;
            case "ended_with":
                title = R.string.connection_ended_title;
                lines.add(ctx.getString(R.string.connection_line_approver, by));
                ControlClient.revokedByAgent(ctx, clientId, !clientId.isEmpty() && screenCaller.equals(clientId), true);
                break;
            case "revoked":
            case "revoke_not_saved":
                boolean saved = "revoked".equals(kind);
                title = R.string.connection_revoked_title;
                lines.add(ctx.getString(R.string.connection_line_by, by));
                if (!saved) lines.add(ctx.getString(R.string.connection_line_not_saved));
                ControlClient.revokedByAgent(ctx, clientId, !clientId.isEmpty() && screenCaller.equals(clientId), saved);
                break;
            default:
                throw BridgeException.failed("invalid_args", "Unknown connection notice.");
        }
        BridgeService.noticeConnection(ctx, ctx.getString(title), lines, kind + ":" + clientId + ":" + System.currentTimeMillis());
        return new JSONObject().put("ok", true);
    }

    /**
     * A script switch is already changed in tsfunnel and only shown here. The update mode, the relay and the
     * switches are the app's: a Pause that came meanwhile stops those. One notice for each change.
     */
    private JSONObject applySetting(JSONObject p, String caller) throws Exception {
        String value = p.optString("value", "");
        String by = AgentOverlay.sanitizeOwner(ctx, caller);
        String notice;
        switch (p.optString("setting", "")) {
            case "script":
                notice = ctx.getString("on".equals(value) ? R.string.setting_script_on_by : R.string.setting_script_off_by,
                        by, DisplayText.name(p.optString("name", "")));
                ControlClient.pollControl(ctx);
                break;
            case "updates":
                if (Prefs.isPaused(ctx)) return new JSONObject().put("ok", false).put("error_code", "paused");
                if (!UpdateRules.mode(value).equals(value)) return new JSONObject().put("ok", false);
                if (value.equals(Prefs.updateMode(ctx))) return new JSONObject().put("ok", true).put("changed", false);
                // The owner keeps updates from AIs: then an AI does not turn them on by this way either.
                if (!Prefs.agentUpdatesEnabled(ctx) && UpdateRules.looser(Prefs.updateMode(ctx), value)) {
                    return new JSONObject().put("ok", false).put("error_code", "owner_only");
                }
                if (!Prefs.setUpdateMode(ctx, value)) return new JSONObject().put("ok", false);
                if (!UpdateRules.MODE_OFF.equals(value)) Updater.checkNow(ctx);
                notice = ctx.getString(R.string.setting_updates_by, by, ctx.getString(updateModeLabel(value)));
                break;
            case "relay":
                if (Prefs.isPaused(ctx)) return new JSONObject().put("ok", false).put("error_code", "paused");
                // tsfunnel checks this too: an AI only goes where the owner has been.
                if (!Prefs.relayKnown(ctx, RelayAddress.normalize(value))) return new JSONObject().put("ok", false);
                // The answer still has to get out over the connection that ends.
                if (!BridgeService.setRelayAddress(ctx, value, RELAY_RESTART_DELAY_MS)) return new JSONObject().put("ok", false);
                notice = ctx.getString(R.string.setting_relay_by, by);
                break;
            case "switch":
                if (Prefs.isPaused(ctx)) return new JSONObject().put("ok", false).put("error_code", "paused");
                String key = p.optString("name", "");
                boolean on = "on".equals(value);
                if (!on && !"off".equals(value) || !AgentSwitches.allowed(key, on)) return new JSONObject().put("ok", false);
                if (AgentSwitches.isOn(ctx, key) == on) return new JSONObject().put("ok", true).put("changed", false);
                if (!AgentSwitches.set(ctx, key, on)) return new JSONObject().put("ok", false);
                notice = ctx.getString(on ? R.string.setting_switch_on_by : R.string.setting_switch_off_by, by,
                        ctx.getString(AgentSwitches.label(key)));
                break;
            default:
                return new JSONObject().put("ok", false);
        }
        BridgeService.noticeConnection(ctx, notice);
        return new JSONObject().put("ok", true).put("changed", true);
    }

    static int updateModeLabel(String mode) {
        return UpdateRules.MODE_AUTO.equals(mode) ? R.string.setting_updates_auto
                : UpdateRules.MODE_NOTIFY.equals(mode) ? R.string.setting_updates_notify : R.string.update_mode_off;
    }

    private JSONObject dispatchInner(String action, JSONObject p, long deadline) throws Exception {
        // Only tsfunnel's consent handler asks for this; it is not an MCP tool.
        if ("pairing_code".equals(action)) {
            return new JSONObject().put("code", Prefs.getPairingCode(ctx));
        }

        // What phone_settings get shows.
        if ("read_settings".equals(action)) {
            return new JSONObject().put("updates", Prefs.updateMode(ctx)).put("switches", AgentSwitches.read(ctx));
        }

        // The steps of phone_file; tsfunnel holds the address and the bytes (FileTransfer).
        switch (action) {
            case "file_prepare":
                return FileTransfer.prepare(ctx);
            case "file_awake":
                return FileTransfer.awake(ctx);
            case "file_save":
                return FileTransfer.save(ctx, p);
            case "file_picked":
                return FileTransfer.picked(ctx, p);
            case "file_notice":
                return new JSONObject().put("ok", BridgeService.noticeFile(ctx, p.optString("name", ""),
                        AgentOverlay.sanitizeOwner(ctx, callerName(p.optString("by", ""), p.optString(PARAM_CALLER_ID, "")))));
            default:
                break;
        }

        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;

        if ("status".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, NO_KEYS, false, "phone_status", null);
            PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
            BridgeService.refreshPowerAndDataState(ctx);
            boolean accessibilityEnabled = ax != null;
            boolean notifListenerEnabled = NotificationBridgeService.instance != null;
            boolean notifListenerGranted = NotificationBridgeService.isGranted(ctx);
            boolean batteryOptIgnored = pm != null && pm.isIgnoringBatteryOptimizations(ctx.getPackageName());
            boolean postNotifsGranted = postNotificationsGranted();

            BridgeState st = BridgeState.get();
            JSONObject out = new JSONObject();
            out.put("standalone_on_phone", true);
            out.put("relay_ready", st.funnelReady);
            out.put("relay_online", st.tsOnline);
            out.put("network_mode", "relay");
            out.put("mcp_url", st.mcpUrl);
            out.put("accessibility_enabled", accessibilityEnabled);
            // What phone_restore_access could do, before it is needed.
            out.put("restore_access_allowed", AccessRestore.permitted(ctx));
            if (!accessibilityEnabled) {
                String offBy = AccessRestore.offBy(ctx);
                out.put("accessibility_off_by", offBy.isEmpty() ? "not_connected" : offBy);
            }
            out.put("notification_listener_enabled", notifListenerEnabled);
            // Only in the granted-but-not-connected state, so the normal
            // response is unchanged; enabled keeps meaning "tools work".
            if (notifListenerGranted && !notifListenerEnabled) {
                out.put("notification_listener_granted", true);
            }
            out.put("battery_optimization_ignored", batteryOptIgnored);
            out.put("background_restricted", BackgroundLimits.restricted(ctx));
            String unused = BackgroundLimits.pauseIfUnused(ctx, accessibilityEnabled || notifListenerGranted);
            if (!unused.isEmpty()) out.put("pause_if_unused", unused);
            out.put("power_save_mode", st.powerSaveMode);
            out.put("background_data_restricted", st.backgroundDataRestricted);
            out.put("post_notifications_granted", postNotifsGranted);
            out.put("screen_on", pm != null && pm.isInteractive());
            LockScreen.describe(ctx, out);
            if (ax != null) {
                ax.fillStatus(out);
            } else {
                out.put("foreground_package", PhoneAccessibilityService.lastPackage);
            }
            boolean guard = Prefs.sensitiveGuardEnabled(ctx);
            out.put("sensitive_guard", guard);
            // Says only that a protected app is up, never what it shows.
            out.put("sensitive_app_active", ax != null
                    ? ax.sensitiveOnScreen() != null
                    : guard && Prefs.sensitiveApps(ctx).covers(PhoneAccessibilityService.lastPackage));
            if (inputLock.isLocked()) out.put("busy_with", "phone_" + busyWith);

            JSONArray issues = collectStatusIssues(accessibilityEnabled, notifListenerEnabled,
                    notifListenerGranted, batteryOptIgnored, postNotifsGranted,
                    accessibilityEnabled ? null : AccessRestore.blocker(ctx));
            if (issues.length() > 0) out.put("issues", issues);

            out.put("update", Updater.statusJson(ctx));
            out.put("last_actions", journalJson());
            out.put("model", Build.MODEL);
            out.put("android", Build.VERSION.RELEASE);
            out.put("sdk", Build.VERSION.SDK_INT);
            if (LegacyScreenCapture.isLegacy()) {
                out.put("screenshot_consent", LegacyScreenCapture.ready() ? "granted" : "not_granted");
            }
            return out;
        }

        // While the legacy consent dialog is up, the screen is SecondPhone's own
        // permission flow: nothing remote may read or drive it, including
        // open_app/open_url which would dismiss or cover the dialog.
        if (LegacyScreenCapture.closedToAIs(ctx)
                && !"status".equals(action) && !"pairing_code".equals(action)) {
            throw BridgeException.guarded("protected_ui",
                    "SecondPhone is asking for screenshot permission on the phone.");
        }

        // Android 10 and older has no accessibility screenshot; the
        // MediaProjection fallback lives in its own method so the modern
        // path stays untouched. Same guards as the screenshot case below.
        if ("screenshot".equals(action) && LegacyScreenCapture.isLegacy()) {
            if (ax == null) {
                throw BridgeException.notSent("accessibility_disabled",
                        "The SecondPhone accessibility service is not enabled on the phone.");
            }
            ax.guardScreen(true);
            ax.guardPixels();
            return ax.screenshot(p, deadline);
        }

        if ("check".equals(action)) { // not an MCP tool: tsfunnel asks before it runs steps
            PhoneAccessibilityService.checkSelectors(p.optJSONArray("selectors"));
            JSONArray urls = p.optJSONArray("urls");
            for (int i = 0; urls != null && i < urls.length(); i++) {
                try {
                    checkUrl(urls.getString(i).trim());
                } catch (BridgeException e) {
                    throw e.put("at", i).put("list", "urls");
                }
            }
            return new JSONObject().put("ok", true);
        }

        if ("list_apps".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, LIST_APPS_KEYS, false, "phone_list_apps", null);
            return listApps(p.optString("query", ""));
        }

        if ("open_app".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, OPEN_APP_KEYS, true, "phone_open_app", null);
            return openApp(p, deadline);
        }

        if ("file_pick".equals(action) || "file_save_as".equals(action)) {
            // Files come and go only on a phone that somebody has unlocked.
            if (LockScreen.isShowing(ctx)) throw LockScreen.refusal(ctx);
            requireUsableScreen();
            return FileTransfer.openWindow(ctx, p, "file_save_as".equals(action), Math.min(deadline, SystemClock.uptimeMillis() + 5000L));
        }

        if ("open_url".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, OPEN_URL_KEYS, true, "phone_open_url", null);
            return openUrl(p, deadline);
        }

        if ("intent".equals(action)) {
            Integer timeoutMs = PhoneAccessibilityService.strictInt(p, "timeout_ms", true);
            return IntentTool.start(ctx, p, this::requireUsableScreen, openWaitEnd(p, timeoutMs, deadline));
        }

        if ("release".equals(action)) {
            // The client gave the screen up (phone_release); tsfunnel holds the lease itself.
            PhoneAccessibilityService.rejectUnknownKeys(p, RELEASE_KEYS, false, "phone_release", null);
            // An input goes on when the client that sent it hangs up, and the
            // screen is not free before it has ended.
            if (!inputLock.tryLock()) {
                throw BridgeException.failed("busy",
                        "An input (phone_" + busyWith + ") is still running on the phone.");
            }
            try {
                // This can arrive late, when another client is using the screen already.
                if (ax != null && screenCaller.equals(p.optString(PARAM_CALLER_ID, ""))) ax.endControl();
            } finally {
                inputLock.unlock();
            }
            return new JSONObject().put("released", true);
        }

        if ("update".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, NO_KEYS, true, "phone_update", null);
            // Leaves a second to answer in after a check that took all it could.
            return Updater.fromAgent(ctx, p.optString(PARAM_CALLER_ID, ""),
                    Math.max(1000L, deadline - SystemClock.uptimeMillis() - 1000L));
        }

        if ("restore_access".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, NO_KEYS, true, "phone_restore_access", null);
            return AccessRestore.restore(ctx, deadline);
        }

        if ("get_notifications".equals(action) || "reply_notification".equals(action)) {
            boolean reply = "reply_notification".equals(action);
            NotificationBridgeService ns = NotificationBridgeService.instance;
            if (ns == null) {
                if (NotificationBridgeService.isGranted(ctx)) {
                    String msg = "Notification access is granted for SecondPhone, but Android has not "
                            + "connected the listener. Right after an update this can take a moment. "
                            + "If it stays, turn Notification access for SecondPhone off and on again "
                            + "on the phone.";
                    throw reply ? BridgeException.notSent("notification_listener_unbound", msg)
                            : BridgeException.failed("notification_listener_unbound", msg);
                }
                String msg = "Notification access is not enabled for SecondPhone on the phone.";
                throw reply ? BridgeException.notSent("notification_listener_disabled", msg)
                        : BridgeException.failed("notification_listener_disabled", msg);
            }
            if (reply) return ns.reply(p, p.optString(PARAM_CALLER_ID, ""));
            PhoneAccessibilityService.rejectUnknownKeys(p, NOTIFICATIONS_KEYS, false, "phone_notifications", null);
            return ns.getNotifications(
                    p.optString("package_filter", ""),
                    p.optInt("limit", 30),
                    p.optBoolean("only_replyable", false));
        }

        if (ax == null) {
            throw BridgeException.notSent("accessibility_disabled",
                    "The SecondPhone accessibility service is not enabled on the phone.");
        }

        // Reading the tree of SecondPhone's own screen is always allowed (the pairing
        // code is redacted); capturing its pixels or operating it only where the
        // owner opened it (Prefs.ownScreenOpen).
        boolean readsTree = "get_tree".equals(action) || "wait".equals(action) || "find".equals(action);
        if (readsTree || SCREEN_INPUTS.contains(action)) {
            ax.guardScreen(!readsTree);
        }

        if ("get_tree".equals(action)) {
            return ax.getTree(p);
        }
        if ("find".equals(action)) {
            return ax.find(p);
        }
        if ("screenshot".equals(action)) {
            return ax.screenshot(p, deadline); // Guards the pixels itself.
        }
        if ("wait_still".equals(action)) {
            return ax.waitStill(p, deadline);
        }
        if ("wait".equals(action)) {
            return ax.waitFor(p, deadline);
        }
        if ("click".equals(action)) {
            return ax.click(p, deadline);
        }
        if ("clipboard".equals(action)) {
            PhoneAccessibilityService.rejectUnknownKeys(p, CLIPBOARD_KEYS, true, "phone_clipboard", null);
            ax.guardInput(false);
            if ("read".equals(p.opt("action")) && !p.has("text")) {
                return ClipboardActivity.read(ax, deadline);
            }
            if ("write".equals(p.opt("action")) && p.opt("text") instanceof String) {
                return ClipboardActivity.write(ax, p.getString("text"));
            }
            throw BridgeException.notSent("invalid_args", "Use read without text or write with text.");
        }
        if ("type".equals(action)) {
            return ax.typeText(p, deadline);
        }
        if ("scroll".equals(action)) {
            return ax.scroll(p, deadline);
        }
        if ("drag".equals(action)) {
            return ax.drag(p);
        }
        if ("pinch".equals(action)) {
            return ax.pinch(p);
        }
        if ("key".equals(action)) {
            return ax.pressKey(p, deadline);
        }
        if ("global_action".equals(action)) {
            return ax.performGlobal(p);
        }
        if ("read_list".equals(action)) {
            return ax.readList(p, deadline);
        }

        throw BridgeException.notSent("unknown_action", "Unknown action: " + action);
    }

    private JSONObject listApps(String query) throws Exception {
        PackageManager pm = ctx.getPackageManager();
        Intent mainIntent = new Intent(Intent.ACTION_MAIN, null);
        mainIntent.addCategory(Intent.CATEGORY_LAUNCHER);
        List<ResolveInfo> apps = pm.queryIntentActivities(mainIntent, 0);
        String q = query == null ? "" : query.trim().toLowerCase();
        JSONArray arr = new JSONArray();
        for (ResolveInfo ri : apps) {
            String label = ri.loadLabel(pm).toString();
            String pkg = ri.activityInfo.packageName;
            if (!q.isEmpty() && !label.toLowerCase().contains(q) && !pkg.toLowerCase().contains(q)) {
                continue;
            }
            JSONObject item = new JSONObject();
            item.put("name", label);
            item.put("package", pkg);
            arr.put(item);
        }
        JSONObject out = new JSONObject();
        out.put("count", arr.length());
        out.put("apps", arr);
        return out;
    }

    /** Launching into a dark or locked screen does nothing an agent could use. Opens what opens without a PIN. */
    private void requireUsableScreen() throws BridgeException {
        if (!PhoneAccessibilityService.wakeScreen(ctx)) {
            throw BridgeException.notSent("wake_failed",
                    "The screen is off and this device does not let a background service wake it.");
        }
        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        boolean open = ax != null ? ax.openLockScreen() : LockScreen.dismiss(ctx);
        // That can take seconds, and the owner may have paused SecondPhone meanwhile.
        PauseGate.check(ctx);
        if (!open) throw LockScreen.refusal(ctx);
    }

    /** Resolves a package name or display name to one launchable package, never guessing between several. */
    private String resolveApp(String appQuery) throws Exception {
        PackageManager pm = ctx.getPackageManager();
        String query = appQuery.trim();
        if (pm.getLaunchIntentForPackage(query) != null) return query;

        Intent mainIntent = new Intent(Intent.ACTION_MAIN, null);
        mainIntent.addCategory(Intent.CATEGORY_LAUNCHER);
        String q = query.toLowerCase();
        Map<String, String> exact = new LinkedHashMap<>();
        Map<String, String> partial = new LinkedHashMap<>();
        for (ResolveInfo ri : pm.queryIntentActivities(mainIntent, 0)) {
            String label = ri.loadLabel(pm).toString();
            String pkg = ri.activityInfo.packageName;
            String l = label.toLowerCase();
            String k = pkg.toLowerCase();
            if (l.equals(q) || k.equals(q)) exact.put(pkg, label);
            else if (l.contains(q) || k.contains(q)) partial.put(pkg, label);
        }
        Map<String, String> pool = !exact.isEmpty() ? exact : partial;
        if (pool.isEmpty()) {
            throw BridgeException.notSent("app_not_found", "No launchable app matches \"" + appQuery + "\".");
        }
        if (pool.size() > 1) {
            JSONArray candidates = new JSONArray();
            for (Map.Entry<String, String> e : pool.entrySet()) {
                if (candidates.length() >= 8) break;
                candidates.put(new JSONObject().put("name", e.getValue()).put("package", e.getKey()));
            }
            throw BridgeException.notSent("ambiguous_app", pool.size() + " apps match \"" + appQuery + "\".")
                    .put("candidates", candidates);
        }
        return pool.keySet().iterator().next();
    }

    /**
     * When to stop waiting for an app to come up, as an uptime. Leaves time to
     * settle on the new screen and read it before the RPC deadline. Near the
     * end of a script there is less than that: the wait then gets half of it,
     * since both normally take a fraction of their limit.
     */
    private static long openWaitEnd(JSONObject p, Integer timeoutMs, long deadline) throws BridgeException {
        long timeout = timeoutMs == null ? OPEN_WAIT_MS : Math.max(0, Math.min(timeoutMs, OPEN_WAIT_MAX_MS));
        long now = SystemClock.uptimeMillis();
        long left = Math.max(0, deadline - now);
        return now + Math.min(timeout, Math.max(left - PhoneAccessibilityService.finishReserveMs(p), left / 2));
    }

    private static long until(long end) {
        return Math.max(0, end - SystemClock.uptimeMillis());
    }

    private static final Set<String> RESOLVERS = new HashSet<>(Arrays.asList(
            "android", "com.android.intentresolver", "com.google.android.intentresolver"));

    /** F-02: open_app and open_url start no app phone_intent could not start. */
    private void requireTarget(String pkg, JSONObject p) throws BridgeException {
        IntentPolicy.Verdict v = IntentPolicy.target(pkg, IntentTool.protectedApps(ctx), Prefs.ownScreenOpen(ctx));
        if (v == null) return;
        if ("blocked_app".equals(v.code)) throw IntentTool.refused(ctx, pkg);
        throw BridgeException.notSent(v.code, v.message);
    }

    /** Where open_app or open_url ended up, after the screen settled (F-05). */
    private void checkLanded(PhoneAccessibilityService ax, String previous, long started, String target, JSONObject p)
            throws BridgeException {
        IntentTool.landed(ax, previous, target, IntentTool.protectedApps(ctx), started + IntentTool.LAND_WATCH_MS);
    }

    private JSONObject openApp(JSONObject p, long deadline) throws Exception {
        PhoneAccessibilityService.parseSettle(p, true);
        Integer timeoutMs = PhoneAccessibilityService.strictInt(p, "timeout_ms", true);
        String appQuery = p.optString("app", "");
        if (appQuery.trim().isEmpty()) throw BridgeException.notSent("invalid_args", "app is required.");
        boolean guard = Prefs.sensitiveGuardEnabled(ctx);
        // Checked on the request as well, so a protected package is refused
        // the same way whether or not it is installed.
        if (guard && Prefs.sensitiveApps(ctx).covers(appQuery.trim())) {
            throw BridgeException.blockedApp(appQuery.trim());
        }
        String targetPkg = resolveApp(appQuery);
        if (guard && Prefs.sensitiveApps(ctx).covers(targetPkg)) {
            throw BridgeException.blockedApp(targetPkg);
        }
        requireTarget(targetPkg, p);
        Intent launch = ctx.getPackageManager().getLaunchIntentForPackage(targetPkg);
        if (launch == null) {
            throw BridgeException.notSent("app_not_found", "No launchable app matches \"" + appQuery + "\".");
        }
        requireUsableScreen();

        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        PhoneAccessibilityService.Snapshot before = ax != null ? ax.snapshot() : null;
        String previous = ax != null ? ax.foregroundPackage() : null;
        long started = SystemClock.uptimeMillis();
        launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED);
        try {
            PauseGate.check(ctx);
            ctx.startActivity(launch);
        } catch (RuntimeException e) {
            throw BridgeException.notSent("launch_failed", String.valueOf(e.getMessage()));
        }

        JSONObject out = new JSONObject();
        out.put("outcome", BridgeException.SENT);
        out.put("package", targetPkg);
        if (ax != null) {
            // startActivity only queues the launch; say whether the app really came up.
            out.put("launched", ax.waitForForeground(targetPkg, until(openWaitEnd(p, timeoutMs, deadline))));
            ax.finishAction(out, before, SystemClock.uptimeMillis(), p);
            checkLanded(ax, previous, started, targetPkg, p);
        }
        return out;
    }

    /** The address as openUrl starts it, or the refusal of one it never opens. */
    private static Uri checkUrl(String url) throws BridgeException {
        // Uri.parse, never Intent.parseUri: an intent: URL could name any
        // component and carry arbitrary extras.
        Uri uri = Uri.parse(url).normalizeScheme();
        String scheme = uri.getScheme();
        if (scheme == null || scheme.isEmpty()) {
            throw BridgeException.notSent("invalid_url", "The URL needs a scheme, such as https://.");
        }
        // The one URL rule phone_intent's data follows too.
        IntentPolicy.Verdict link = IntentPolicy.uri(url);
        if (!link.ok) throw BridgeException.notSent(link.code, link.message);
        if (!String.valueOf(IntentPolicy.scheme(url)).equals(scheme)) {
            throw BridgeException.notSent("invalid_url", "The URL does not parse the same way on the phone.");
        }
        boolean web = "http".equals(scheme) || "https".equals(scheme);
        if (web && (uri.getHost() == null || uri.getHost().isEmpty())) {
            throw BridgeException.notSent("invalid_url", "The URL has no host.");
        }
        // SecondPhone's own pages act for the phone's owner; an agent never opens
        // them on the phone itself (see SafeUrls.isOwnHost). tsfunnel refuses
        // these too; this is the second layer.
        String ownUrl = BridgeState.get().mcpUrl;
        if (SafeUrls.isOwnHost(url, ownUrl)
                || (uri.getHost() != null && SafeUrls.isOwnHost("https://" + uri.getHost(), ownUrl))) {
            throw BridgeException.guarded("protected_ui",
                    "SecondPhone's own pages cannot be opened on the phone by an agent.");
        }
        return uri;
    }

    private JSONObject openUrl(JSONObject p, long deadline) throws Exception {
        PhoneAccessibilityService.SettleMode settleMode = PhoneAccessibilityService.parseSettle(p, true);
        Integer timeoutMs = PhoneAccessibilityService.strictInt(p, "timeout_ms", true);
        String url = p.optString("url", "").trim();
        if (url.isEmpty()) throw BridgeException.notSent("invalid_args", "url is required.");
        String waitPkg = p.isNull("wait_package") ? null : p.optString("wait_package").trim();
        if (waitPkg != null && waitPkg.isEmpty()) {
            throw BridgeException.notSent("invalid_args", "wait_package is blank.");
        }
        if (timeoutMs != null && waitPkg == null) {
            throw BridgeException.notSent("invalid_args", "timeout_ms needs wait_package.");
        }
        Uri uri = checkUrl(url);
        String scheme = uri.getScheme();
        boolean web = "http".equals(scheme) || "https".equals(scheme);
        Intent view = new Intent(Intent.ACTION_VIEW, uri);
        // Web links keep to activities that say a browser may start them; app links go to their app.
        if (web) view.addCategory(Intent.CATEGORY_BROWSABLE);
        view.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        ResolveInfo handler = ctx.getPackageManager().resolveActivity(view, PackageManager.MATCH_DEFAULT_ONLY);
        String handlerPkg = handler != null && handler.activityInfo != null ? handler.activityInfo.packageName : null;
        // A link can be a side door into a protected app.
        if (handlerPkg != null && Prefs.sensitiveGuardEnabled(ctx) && Prefs.sensitiveApps(ctx).covers(handlerPkg)) {
            throw BridgeException.blockedApp(handlerPkg);
        }
        // A link that more than one app takes resolves to the chooser, which names no app yet.
        if (handlerPkg != null && !RESOLVERS.contains(handlerPkg)) requireTarget(handlerPkg, p);
        if (waitPkg != null) {
            // Refused like open_app refuses it, so the wait never tells when a protected app is up.
            if (Prefs.sensitiveGuardEnabled(ctx) && Prefs.sensitiveApps(ctx).covers(waitPkg)) {
                throw BridgeException.blockedApp(waitPkg);
            }
            requireTarget(waitPkg, p);
            // Launchable apps only, as phone_list_apps lists them: whether any
            // other package is installed is nothing a client can ask.
            if (ctx.getPackageManager().getLaunchIntentForPackage(waitPkg) == null) {
                throw BridgeException.notSent("app_not_found",
                        "wait_package " + waitPkg + " is not a launchable app on this phone.");
            }
        }
        requireUsableScreen();

        PhoneAccessibilityService ax = PhoneAccessibilityService.instance;
        PhoneAccessibilityService.Snapshot before = ax != null ? ax.snapshot() : null;
        String previous = ax != null ? ax.foregroundPackage() : null;
        long started = SystemClock.uptimeMillis();
        try {
            PauseGate.check(ctx);
            ctx.startActivity(view);
        } catch (ActivityNotFoundException e) {
            throw BridgeException.notSent("no_handler", "No app on the phone opens " + scheme + ": links.");
        } catch (RuntimeException e) {
            throw BridgeException.notSent("launch_failed", String.valueOf(e.getMessage()));
        }

        JSONObject out = new JSONObject();
        out.put("outcome", BridgeException.SENT);
        if (ax != null) {
            boolean wantTree = p.optBoolean("return_tree", true);
            boolean waitChange = (wantTree || PhoneAccessibilityService.hasExplicitSettle(p))
                    && settleMode != PhoneAccessibilityService.SettleMode.NONE;
            if (waitPkg != null) {
                ax.finishLink(out, before, p, waitPkg, waitPkg.equals(handlerPkg),
                        openWaitEnd(p, timeoutMs, deadline));
            } else {
                if (waitChange) ax.waitForChange(before, PhoneAccessibilityService.changeWaitMs(settleMode));
                ax.finishAction(out, before, SystemClock.uptimeMillis(), p);
            }
            checkLanded(ax, previous, started, waitPkg != null ? waitPkg : handlerPkg, p);
        }
        return out;
    }

    private boolean postNotificationsGranted() {
        if (Build.VERSION.SDK_INT >= 33
                && ctx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            return false;
        }
        NotificationManager nm = (NotificationManager) ctx.getSystemService(Context.NOTIFICATION_SERVICE);
        return nm == null || nm.areNotificationsEnabled();
    }

    private static JSONArray collectStatusIssues(
            boolean accessibilityEnabled,
            boolean notifListenerEnabled,
            boolean notifListenerGranted,
            boolean batteryOptIgnored,
            boolean postNotifsGranted,
            String restoreBlocker) throws Exception {
        JSONArray issues = new JSONArray();
        for (StatusIssues.Issue issue : StatusIssues.collect(BridgeState.get(), accessibilityEnabled,
                notifListenerEnabled, notifListenerGranted, batteryOptIgnored, postNotifsGranted,
                restoreBlocker)) {
            issues.put(new JSONObject().put("code", issue.code).put("user_action", issue.userAction));
        }
        return issues;
    }
}
