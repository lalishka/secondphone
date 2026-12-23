package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
)

// phone_settings: a connected AI with phone:control changes settings that used
// to need a tap on the phone or a cable (owner decision 2026-12-23): the
// switch of a script or recipe, how the app updates itself, and the relay
// (relay_trial.go). The rules, and why each is there, are in docs/security.md
// ("Settings an AI may change"):
//
//   - It takes a recorded phone:control grant. Nothing works while paused.
//   - Protected apps, Pause, and who may let AIs in are not here: they stay
//     the owner's.
//   - Every change is in the activity log with the AI that made it, and the
//     phone shows one notice for it.
//   - Through a hub, the update setting changes only where the phone takes
//     updates through the hub.

const settingBudget = 4 * time.Second

func init() {
	for code, hint := range map[string]string{
		"setting_not_saved":    "Nothing was changed: the phone did not save it. Try again later; if it stays, storage may be full.",
		"relay_unavailable":    "Nothing was changed. This phone is not connected through a relay yet; check phone_status.",
		"relay_same_address":   "Nothing was changed. That relay serves the address the phone already has.",
		"relay_not_allowed":    "Nothing was changed. An AI moves the phone only to a relay in relay.choices. The user adds one by setting it once on the phone (Settings, Network). Do not look for another way.",
		"relay_trial_running":  "Nothing was changed. One relay is tried at a time: see relay.trial in action \"get\", then relay_confirm or relay_cancel.",
		"relay_no_trial":       "Nothing was changed; the phone is still on relay.address. A trial ends after 30 minutes, on Pause and on a restart. Start again with relay_try.",
		"relay_not_ready":      "Nothing was changed. The phone is still connecting to the new relay or getting a certificate there. Call action \"get\" until relay.trial.state is ready.",
		"relay_not_through":    "Nothing was changed. This call came through the old address. Connect to relay.trial.mcp_url and call relay_confirm over that connection: it proves the new relay carries calls.",
		"relay_unreachable":    "Nothing was changed; the old relay was never left. Check the address: it is host:port of a SecondPhone relay with a valid certificate.",
		"relay_no_certificate": "Nothing was changed; the old relay was never left. The phone reached the new relay but got no working certificate for its address there: check the relay's wildcard DNS and port 443, or a certificate limit.",
	} {
		errorHints[code] = hint
	}
	activityCodes["relay_not_allowed"] = true
}

// settingArgs are the arguments each action takes, all of them required.
var settingArgs = map[string][]string{
	"get": nil, "script": {"name", "enabled"}, "updates": {"mode"},
	"relay_try": {"relay"}, "relay_confirm": nil, "relay_cancel": nil,
}

var settingActions = []string{"get", "script", "updates", "relay_try", "relay_confirm", "relay_cancel"}

var updateModes = []string{"off", "notify", "auto"}

var settingsTool = map[string]any{
	"name": "phone_settings",
	"description": "Read or change SecondPhone's own settings without touching the phone, when the user asks for it. get: script switches, update mode, relay. " +
		"script: switch a saved script or built-in recipe on or off. updates: off, notify or auto. " +
		"To move to another relay: 1) relay_try with one of relay.choices: the public relay, or one the owner has set on the phone before. The phone connects there as well and keeps the old address. 2) get until relay.trial.state is ready. " +
		"3) Connect to relay.trial.mcp_url and call relay_confirm over that connection (with device, the hub does this step). Only then does the phone move; every other AI must be connected again at the new address. " +
		"Without relay_confirm in 30 minutes nothing changes. relay_cancel ends the trial.",
	"inputSchema": func() map[string]any {
		s := schema([]string{"action"}, map[string]any{
			"action":  enumProp("", settingActions...),
			"name":    prop("string", "For script: its name in get."),
			"enabled": prop("boolean", "For script."),
			"mode":    enumProp("For updates.", updateModes...),
			"relay":   prop("string", "For relay_try: host:port, one of relay.choices in get."),
		})
		s["additionalProperties"] = false
		return s
	}(),
	"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": true, "openWorldHint": true},
}

func checkSettingArgs(args map[string]any) string {
	action, ok, msg := checkEnum(args, "action", settingActions...)
	if msg != "" {
		return msg
	}
	if !ok {
		return "action must be one of: " + strings.Join(settingActions, ", ") + "."
	}
	for _, k := range []string{"name", "enabled", "mode", "relay"} {
		wanted := slices.Contains(settingArgs[action], k)
		if !wanted && nonNil(args, k) {
			return k + " is not used with action \"" + action + "\"."
		}
		if wanted && !nonNil(args, k) {
			return k + " is required for action \"" + action + "\"."
		}
	}
	switch action {
	case "script":
		if _, isBool := args["enabled"].(bool); !isBool {
			return "enabled must be true or false."
		}
		if validateScriptName(optString(args, "name")) != nil {
			return "name must be the name of a saved script or recipe."
		}
	case "updates":
		if _, ok, msg := checkEnum(args, "mode", updateModes...); msg != "" || !ok {
			return "mode must be off, notify or auto."
		}
	case "relay_try":
		// An empty address would read as the default one.
		raw := optString(args, "relay")
		if _, err := normalizeRelayAddr(raw); raw == "" || err != nil {
			return "relay must be a DNS name and a port, such as relay.example.com:443."
		}
	}
	return ""
}

