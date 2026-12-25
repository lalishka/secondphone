package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type bridgeRequest struct {
	Action     string         `json:"action"`
	Params     map[string]any `json:"params"`
	DeadlineMs int            `json:"deadline_ms"`
	CallerName string         `json:"caller_name,omitempty"`
	CallerID   string         `json:"caller_id,omitempty"`
	ScreenTurn float64        `json:"screen_turn,omitempty"`
	LeaseTTLMs int64          `json:"lease_ttl_ms,omitempty"`
}

// linkedBridge serves h as the phone bridge behind the local link, the way
// the Android app does: h sees the request tsfunnel meant and its answer is
// sealed on the way back.
func linkedBridge(secret string, h http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(newLocalLink(secret).handler(h))
}

// rawBridge is a bridge that proves it holds the link secret and then
// answers the sealed request with h, unsealed, however h likes.
func rawBridge(secret string, h http.HandlerFunc) *httptest.Server {
	link := newLocalLink(secret)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == linkHelloPath {
			link.accept(w, r)
			return
		}
		h(w, r)
	}))
}

// newBridgeApp returns an App whose phone bridge is the given handler. The
// handler's return value becomes the RPC result.
func newBridgeApp(t *testing.T, handle func(req bridgeRequest) any) *App {
	t.Helper()
	bridge := linkedBridge("secret", func(w http.ResponseWriter, r *http.Request) {
		var req bridgeRequest
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": handle(req)})
	})
	t.Cleanup(bridge.Close)
	return newApp(t.TempDir(), bridge.URL, "secret")
}

// callTool runs tools/call and returns the result's text blocks and isError.
func callTool(t *testing.T, app *App, ctx context.Context, name string, args map[string]any) (string, bool) {
	t.Helper()
	resp := app.handleRPC(ctx, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no result in %v", name, resp)
	}
	isError, _ := result["isError"].(bool)
	var texts []string
	for _, c := range result["content"].([]map[string]any) {
		if c["type"] == "text" {
			texts = append(texts, c["text"].(string))
		}
	}
	return strings.Join(texts, "\n"), isError
}

func decode(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, text)
	}
	return m
}

