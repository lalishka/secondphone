package main

import (
	"strings"
	"testing"
)

// phone_restore_access goes to the app without the screen lease, takes no
// argument that could name a setting, and its refusals say what to do.
func TestRestoreAccess(t *testing.T) {
	var got []bridgeRequest
	answer := map[string]any{"outcome": outcomeSent, "accessibility": "restored", "notification_access": "on"}
	app := newBridgeApp(t, func(req bridgeRequest) any {
		got = append(got, req)
		return answer
	})
	ctx := clientContext("driver", scopeFull)

	for _, args := range []map[string]any{
		{"key": "adb_enabled", "value": "1"}, {"service": "com.example/.Evil"}, {"force": true},
	} {
		if text, isErr := callTool(t, app, ctx, "phone_restore_access", args); !isErr || !strings.Contains(text, "invalid_args") {
			t.Errorf("phone_restore_access(%v) = %s, want invalid_args", args, text)
		}
	}
	if len(got) != 0 {
		t.Fatalf("a call with arguments reached the phone: %v", got)
	}

	text, isErr := callTool(t, app, ctx, "phone_restore_access", nil)
	if isErr || decode(t, text)["accessibility"] != "restored" {
		t.Fatalf("phone_restore_access = %s (isError=%v)", text, isErr)
	}
	if len(got) != 1 || got[0].Action != "restore_access" || len(got[0].Params) != 0 {
		t.Fatalf("the app was sent %+v", got)
	}

	for code, want := range map[string]string{
		"accessibility_off_by_owner": "stopped SecondPhone, so leave it",
		"accessibility_off_unknown":  "Do not retry",
		"restore_permission_missing": "secondphone doctor",
	} {
		answer = map[string]any{"outcome": outcomeNotSent, "error_code": code, "error": "x"}
		text, isErr = callTool(t, app, ctx, "phone_restore_access", nil)
		if hint := optString(decode(t, text), "hint"); !isErr || !strings.Contains(hint, want) {
			t.Errorf("%s: isError=%v hint %q, want %q in it", code, isErr, hint, want)
		}
		if last := app.activity.list()[0]; last.Tool != "phone_restore_access" || last.ErrorCode != code {
			t.Errorf("%s: activity log has %+v", code, last)
		}
	}
}
