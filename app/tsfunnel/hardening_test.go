package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------- open_url

func TestOpenURLToOwnHostIsRefused(t *testing.T) {
	app, b := newScriptApp(t, nil)
	app.publicBase = "https://phone.example.ts.net"
	for _, u := range []string{
		"https://phone.example.ts.net/manage",
		"HTTPS://PHONE.Example.TS.NET:443/approve/ap_x",
		"https://phone.example.ts.net./oauth/authorize",
		"http://user@phone.example.ts.net/manage",
		"phone.example.ts.net/manage",
		"//phone.example.ts.net/manage",
		"https:\\\\phone.example.ts.net\\manage",
		" https://phone.exa\tmple.ts.net/manage ",
	} {
		if !app.isSelfHostURL(u) {
			t.Errorf("%q was not recognised as DroidPod's own host", u)
		}
		out, isError := callScriptTool(t, app, fullCaller, "phone_open_url", map[string]any{"url": u})
		if !isError || out["error_code"] != "protected_ui" || out["outcome"] != outcomeNotSent {
			t.Errorf("open_url %q = %v", u, out)
		}
	}
	for _, u := range []string{"https://example.com/phone.example.ts.net", "https://phone.example.ts.net.evil.com/", "https://other.ts.net/"} {
		if app.isSelfHostURL(u) {
			t.Errorf("%q taken for DroidPod's own host", u)
		}
	}
	if n := b.count("open_url"); n != 0 {
		t.Fatalf("the phone was asked to open its own pages %d times", n)
	}
	// A script is stopped the same way, and cannot catch it.
	out := runTestScript(t, app, fullCaller, `try { openUrl("https://phone.example.ts.net/manage"); } catch (e) {} click("x"); return 1;`, nil)
	if out["error_code"] != "protected_ui" || out["ok"] != false || b.count("click") != 0 || b.count("open_url") != 0 {
		t.Errorf("script openUrl to own host = %v (bridge %v)", out, b.list())
	}
	// Other hosts still go through.
	if out, isError := callScriptTool(t, app, fullCaller, "phone_open_url", map[string]any{"url": "https://example.com/"}); isError {
		t.Errorf("open_url example.com = %v", out)
	}
}

// ---------------------------------------------------------------- revocation

// tokenFor files a token for clientID and returns it.
func tokenFor(app *App, clientID string) string {
	tok := "tok_" + clientID
	app.mu.Lock()
	app.state.Clients[clientID] = OAuthClient{ClientID: clientID, ClientName: clientID}
	app.state.Tokens[tokenHash(tok)] = TokenRecord{ClientID: clientID, Scope: scopeFull, ExpiresAt: app.now().Add(time.Hour).UnixMilli()}
	app.mu.Unlock()
	return tok
}

func postMCPBody(t *testing.T, srv *httptest.Server, tok string, body any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func scriptCall(id int, code string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": "phone_script", "arguments": map[string]any{"code": code, "timeout_ms": 20000}}}
}

func statusCall(id int) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": "phone_status", "arguments": map[string]any{}}}
}

func resultText(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	res, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", resp)
	}
	content := res["content"].([]any)
	return decode(t, content[0].(map[string]any)["text"].(string))
}

// An in-flight script stops where it stands on Revoke All and on Revoke of
// its own client, and no further step reaches the phone.
func TestRevokeStopsInFlightScript(t *testing.T) {
	for _, mode := range []string{"all", "client"} {
		t.Run(mode, func(t *testing.T) {
			var app *App
			var once sync.Once
			app, b := newScriptApp(t, func(req bridgeRequest) any {
				if req.Action == "status" {
					// The owner taps Revoke while the first step is out.
					once.Do(func() {
						if mode == "all" {
							app.revokeAll()
						} else {
							app.revokeClient("client_a")
						}
					})
				}
				return nil
			})
			srv := httptest.NewServer(app)
			t.Cleanup(srv.Close)
			tok := tokenFor(app, "client_a")
			start := time.Now()
			status, raw := postMCPBody(t, srv, tok, scriptCall(1, `status(); try { status(); } catch (e) {} click("x"); sleep(5000); return 1;`))
			if status != http.StatusOK {
				t.Fatalf("status %d: %s", status, raw)
			}
			var resp map[string]any
			json.Unmarshal(raw, &resp)
			out := resultText(t, resp)
			if out["error_code"] != "revoked" || out["ok"] != false {
				t.Errorf("script after revoke = %v", out)
			}
			if n := len(b.list()); n != 1 {
				t.Errorf("the phone saw %d steps after revoke, want 1: %v", n, b.list())
			}
			if time.Since(start) > 4*time.Second {
				t.Error("the script was not stopped promptly")
			}
		})
	}
}

