package main

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
)

// settingFixture is a phone with one connected AI whose app keeps the update
// mode and takes settings as the real one does.
type settingFixture struct {
	app    *App
	mu     sync.Mutex
	mode   string
	took   []bridgeRequest
	refuse map[string]any
}

func newSettingFixture(t *testing.T) *settingFixture {
	t.Helper()
	f := &settingFixture{mode: "auto"}
	f.app = newBridgeApp(t, func(req bridgeRequest) any {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch req.Action {
		case "read_settings":
			return map[string]any{"updates": f.mode, "switches": map[string]any{"keep_screen_on": true}}
		case "apply_setting":
			f.took = append(f.took, req)
			if f.refuse != nil {
				return f.refuse
			}
			changed := true
			if req.Params["setting"] == "updates" {
				changed = f.mode != req.Params["value"]
				f.mode = req.Params["value"].(string)
			}
			return map[string]any{"ok": true, "changed": changed}
		}
		return map[string]any{"outcome": outcomeSent}
	})
	return f
}

func (f *settingFixture) seen() []bridgeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bridgeRequest(nil), f.took...)
}

func (f *settingFixture) call(t *testing.T, ctx context.Context, args map[string]any) (map[string]any, bool) {
	t.Helper()
	text, isErr := callTool(t, f.app, ctx, "phone_settings", args)
	return decode(t, text), isErr
}

func (f *settingFixture) must(t *testing.T, ctx context.Context, args map[string]any) map[string]any {
	t.Helper()
	out, isErr := f.call(t, ctx, args)
	if isErr {
		t.Fatalf("phone_settings %v: %v", args, out)
	}
	return out
}

func (f *settingFixture) refused(t *testing.T, ctx context.Context, args map[string]any, code string) {
	t.Helper()
	out, isErr := f.call(t, ctx, args)
	if !isErr || out["error_code"] != code {
		t.Fatalf("phone_settings %v = %v, want %s", args, out, code)
	}
	if code != "invalid_args" && (out["hint"] == nil || out["hint"] == "") {
		t.Errorf("%s has no hint", code)
	}
}