func (a *App) handleSettings(ctx context.Context, id any, args map[string]any, caller rpcCaller) map[string]any {
	refuse := func(code, msg string) map[string]any {
		return errorResult(id, true, &phoneError{outcomeNotSent, code, msg})
	}
	// Like phone_connections: an old token without a recorded scope does not do.
	if caller.ClientID == "" || !slices.Contains(strings.Fields(caller.Scope), scopeControl) {
		return refuse("insufficient_scope", "this connection needs "+scopeControl+" to use phone_settings")
	}
	if a.isPaused() {
		return refuse("paused", pausedMessage)
	}
	if a.callerRevoked(caller) {
		return refuse("revoked", errAccessRevoked.Error())
	}
	if pe := validateToolArgs("phone_settings", args); pe != nil {
		return errorResult(id, true, pe)
	}
	var out map[string]any
	var pe *phoneError
	switch optString(args, "action") {
	case "get":
		return textResult(id, marshalResult(a.settingsNow(ctx, caller)), false)
	case "script":
		out, pe = a.switchScript(ctx, optString(args, "name"), args["enabled"].(bool), caller)
	case "updates":
		out, pe = a.setUpdateMode(ctx, optString(args, "mode"), caller)
	case "relay_try":
		out, pe = a.tryRelay(optString(args, "relay"), caller)
	case "relay_confirm":
		out, pe = a.confirmRelay(ctx, caller)
	case "relay_cancel":
		out, pe = a.cancelRelay()
	}
	if pe != nil {
		return errorResult(id, true, pe)
	}
	out["outcome"] = outcomeSent
	return textResult(id, marshalResult(out), false)
}

// settingsNow is action "get". The app keeps the update mode; when it does not
// answer, the rest is still said.
func (a *App) settingsNow(ctx context.Context, caller rpcCaller) map[string]any {
	scripts := []map[string]any{}
	for _, s := range append(a.recipeSummaries(), a.scripts.list()...) {
		row := map[string]any{"name": s.Name, "enabled": s.Enabled}
		if s.Recipe {
			row["recipe"] = true
		}
		scripts = append(scripts, row)
	}
	out := map[string]any{"scripts": scripts, "relay": a.relaySettings()}
	if raw, err := a.callPhoneRPCBudget(ctx, "status", nil, caller, 0, settingBudget.Milliseconds()); err == nil {
		var st struct {
			Update struct {
				Mode string `json:"mode"`
			} `json:"update"`
		}
		if json.Unmarshal(raw, &st) == nil && st.Update.Mode != "" {
			out["updates"] = st.Update.Mode
		}
	}
	return out
}

func (a *App) switchScript(ctx context.Context, name string, on bool, caller rpcCaller) (map[string]any, *phoneError) {
	was := false
	var err error
	if _, ok := a.recipe(name); ok {
		if was = a.recipeOn(name); was != on {
			err = a.scripts.setRecipeSwitch(name, on)
		}
	} else if s, ok := a.scripts.get(name); ok {
		if was = s.Enabled; was != on {
			// Bound to the version just read, like the app's own switch.
			_, err = a.scripts.setFlagsIfHash(name, codeHash(s.Code), nil, &on)
		}
	} else {
		err = errScriptNotFound
	}
	switch {
	case errors.Is(err, errScriptNotFound):
		return nil, &phoneError{outcomeNotSent, "script_not_found", "no saved script or recipe is named " + name}
	case errors.Is(err, errScriptChanged):
		return nil, &phoneError{outcomeNotSent, "script_changed", "the script was saved again meanwhile"}
	case err != nil:
		return nil, &phoneError{outcomeNotSent, "setting_not_saved", "the switch could not be saved"}
	}
	noteFrom(ctx).script = name
	if was != on {
		kind, value := activityScriptDisabled, "off"
		if on {
			kind, value = activityScriptEnabled, "on"
		}
		a.activity.add(activityEntry{Kind: kind, Script: name, By: caller.displayName()})
		// The switch stands whether or not the notice comes up.
		if _, pe := a.applySetting("script", value, name, caller); pe != nil {
			log.Printf("[Settings] the app did not take the notice")
		}
	}
	return map[string]any{"script": name, "enabled": on, "changed": was != on}, nil
}

func (a *App) setUpdateMode(ctx context.Context, mode string, caller rpcCaller) (map[string]any, *phoneError) {
	if caller.viaHub() && !a.hubUpdates.Load() {
		return nil, &phoneError{outcomeNotSent, "hub_cannot_update",
			"This phone does not take updates through the hub, so the hub does not change how it updates either."}
	}
	changed, pe := a.applySetting("updates", mode, "", caller)
	if pe != nil {
		return nil, pe
	}
	if changed {
		a.activity.add(activityEntry{Kind: activityUpdateMode, Detail: mode, By: caller.displayName()})
	}
	return map[string]any{"updates": mode, "changed": changed}, nil
}

// applySetting hands a change to the app, which keeps the setting and shows
// the notice. It does not end with the call that asked: a client that hangs up
// must not leave the app and this process with two answers.
func (a *App) applySetting(setting, value, name string, by rpcCaller) (changed bool, pe *phoneError) {
	ctx, cancel := context.WithTimeout(context.Background(), settingBudget)
	defer cancel()
	raw, err := a.callPhoneRPCBudget(ctx, "apply_setting", map[string]any{"setting": setting, "value": value, "name": name}, by, 0, settingBudget.Milliseconds())
	if err != nil {
		if !errors.As(err, &pe) {
			pe = &phoneError{outcomeUnknown, "bridge_error", err.Error()}
		}
		return false, pe
	}
	var answer struct {
		OK        bool   `json:"ok"`
		Changed   bool   `json:"changed"`
		ErrorCode string `json:"error_code"`
	}
	_ = json.Unmarshal(raw, &answer)
	if answer.ErrorCode == "paused" {
		return false, &phoneError{outcomeNotSent, "paused", pausedMessage}
	}
	if !answer.OK {
		return false, &phoneError{outcomeNotSent, "setting_not_saved", "the app did not take the setting"}
	}
	return answer.Changed, nil
}
