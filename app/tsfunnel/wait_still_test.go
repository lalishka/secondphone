package main

import (
	"context"
	"strings"
	"testing"
)

func TestScreenshotWaitStill(t *testing.T) {
	var seen []bridgeRequest
	app := newBridgeApp(t, func(req bridgeRequest) any {
		seen = append(seen, req)
		return map[string]any{"base64": "QUJD", "image_width": 720, "settled": false, "waited_ms": 5010, "frames": 13, "changed_percent": 2.5}
	})
	shot := func(args map[string]any) map[string]any {
		resp := app.handleRPC(context.Background(), map[string]any{"id": 1, "method": "tools/call",
			"params": map[string]any{"name": "phone_screenshot", "arguments": args}})
		return resp["result"].(map[string]any)
	}
	res := shot(map[string]any{"wait_still": map[string]any{"timeout_ms": 5000, "tolerance": 0.5,
		"region": map[string]any{"x": 0, "y": 0.5, "width": 1, "height": 0.5}}})
	content := res["content"].([]map[string]any)
	meta := decode(t, content[1]["text"].(string))
	if content[0]["data"] != "QUJD" || res["isError"] == true || meta["settled"] != false ||
		meta["waited_ms"] != float64(5010) || meta["changed_percent"] != 2.5 {
		t.Fatalf("running out of time is an answer with a picture: %v", res)
	}
	if note := meta["note"].(string); !strings.Contains(note, "still changing") {
		t.Errorf("note does not say so: %s", note)
	}
	if ws, _ := seen[0].Params["wait_still"].(map[string]any); ws["tolerance"] != 0.5 {
		t.Errorf("not passed on: %v", seen[0].Params)
	}

	n := len(seen)
	for _, bad := range []any{true, map[string]any{"timeout": 1}, map[string]any{"quiet_ms": "1"},
		map[string]any{"timeout_ms": -1}, map[string]any{"tolerance": 101}, map[string]any{"region": 1},
		map[string]any{"region": map[string]any{"x": 0, "y": 0, "width": 1}},
		map[string]any{"region": map[string]any{"x": 0.5, "y": 0, "width": 0.6, "height": 1}},
		map[string]any{"region": map[string]any{"x": 0, "y": 0, "width": 100, "height": 100}}} {
		if text := shot(map[string]any{"wait_still": bad})["content"].([]map[string]any)[0]["text"].(string); !strings.Contains(text, "invalid_args") {
			t.Errorf("%v accepted: %s", bad, text)
		}
	}
	if len(seen) != n {
		t.Errorf("a bad request reached the phone")
	}
}

func TestScriptWaitStill(t *testing.T) {
	var seen []bridgeRequest
	app, _ := newScriptApp(t, func(req bridgeRequest) any {
		seen = append(seen, req)
		return map[string]any{"settled": len(seen) == 1, "waited_ms": 900, "frames": 3, "changed_percent": 0}
	})
	out := runTestScript(t, app, fullCaller, `
		var a = waitStill(), b = waitStill({timeout_ms: 2000, region: {x: 0, y: 0, width: 1, height: 0.5}});
		var bad = ""; try { waitStill({tolerance: -1}); } catch (e) { bad = e.code; }
		return [a.settled, b.settled, b.waited_ms, bad];
	`, nil)
	if out["ok"] != true || out["mutating_calls"] != float64(0) {
		t.Fatalf("script failed: %v", out)
	}
	got := out["result"].([]any)
	if got[0] != true || got[1] != false || got[3] != "invalid_args" {
		t.Fatalf("result %v", got)
	}
	if len(seen) != 2 || seen[0].Action != "wait_still" || seen[1].Params["timeout_ms"] != float64(2000) {
		t.Fatalf("calls %v", seen)
	}
}
