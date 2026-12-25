package main

import "testing"

// The tools that manage the phone need control in so many words, and the answer
// is the same for this phone and for one behind the hub.
func TestManagingToolsNeedARecordedControlGrant(t *testing.T) {
	f := newHubFixture(t, true)
	for _, a := range []*App{f.hub, f.target} {
		a.agentConn.Store(true)
	}
	calls := map[string]map[string]any{
		"phone_settings":    {"action": "get"},
		"phone_connections": {"action": "list"},
		"phone_file":        {"action": "cancel", "id": "f0123456789abcdef"},
	}
	for name, args := range calls {
		for _, device := range []string{"", "mp1"} {
			args["device"] = device
			for _, scope := range []string{"", "other", scopeRead} {
				text, isErr := callTool(t, f.hub, asCaller(rpcCaller{ClientID: "ai", Scope: scope}), name, args)
				if !isErr || decode(t, text)["error_code"] != "insufficient_scope" {
					t.Errorf("%s on %q with scope %q: %s", name, device, scope, text)
				}
			}
			if text, isErr := callTool(t, f.hub, asCaller(fullCaller), name, args); isErr && decode(t, text)["error_code"] != "transfer_not_found" {
				t.Errorf("%s on %q with control: %s", name, device, text)
			}
		}
	}
}