// A request that never reached the phone is not_sent; once it may have, the
// outcome is unknown.
func TestTransportErrorsMapToOutcomes(t *testing.T) {
	refused := func(t *testing.T) *App {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close() // nothing listens here any more
		return newApp(t.TempDir(), "http://"+addr+"/rpc", "secret")
	}
	hanging := func(t *testing.T) *App {
		release := make(chan struct{})
		bridge := linkedBridge("secret", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		t.Cleanup(func() { close(release); bridge.Close() })
		app := newApp(t.TempDir(), bridge.URL, "secret")
		app.httpClient = &http.Client{Timeout: 150 * time.Millisecond}
		return app
	}
	dropping := func(t *testing.T) *App {
		bridge := rawBridge("secret", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close() // read the request, then hang up without answering
			}
		})
		t.Cleanup(bridge.Close)
		return newApp(t.TempDir(), bridge.URL, "secret")
	}
	garbled := func(t *testing.T) *App {
		bridge := rawBridge("secret", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>not json"))
		})
		t.Cleanup(bridge.Close)
		return newApp(t.TempDir(), bridge.URL, "secret")
	}
	notJSON := func(t *testing.T) *App {
		bridge := linkedBridge("secret", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>not json"))
		})
		t.Cleanup(bridge.Close)
		return newApp(t.TempDir(), bridge.URL, "secret")
	}
	// Another app that took the bridge's port answers everything with 200.
	impostor := func(t *testing.T) *App {
		bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if r.URL.Path != linkHelloPath || len(body) != 0 {
				t.Errorf("an unverified listener was sent %s with a %d-byte body", r.URL.Path, len(body))
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"code":"000000"}}`))
		}))
		t.Cleanup(bridge.Close)
		return newApp(t.TempDir(), bridge.URL, "secret")
	}

	cases := []struct {
		name    string
		app     func(*testing.T) *App
		outcome string
		code    string
	}{
		{"connection refused", refused, outcomeNotSent, "bridge_unreachable"},
		{"timeout", hanging, outcomeUnknown, "bridge_timeout"},
		{"connection dropped", dropping, outcomeUnknown, "bridge_interrupted"},
		{"unsealed answer", garbled, outcomeUnknown, "bridge_bad_response"},
		{"sealed answer that is not JSON", notJSON, outcomeUnknown, "bridge_bad_response"},
		{"listener without the link secret", impostor, outcomeNotSent, "bridge_unverified"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, isError := callTool(t, tc.app(t), context.Background(), "phone_click", map[string]any{"text": "OK"})
			m := decode(t, text)
			if !isError {
				t.Error("a transport failure must be a tool error")
			}
			if m["outcome"] != tc.outcome || m["error_code"] != tc.code {
				t.Errorf("got outcome=%v error_code=%v, want %s / %s\n%s", m["outcome"], m["error_code"], tc.outcome, tc.code, text)
			}
			if hint, _ := m["hint"].(string); hint == "" {
				t.Error("a transport failure should say what to do next")
			}
		})
	}

	t.Run("request cancelled", func(t *testing.T) {
		app := hanging(t)
		app.httpClient = &http.Client{Timeout: 5 * time.Second}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		text, _ := callTool(t, app, ctx, "phone_type", map[string]any{"text": "hi"})
		m := decode(t, text)
		if m["outcome"] != outcomeUnknown || m["error_code"] != "request_cancelled" {
			t.Errorf("got outcome=%v error_code=%v, want unknown / request_cancelled", m["outcome"], m["error_code"])
		}
	})

	t.Run("read-only tool has no outcome", func(t *testing.T) {
		text, isError := callTool(t, refused(t), context.Background(), "phone_get_tree", nil)
		m := decode(t, text)
		if !isError || m["error_code"] != "bridge_unreachable" {
			t.Errorf("got isError=%v error_code=%v", isError, m["error_code"])
		}
		if _, has := m["outcome"]; has {
			t.Errorf("a read-only tool delivers nothing, so it has no outcome: %s", text)
		}
	})
}

func screenFixture(format string) map[string]any {
	sc := map[string]any{
		"format":      format,
		"package":     "com.android.settings",
		"screen_on":   true,
		"is_locked":   false,
		"ime_visible": false,
		"truncated":   false,
		"node_count":  2,
		"windows": []any{
			map[string]any{"type": "app", "package": "com.android.settings", "title": "Settings", "bounds": []int{0, 0, 1080, 2400}, "active": true},
			map[string]any{"type": "system", "package": "com.android.systemui", "bounds": []int{0, 0, 1080, 90}},
		},
	}
	if format == "json" {
		sc["nodes"] = []any{map[string]any{"node_id": 7001, "class": "TextView", "text": "Wi-Fi", "bounds": []int{0, 300, 1080, 450}}}
	} else {
		sc["tree"] = "[7001] LinearLayout \"Wi-Fi | Home\" click [0,300,1080,450]\n[7002] RecyclerView #list scroll [0,200,1080,2400]"
	}
	return sc
}

func TestCompactScreenIsLinePerNode(t *testing.T) {
	app := newBridgeApp(t, func(req bridgeRequest) any {
		if req.Action == "get_tree" {
			return map[string]any{"screen": screenFixture("compact")}
		}
		return map[string]any{"outcome": "sent", "window_changed": true, "app_changed": false, "screen": screenFixture("compact")}
	})

	tree, _ := callTool(t, app, context.Background(), "phone_get_tree", nil)
	lines := strings.Split(tree, "\n")
	want := []string{
		"screen: package=com.android.settings screen_on=true is_locked=false ime_visible=false truncated=false nodes=2",
		`windows: app com.android.settings "Settings" [0,0,1080,2400] active | system com.android.systemui [0,0,1080,90]`,
		`[7001] LinearLayout "Wi-Fi | Home" click [0,300,1080,450]`,
		"[7002] RecyclerView #list scroll [0,200,1080,2400]",
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want), tree)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, lines[i], want[i])
		}
	}

	// An input tool leads with its verdict, then the same screen block.
	click, _ := callTool(t, app, context.Background(), "phone_click", map[string]any{"text": "Wi-Fi"})
	clickLines := strings.Split(click, "\n")
	if clickLines[0] != `{"outcome":"sent","app_changed":false,"window_changed":true}` {
		t.Errorf("verdict line = %s", clickLines[0])
	}
	if strings.Join(clickLines[1:], "\n") != tree {
		t.Errorf("screen block differs from phone_get_tree:\n%s", click)
	}
}

func TestScreenshotKeepsImageAndCompactMeta(t *testing.T) {
	app := newBridgeApp(t, func(req bridgeRequest) any {
		return map[string]any{
			"mime_type": "image/jpeg", "base64": "QUJD",
			"screen_width": 1080, "screen_height": 2400, "image_width": 540, "image_height": 1200,
			"masked_protected": 1,
		}
	})
	resp := app.handleRPC(context.Background(), map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "phone_screenshot"},
	})
	content := resp["result"].(map[string]any)["content"].([]map[string]any)
	if len(content) != 2 || content[0]["type"] != "image" || content[0]["data"] != "QUJD" {
		t.Fatalf("unexpected content: %v", content)
	}
	meta, _ := content[1]["text"].(string)
	if strings.Contains(meta, "\n") || decode(t, meta)["screen_width"] != float64(1080) {
		t.Errorf("meta should be compact JSON with the screen size: %q", meta)
	}
	if note, _ := decode(t, meta)["note"].(string); decode(t, meta)["masked_protected"] != float64(1) || !strings.Contains(note, "black") {
		t.Errorf("a blacked-out handle must be told: %q", meta)
	}
}

func TestServerVersion(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(serverVersion) {
		t.Fatalf("serverVersion = %q, want X.Y.Z semver", serverVersion)
	}
	app := newApp(t.TempDir(), "http://127.0.0.1:1/rpc", "secret")
	resp := app.handleRPC(context.Background(), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	info := resp["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != "secondphone" || info["version"] != serverVersion {
		t.Errorf("serverInfo = %v, want droidpod %s", info, serverVersion)
	}

	manifest, err := os.ReadFile(filepath.Join("..", "android-app", "AndroidManifest.xml"))
	if err != nil {
		t.Fatalf("read AndroidManifest.xml: %v", err)
	}
	m := regexp.MustCompile(`android:versionName="([^"]+)"`).FindSubmatch(manifest)
	var manifestVersion string
	if len(m) == 2 {
		manifestVersion = string(m[1])
	}
	if manifestVersion != serverVersion {
		t.Errorf("AndroidManifest.xml versionName = %q, want %s", manifestVersion, serverVersion)
	}

	rawRegistry, err := os.ReadFile(filepath.Join("..", "server.json"))
	if err != nil {
		t.Fatalf("read server.json: %v", err)
	}
	var registry struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rawRegistry, &registry); err != nil {
		t.Fatalf("parse server.json: %v", err)
	}
	if registry.Version != serverVersion {
		t.Errorf("server.json version = %q, want %s", registry.Version, serverVersion)
	}
}