// A script already sleeping when the owner revokes is cancelled at once.
func TestRevokeCancelsSleepingScript(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	other := rpcCaller{ClientID: "client_b", Scope: scopeFull}
	done := make(chan map[string]any, 2)
	run := func(c rpcCaller) {
		text, _ := callTool(t, app, withCaller(context.Background(), c), "phone_script",
			map[string]any{"code": "sleep(4000); sleep(4000); return 1;", "timeout_ms": 20000})
		done <- decode(t, text)
	}
	app.lease = nil // two clients' scripts at once
	go run(rpcCaller{ClientID: "client_a", Scope: scopeFull})
	go run(other)
	deadline := time.Now().Add(2 * time.Second)
	for {
		app.runsMu.Lock()
		n := len(app.runs)
		app.runsMu.Unlock()
		if n == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	app.revokeClient("client_a")
	out := <-done
	if out["error_code"] != "revoked" || time.Since(start) > 2*time.Second {
		t.Errorf("revoked client's script = %v after %s", out, time.Since(start))
	}
	// The other client's script is not touched by Revoke on client_a.
	select {
	case o := <-done:
		t.Errorf("another client's script ended early: %v", o)
	case <-time.After(300 * time.Millisecond):
	}
	app.revokeAll()
	if o := <-done; o["error_code"] != "revoked" {
		t.Errorf("after Revoke All = %v", o)
	}
}

// A batch re-checks the token before every item.
func TestBatchStopsAfterRevoke(t *testing.T) {
	var app *App
	var once sync.Once
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		once.Do(func() { app.revokeClient("client_a") })
		return nil
	})
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	tok := tokenFor(app, "client_a")
	status, raw := postMCPBody(t, srv, tok, []any{statusCall(1), statusCall(2), statusCall(3)})
	if status != http.StatusOK {
		t.Fatalf("batch: %d %s", status, raw)
	}
	var resps []map[string]any
	if err := json.Unmarshal(raw, &resps); err != nil || len(resps) != 3 {
		t.Fatalf("batch answer: %s", raw)
	}
	for _, r := range resps[1:] {
		if e, _ := r["error"].(map[string]any); e == nil || e["code"] != float64(-32001) {
			t.Errorf("item after revoke = %v", r)
		}
	}
	if n := b.count("status"); n != 1 {
		t.Errorf("the phone saw %d calls, want 1", n)
	}
	// A revoked token is refused outright afterwards.
	if status, _ := postMCPBody(t, srv, tok, statusCall(9)); status != http.StatusUnauthorized {
		t.Errorf("revoked token: %d", status)
	}
}

func TestCallerRevokedTracksTokenAndGeneration(t *testing.T) {
	app, _, _ := newTestApp(t)
	tok := tokenFor(app, "client_a")
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	c, ok := app.authenticateBearer(r)
	if !ok || app.callerRevoked(c) {
		t.Fatal("fresh caller is revoked")
	}
	app.revokeClient("client_a")
	if !app.callerRevoked(c) {
		t.Error("caller survives Revoke of its client")
	}
	tok = tokenFor(app, "client_a")
	r.Header.Set("Authorization", "Bearer "+tok)
	c, _ = app.authenticateBearer(r)
	app.revokeAll()
	tokenFor(app, "client_a") // even if the same token came back
	if !app.callerRevoked(c) {
		t.Error("caller survives Revoke All")
	}
	if app.callerRevoked(rpcCaller{ClientID: "internal"}) {
		t.Error("a caller without a token counts as revoked")
	}
}

// blockingBody signals when the handler starts reading the body and then
// waits for release before handing it over.
type blockingBody struct {
	started chan struct{}
	release chan struct{}
	data    *strings.Reader
	once    sync.Once
}

func (b *blockingBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started); <-b.release })
	return b.data.Read(p)
}
func (b *blockingBody) Close() error { return nil }

// ---------------------------------------------------------------- policy

// ---------------------------------------------------------------- engine

