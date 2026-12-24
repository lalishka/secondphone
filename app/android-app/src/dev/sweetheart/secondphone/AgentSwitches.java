package dev.sweetheart.secondphone;

import android.content.Context;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The app's switches that a connected AI may change through phone_settings (appSwitches in tsfunnel's settings.go,
 * which checks the same). The first goes both ways. The indicator shows the owner that an AI is at work, so an AI only
 * switches it on; the others say what AIs may do, so an AI only makes them stricter. The owner alone does the opposite.
 */
final class AgentSwitches {
    static final String[] NAMES = {"keep_screen_on", "control_indicator", "ai_connections", "ai_updates", "ai_resume",
            "hub_updates", "hub_calls_limited", "ai_own_screen"};

    private AgentSwitches() {
    }

    static boolean allowed(String name, boolean on) {
        switch (name) {
            case "keep_screen_on":
                return true;
            case "ai_connections":
            case "ai_updates":
            case "ai_resume":
            case "hub_updates":
            case "ai_own_screen":
                return !on;
            case "control_indicator":
            case "hub_calls_limited":
                return on;
            default:
                return false;
        }
    }

    static JSONObject read(Context ctx) throws JSONException {
        JSONObject out = new JSONObject();
        for (String name : NAMES) out.put(name, isOn(ctx, name));
        return out;
    }

    static boolean isOn(Context ctx, String name) {
        switch (name) {
            case "keep_screen_on":
                return Prefs.keepScreenOn(ctx);
            case "control_indicator":
                return Prefs.showOverlayEnabled(ctx);
            case "ai_connections":
                return Prefs.agentConnectionsEnabled(ctx);
            case "ai_updates":
                return Prefs.agentUpdatesEnabled(ctx);
            case "ai_resume":
                return Prefs.remoteResumeEnabled(ctx);
            case "hub_updates":
                return Prefs.hubUpdatesEnabled(ctx);
            case "hub_calls_limited":
                return Prefs.hubWindowEnabled(ctx);
            case "ai_own_screen":
                return Prefs.ownScreenOpen(ctx);
            default:
                throw new IllegalArgumentException(name);
        }
    }

    /** Only after allowed(). @return false if it could not be written down */
    static boolean set(Context ctx, String name, boolean on) {
        switch (name) {
            case "keep_screen_on":
                Prefs.setKeepScreenOn(ctx, on);
                break;
            case "control_indicator":
                Prefs.setShowOverlay(ctx, on);
                break;
            case "ai_connections":
                return Prefs.setAgentConnections(ctx, on);
            case "ai_updates":
                Prefs.setAgentUpdates(ctx, on);
                break;
            case "ai_resume":
                Prefs.setRemoteResume(ctx, on);
                ControlClient.setRemoteResume(on);
                break;
            case "hub_updates":
                Prefs.setHubUpdates(ctx, on);
                ControlClient.pollControl(ctx);
                break;
            case "hub_calls_limited":
                HubWindow.limitedByAgent(ctx);
                break;
            case "ai_own_screen":
                return Prefs.setOwnScreenOpen(ctx, on);
            default:
                return false;
        }
        return Prefs.flush(ctx);
    }

    static int label(String name) {
        switch (name) {
            case "keep_screen_on":
                return R.string.keep_screen_on_title;
            case "control_indicator":
                return R.string.overlay_title;
            case "ai_connections":
                return R.string.agent_connections_title;
            case "ai_updates":
                return R.string.update_agents_title;
            case "ai_resume":
                return R.string.remote_resume_title;
            case "hub_updates":
                return R.string.hub_updates_title;
            case "hub_calls_limited":
                return R.string.hub_window_title;
            case "ai_own_screen":
                return R.string.own_screen_title;
            default:
                return R.string.activity_event_other;
        }
    }
}