// A JSON-RPC notification (no "id", or any "notifications/..." method) gets
// no answer at all, so the HTTP layer replies 202 with an empty body. An
// error with "id": null breaks strict MCP clients.
func TestNotificationsGetNoAnswer(t *testing.T) {
	called := false
	app := newBridgeApp(t, func(req bridgeRequest) any {
		called = true
		return map[string]any{"ok": true}
	})
	for _, msg := range []map[string]any{
		{"jsonrpc": "2.0", "method": "notifications/roots/list_changed"},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 3}},
		{"jsonrpc": "2.0", "method": "notifications/progress", "id": nil},
		{"jsonrpc": "2.0", "method": "something/unknown"},
		{"jsonrpc": "2.0", "method": "tools/call", "params": map[string]any{"name": "phone_status"}},
	} {
		if resp := app.handleRPC(context.Background(), msg); resp != nil {
			t.Errorf("%v: answered %v, want no answer", msg["method"], resp)
		}
	}
	if called {
		t.Error("a tools/call sent as a notification reached the phone")
	}
	// A request with an id still gets its error.
	resp := app.handleRPC(context.Background(), map[string]any{"jsonrpc": "2.0", "id": 7, "method": "something/unknown"})
	if resp == nil || resp["error"] == nil || resp["id"] != 7 {
		t.Errorf("unknown method with an id: %v, want a -32601 error", resp)
	}
}