func TestScriptResultConversionIsBounded(t *testing.T) {
	app, b := newScriptApp(t, nil)
	cases := map[string]string{
		"sparse array": "var a = []; a[1e7] = 1; return a;",
		"wide array":   "var a = []; for (var i = 0; i < 5000; i++) a.push(i); return a;",
		"deep object":  "var o = {}; var c = o; for (var i = 0; i < 40; i++) { c.n = {}; c = c.n; } return o;",
		"long string":  "return 'x'.repeat(70000);",
		"cycle":        "var o = {}; o.self = o; return o;",
		"many bytes":   "var a = []; for (var i = 0; i < 100; i++) a.push('y'.repeat(4000)); return a;",
	}
	for name, code := range cases {
		start := time.Now()
		out := runTestScript(t, app, fullCaller, code, nil)
		if out["result"] != nil || out["result_truncated"] != true {
			t.Errorf("%s: result = %.200v truncated = %v", name, out["result"], out["result_truncated"])
		}
		if time.Since(start) > 3*time.Second {
			t.Errorf("%s took %s", name, time.Since(start))
		}
	}
	// A sparse array handed to log or to a phone function is not expanded.
	out := runTestScript(t, app, fullCaller, "var a = []; a[1e7] = 1; log(a); try { click({text: 'x', junk: a}); } catch (e) { output('code', e.code); } return 1;", nil)
	if out["ok"] != true || out["outputs"].(map[string]any)["code"] != "invalid_args" || b.count("click") != 0 {
		t.Errorf("sparse array as log/options = %v", out)
	}
	if logs, _ := out["logs"].([]any); len(logs) != 1 || !strings.Contains(logs[0].(string), "too large") {
		t.Errorf("logs = %v", out["logs"])
	}
	// Ordinary values come out as JSON would have them.
	out = runTestScript(t, app, fullCaller, "return {a: [1, 'two', null, undefined, function(){}], d: new Date(0), u: undefined, n: NaN};", nil)
	res, _ := json.Marshal(out["result"])
	if string(res) != `{"a":[1,"two",null,null,null],"d":"1970-01-01T00:00:00.000Z","n":null}` {
		t.Errorf("result = %s", res)
	}
}

func TestScriptRegexpIsTimeBounded(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	start := time.Now()
	out := runTestScript(t, app, fullCaller, `
		var caught = '';
		try { /(a+)+$/.test('a'.repeat(40) + 'b'); } catch (e) { caught = e.name; }
		try { /^(\w+\s?)*$/.test('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!'); } catch (e) { caught += ',' + e.name; }
		return caught;`, nil)
	if time.Since(start) > 4*time.Second {
		t.Errorf("catastrophic regexps took %s", time.Since(start))
	}
	if out["ok"] != true || !strings.Contains(fmt.Sprint(out["result"]), "RangeError") {
		t.Errorf("result = %v", out)
	}
}

// A guard refusal nested in a step's answer ends the script like a
// top-level error_code, and a catch cannot stop it.
func TestScriptStopsOnNestedGuardErrors(t *testing.T) {
	answers := map[string]map[string]any{
		"screen.error":       {"outcome": outcomeSent, "screen": map[string]any{"error": "blocked_app"}},
		"screen.error_code":  {"outcome": outcomeSent, "screen": map[string]any{"error_code": "protected_ui"}},
		"stopped_by":         {"outcome": outcomeSent, "items": []any{}, "stopped_by": "blocked_app"},
		"stopped_by paused":  {"outcome": outcomeSent, "items": []any{}, "stopped_by": "paused"},
		"stopped_by unknown": {"outcome": outcomeSent, "stopped_by": outcomeUnknown},
		"screen_skipped":     {"outcome": outcomeSent, "items": []any{}, "screen_skipped": "blocked_app"},
	}
	for name, ans := range answers {
		t.Run(name, func(t *testing.T) {
			app, b := newScriptApp(t, func(req bridgeRequest) any {
				if req.Action == "scroll" {
					return ans
				}
				return nil
			})
			out := runTestScript(t, app, fullCaller, `try { scroll('down'); } catch (e) {} click('after'); return 1;`, nil)
			if out["ok"] != false || b.count("click") != 0 {
				t.Fatalf("script went on after %s: %v", name, out)
			}
			want := map[string]string{"screen.error": "blocked_app", "screen.error_code": "protected_ui",
				"stopped_by": "blocked_app", "stopped_by paused": "paused", "stopped_by unknown": "outcome_unknown",
				"screen_skipped": "blocked_app"}[name]
			if out["error_code"] != want {
				t.Errorf("error_code = %v, want %s", out["error_code"], want)
			}
			if name == "stopped_by unknown" && out["outcome"] != outcomeUnknown {
				t.Errorf("outcome = %v, want unknown", out["outcome"])
			}
		})
	}
}
