package main

import "testing"

func hubNames(t *testing.T, app *App) map[string]any {
	t.Helper()
	code, out := controlCall(t, app, map[string]any{"action": "hub_info"})
	if code != 200 {
		t.Fatalf("hub_info: %d %v", code, out)
	}
	return out
}

// rename: every name for the old one on this phone (its own, a phone it
// reaches, a hub pinned on it) becomes the new one. Keys and addresses stay.
func TestHubRenameOnBothPhones(t *testing.T) {
	f := newHubFixture(t, true)
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
		"key": f.hub.hubPublicKey(), "self": "mp1"}); code != 200 {
		t.Fatal("pin with self")
	}
	// mp1 -> mp2: on the hub (a phone it reaches) and on mp1 (its own name).
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": "mp1", "to": "mp2"}); code != 200 || out["renamed"] != true {
		t.Fatalf("hub rename on hub: %d %v", code, out)
	}
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_rename", "name": "mp1", "to": "mp2"}); code != 200 || out["renamed"] != true {
		t.Fatalf("hub rename on target: %d %v", code, out)
	}
	hub, tgt := hubNames(t, f.hub), hubNames(t, f.target)
	if r := hub["remotes"].([]any)[0].(map[string]any); r["name"] != "mp2" || r["host"] != f.targetHost {
		t.Fatalf("hub remotes = %v", hub["remotes"])
	}
	if tgt["name"] != "mp2" {
		t.Fatalf("target name = %v", tgt["name"])
	}
	// The hub renamed: its own name on the hub, its pin on the target.
	controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": "sp1", "to": "home"})
	controlCall(t, f.target, map[string]any{"action": "hub_rename", "name": "sp1", "to": "home"})
	if hubNames(t, f.hub)["name"] != "home" {
		t.Fatal("hub self name not renamed")
	}
	pins := hubNames(t, f.target)["pins"].([]any)
	if len(pins) != 1 || pins[0].(map[string]any)["name"] != "home" {
		t.Fatalf("pins = %v", pins)
	}
	// The renamed hub still reaches mp2 by name.
	if _, pe := f.hub.resolveDevice("mp2", true, fullCaller); pe != nil {
		t.Fatalf("mp2 not reachable after rename: %v", pe)
	}
}

func TestHubRenameRefusesBadAndTakenNames(t *testing.T) {
	f := newHubFixture(t, true)
	_, otherHost := relayHostOf(t)
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_add", "name": "sp2", "host": otherHost}); code != 200 {
		t.Fatalf("hub_add sp2: %d %v", code, out)
	}
	for _, c := range []struct{ name, to, code string }{
		{"mp1", "Bad Name", "invalid_name"},
		{"mp1", "-x", "invalid_name"},
		{"sp2", "sp1", "name_taken"},
		{"nobody", "x1", "not_found"},
		{"mp1", "x1", "main_phone_prefix"},
		{"mp1", "mp1", "invalid_name"},
	} {
		code, out := controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": c.name, "to": c.to})
		if code == 200 || out["error"] != c.code {
			t.Errorf("rename %s -> %s: %d %v, want %s", c.name, c.to, code, out, c.code)
		}
	}
	if r := hubNames(t, f.hub)["remotes"].([]any)[0].(map[string]any); r["name"] != "mp1" {
		t.Fatalf("a refused rename changed %v", r)
	}
}

func TestHubRenameWaitsOutAPause(t *testing.T) {
	f := newHubFixture(t, true)
	f.hub.setPaused(true)
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": "mp1", "to": "x1"}); code == 200 || out["error"] != "paused" {
		t.Fatalf("rename while paused: %d %v", code, out)
	}
}

// A main phone keeps a main phone's name: mp is what keeps hub updates and
// hub duty off it (isMainPhone, findHub).
func TestHubRenameKeepsTheMainPhonePrefix(t *testing.T) {
	f := newHubFixture(t, true)
	for _, c := range []struct{ name, to string }{{"mp1", "kitchen"}, {"sp1", "mp9"}} {
		code, out := controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": c.name, "to": c.to})
		if code == 200 || out["error"] != "main_phone_prefix" {
			t.Errorf("rename %s -> %s: %d %v", c.name, c.to, code, out)
		}
	}
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_rename", "name": "mp1", "to": "mp2"}); code != 200 {
		t.Fatalf("mp1 -> mp2: %d %v", code, out)
	}
}

// A phone that never learned its own name answers to the default sp1 only by
// default: renaming sp1 there renames the pinned hub, not the phone.
func TestHubRenameLeavesADefaultNameAlone(t *testing.T) {
	f := newHubFixture(t, true) // the target pinned sp1 without self
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_rename", "name": "sp1", "to": "home"}); code != 200 {
		t.Fatalf("rename pinned hub: %d %v", code, out)
	}
	f.target.mu.Lock()
	hub := f.target.state.Hub
	f.target.mu.Unlock()
	if hub != nil && hub.Name != "" {
		t.Fatalf("the target took a name of its own: %q", hub.Name)
	}
	pins := hubNames(t, f.target)["pins"].([]any)
	if pins[0].(map[string]any)["name"] != "home" {
		t.Fatalf("pins = %v", pins)
	}
	// A fresh phone with no hub at all knows nothing to rename.
	fresh := newBridgeApp(t, func(bridgeRequest) any { return map[string]any{} })
	if code, out := controlCall(t, fresh, map[string]any{"action": "hub_rename", "name": "sp1", "to": "home"}); code == 200 || out["error"] != "not_found" {
		t.Fatalf("fresh phone: %d %v", code, out)
	}
}