func logged(app *App, kind string) []activityEntry {
	var out []activityEntry
	for _, e := range app.activity.list() {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func TestAnAISwitchesAScript(t *testing.T) {
	f := newSettingFixture(t)
	ai := asCaller(fullCaller)
	saveAs(t, f.app, fullCaller, "job", "return 7")
	out := f.must(t, ai, map[string]any{"action": "script", "name": "job", "enabled": false})
	if out["changed"] != true || out["enabled"] != false || out["outcome"] != outcomeSent {
		t.Fatalf("switch off = %v", out)
	}
	if text, isErr := callTool(t, f.app, ai, "phone_run_script", map[string]any{"name": "job"}); !isErr || !strings.Contains(text, "script_disabled") {
		t.Fatalf("a script that is off ran: %s", text)
	}
	// The same again changes nothing, and says nothing on the phone.
	if out := f.must(t, ai, map[string]any{"action": "script", "name": "job", "enabled": false}); out["changed"] != false {
		t.Fatalf("again = %v", out)
	}
	f.must(t, ai, map[string]any{"action": "script", "name": "job", "enabled": true})
	if text, isErr := callTool(t, f.app, ai, "phone_run_script", map[string]any{"name": "job"}); isErr {
		t.Fatalf("switched on again: %s", text)
	}
	n := f.seen()
	if len(n) != 2 || n[0].Params["setting"] != "script" || n[0].Params["name"] != "job" || n[0].Params["value"] != "off" ||
		n[1].Params["value"] != "on" || n[0].CallerName != "Driver" {
		t.Fatalf("notices = %+v", n)
	}
	on, off := logged(f.app, activityScriptEnabled), logged(f.app, activityScriptDisabled)
	if len(on) != 1 || len(off) != 1 || off[0].By != "Driver" || off[0].Script != "job" {
		t.Fatalf("activity on=%+v off=%+v", on, off)
	}
	f.refused(t, ai, map[string]any{"action": "script", "name": "nope", "enabled": true}, "script_not_found")
}

func TestAnAISwitchesARecipe(t *testing.T) {
	f := newSettingFixture(t)
	ai := asCaller(fullCaller)
	f.must(t, ai, map[string]any{"action": "script", "name": "notification_summary", "enabled": false})
	if f.app.recipeOn("notification_summary") {
		t.Fatal("still on")
	}
	got := mustJSON(f.must(t, ai, map[string]any{"action": "get"}))
	if !strings.Contains(got, `{"enabled":false,"name":"notification_summary","recipe":true}`) || !strings.Contains(got, `"updates":"auto"`) || !strings.Contains(got, `"switches":{"keep_screen_on":true}`) {
		t.Fatalf("get = %s", got)
	}
}

func TestAnAISetsTheUpdateMode(t *testing.T) {
	f := newSettingFixture(t)
	ai := asCaller(fullCaller)
	if out := f.must(t, ai, map[string]any{"action": "updates", "mode": "notify"}); out["changed"] != true || out["updates"] != "notify" {
		t.Fatalf("updates = %v", out)
	}
	if out := f.must(t, ai, map[string]any{"action": "updates", "mode": "notify"}); out["changed"] != false {
		t.Fatalf("again = %v", out)
	}
	if e := logged(f.app, activityUpdateMode); len(e) != 1 || e[0].Detail != "notify" || e[0].By != "Driver" {
		t.Fatalf("activity = %+v", e)
	}
	f.refuse = map[string]any{"error_code": "internal_error"}
	f.refused(t, ai, map[string]any{"action": "updates", "mode": "off"}, "setting_not_saved")
	if e := logged(f.app, activityUpdateMode); len(e) != 1 {
		t.Fatal("a change that did not happen is in the log")
	}
}

func TestSettingsNeedControlAndNoPause(t *testing.T) {
	f := newSettingFixture(t)
	args := map[string]any{"action": "updates", "mode": "off"}
	f.refused(t, asCaller(readCaller), args, "insufficient_scope")
	f.refused(t, asCaller(rpcCaller{ClientID: "legacy"}), args, "insufficient_scope")
	f.refused(t, context.Background(), args, "insufficient_scope")
	f.app.setPaused(true)
	f.refused(t, asCaller(fullCaller), args, "paused")
	if len(f.seen()) != 0 || f.mode != "auto" {
		t.Fatal("a refused call reached the app")
	}
}

func TestSettingsArgumentsAreChecked(t *testing.T) {
	f := newSettingFixture(t)
	for _, args := range []map[string]any{
		{}, {"action": "nope"}, {"action": "get", "name": "x"}, {"action": "script", "name": "x"},
		{"action": "script", "enabled": true}, {"action": "script", "name": "x", "enabled": "yes"},
		{"action": "script", "name": "../x", "enabled": true}, {"action": "updates"}, {"action": "updates", "mode": "always"},
		{"action": "updates", "mode": 1.0}, {"action": "relay_try"}, {"action": "relay_try", "relay": ""},
		{"action": "relay_try", "relay": " "}, {"action": "relay_try", "relay": "https://relay.example.com"},
		{"action": "relay_try", "relay": "10.0.0.1:443"}, {"action": "relay_try", "relay": "relay.example.com:0"},
		{"action": "relay_try", "relay": 5.0}, {"action": "relay_confirm", "relay": "relay.example.com:443"},
		{"action": "switch", "name": "guard_apps", "enabled": false}, {"action": "switch", "name": "paused", "enabled": false},
		{"action": "switch", "name": "ai_updates"}, {"action": "switch", "name": "ai_updates", "enabled": "off"},
		{"action": "guard", "enabled": false}, {"action": "get", "guard_apps": ""},
	} {
		f.refused(t, asCaller(fullCaller), args, "invalid_args")
	}
}

// A phone that takes no updates through its hub does not let the hub change
// how it updates.
func TestTheHubNeedsItsUpdateSwitchForTheMode(t *testing.T) {
	f := newHubFixture(t, true)
	f.target.hubUpdates.Store(false)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_settings", map[string]any{"action": "updates", "mode": "off", "device": "mp1"})
	if !isErr || !strings.Contains(text, "hub_cannot_update") {
		t.Fatalf("got %s", text)
	}
}

func TestAScriptSwitchThatCannotBeSavedChangesNothing(t *testing.T) {
	f := newSettingFixture(t)
	f.app.scripts.readOnly = true
	was := f.app.recipeOn("notification_summary")
	f.refused(t, asCaller(fullCaller), map[string]any{"action": "script", "name": "notification_summary", "enabled": !was}, "setting_not_saved")
	if f.app.recipeOn("notification_summary") != was || len(f.seen()) != 0 {
		t.Fatal("it changed, or the phone was told so")
	}
	if _, err := os.Stat(f.app.scripts.path); err == nil {
		t.Fatal("written")
	}
}

// What AIs may do is made stricter by an AI, never looser.
func TestAnAIOnlyTightensWhatAIsMayDo(t *testing.T) {
	f := newSettingFixture(t)
	ai := asCaller(fullCaller)
	f.app.setAgentConnections(true)
	for name, only := range appSwitches {
		for _, on := range []bool{true, false} {
			value := map[bool]string{true: "on", false: "off"}[on]
			n := len(f.seen())
			args := map[string]any{"action": "switch", "name": name, "enabled": on}
			if only != "" && only != value {
				f.refused(t, ai, args, "owner_only")
				if len(f.seen()) != n {
					t.Fatalf("%s %s reached the app", name, value)
				}
				continue
			}
			if out := f.must(t, ai, args); out["changed"] != true || out["switch"] != name {
				t.Fatalf("%s %s = %v", name, value, out)
			}
			if got := f.seen()[n].Params; got["setting"] != "switch" || got["name"] != name || got["value"] != value {
				t.Fatalf("the app got %v", got)
			}
			e := logged(f.app, activitySwitch)
			if last := e[0]; last.Detail != name+":"+value || last.By != "Driver" {
				t.Fatalf("activity = %+v", last)
			}
		}
	}
	if f.app.agentConn.Load() || f.app.hubUpdates.Load() {
		t.Fatal("what was switched off still works until the app says so")
	}
	if f.app.setAgentConnections(true); !f.app.agentConn.Load() {
		t.Fatal("the owner cannot switch it on again")
	}
}

// The owner sees by the indicator that an AI is at work: an AI may switch it
// on, never off.
func TestAnAIDoesNotHideThatItIsAtWork(t *testing.T) {
	f := newSettingFixture(t)
	f.refused(t, asCaller(fullCaller), map[string]any{"action": "switch", "name": "control_indicator", "enabled": false}, "owner_only")
	if n := len(f.seen()); n != 0 {
		t.Fatal("it reached the app")
	}
	if out := f.must(t, asCaller(fullCaller), map[string]any{"action": "switch", "name": "control_indicator", "enabled": true}); out["enabled"] != true {
		t.Fatalf("on = %v", out)
	}
}

// One step only: an AI that another AI let in reads the settings.
func TestAnAIThatAnAILetInChangesNoSetting(t *testing.T) {
	f := newSettingFixture(t)
	direct, throughHub := fullCaller, fullCaller
	direct.ClientID = "client_letin"
	f.app.state.Clients[direct.ClientID] = OAuthClient{ClientID: direct.ClientID, CreatedAt: 1, ApprovedBy: &approver{ClientID: "client_x", Name: "X"}}
	hubKey, hubHost := relayHostOf(t)
	f.app.state.HubPins = []hubPin{{Name: "sp1", Key: pubText(hubKey), Host: hubHost, Scope: scopeFull}}
	throughHub.HubID, throughHub.ByAI, throughHub.AuthGen = hubKeyID(pubText(hubKey)), true, f.app.authGen.Load()
	for _, c := range []rpcCaller{direct, throughHub} {
		f.must(t, asCaller(c), map[string]any{"action": "get"})
		n := len(f.seen())
		for _, args := range []map[string]any{
			{"action": "script", "name": "job", "enabled": false}, {"action": "updates", "mode": "off"},
			{"action": "switch", "name": "ai_updates", "enabled": false}, {"action": "relay_try", "relay": "relay.two.example:443"},
			{"action": "relay_confirm"}, {"action": "relay_cancel"},
		} {
			f.refused(t, asCaller(c), args, "approved_by_ai")
		}
		if len(f.seen()) != n {
			t.Fatal("a refused change reached the app")
		}
	}
}

// The app knows whether the owner lets AIs update it; its answer is passed on.
func TestUpdatesTheOwnerKeptFromAIs(t *testing.T) {
	f := newSettingFixture(t)
	f.refuse = map[string]any{"ok": false, "error_code": "owner_only"}
	out, isErr := f.call(t, asCaller(fullCaller), map[string]any{"action": "updates", "mode": "auto"})
	if !isErr || out["error_code"] != "owner_only" || out["outcome"] != outcomeNotSent || out["hint"] == nil {
		t.Fatalf("updates = %v", out)
	}
	if e := logged(f.app, activityUpdateMode); len(e) != 0 {
		t.Fatalf("the log says it changed: %+v", e)
	}
}