func TestImageGesturesForwardCaptureID(t *testing.T) {
	app := newBridgeApp(t, func(req bridgeRequest) any {
		if req.Params["coord_space"] != "screenshot" || req.Params["screenshot_id"] != "image-2" {
			t.Errorf("missing image reference: %v", req)
		}
		return map[string]any{"outcome": outcomeNotSent, "error_code": "stale_screenshot"}
	})
	for tool, args := range map[string]map[string]any{
		"phone_click":  {"x": 450, "y": 170},
		"phone_scroll": {"x1": 194, "y1": 941, "x2": 358, "y2": 941},
		"phone_drag":   {"x1": 100, "y1": 200, "x2": 300, "y2": 400},
		"phone_pinch":  {"scale": 2.0, "center_x": 360, "center_y": 800},
	} {
		args["coord_space"], args["screenshot_id"] = "screenshot", "image-2"
		body, _ := callTool(t, app, context.Background(), tool, args)
		if !strings.Contains(body, "stale_screenshot") || !strings.Contains(body, "phone_screenshot") {
			t.Errorf("%s: %s", tool, body)
		}
	}
}

func TestClickCaptureFailureNeverRetriesOrReclassifiesClick(t *testing.T) {
	for _, code := range []string{"blocked_app", "protected_ui", "blocked_notification", "unsupported", "screenshot_failed", "paused", "revoked", "malformed"} {
		t.Run(code, func(t *testing.T) {
			var app *App
			b := &scriptBridge{}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			app = newBridgeApp(t, func(req bridgeRequest) any {
				b.record(req)
				if req.Action == "click" {
					return map[string]any{"outcome": outcomeSent, "method": "gesture_xy", "screen": compactScreen("old tree")}
				}
				switch code {
				case "paused":
					app.setPaused(true)
				case "revoked":
					cancel(errAccessRevoked)
				case "malformed":
					return map[string]any{}
				default:
					return map[string]any{"error_code": code, "outcome": outcomeNotSent, "base64": "SECRET"}
				}
				return map[string]any{"base64": "SECRET", "screenshot_id": "private"}
			})
			body, bad := callTool(t, app, ctx, "phone_click", map[string]any{"x": 5, "y": 10, "return_screenshot": true})
			out := decode(t, strings.SplitN(body, "\n", 2)[0])
			want := code
			if code == "malformed" {
				want = "screenshot_failed"
			}
			if bad || out["outcome"] != outcomeSent || out["screenshot_error"] != want || out["screenshot"] != nil || strings.Contains(body, "SECRET") ||
				!strings.Contains(body, "Do not repeat") || strings.Join(b.list(), ",") != "click,screenshot" {
				t.Fatalf("result: %v, calls: %v", body, b.list())
			}
			if (code == "paused" || code == "revoked") && strings.Contains(body, "old tree") {
				t.Fatal(body)
			}
		})
	}
}
