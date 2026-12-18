package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type harness struct {
	t      *testing.T
	s      *Server
	now    time.Time
	codes  []string
	dir    string
	client string
}

const testRedirect = "https://client.example/cb"
const testVerifier = "verifier-verifier-verifier-verifier-verifier-1234"

func challengeOf(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, now: time.Unix(1_800_000_000, 0), dir: t.TempDir()}
	tools := []Tool{
		{Name: "look", Description: "read things", Mode: "read", Argv: []string{"/bin/echo", "seen token=abcdefgh12345678"}, timeout: 5 * time.Second, maxOutput: 4000, perMinute: 100, perHour: 100},
		{Name: "note", Description: "leave a note", Mode: "write", Argv: []string{"/bin/echo", "--", "note {text}"},
			Args: []ArgSpec{{Name: "text", Required: true, MaxLength: 50}}, timeout: 5 * time.Second, maxOutput: 4000, perMinute: 2, perHour: 100},
	}
	s, err := newServer("https://dev.sp.example", filepath.Join(h.dir, "state.json"), tools)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return h.now }
	s.notify = func(code string) { h.codes = append(h.codes, code) }
	h.s = s
	return h
}

func (h *harness) do(method, path string, header map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.s.ServeHTTP(rec, req)
	return rec
}

func (h *harness) form(path string, v url.Values) *httptest.ResponseRecorder {
	return h.do("POST", path, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, v.Encode())
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("status %d body %q: %v", rec.Code, rec.Body.String(), err)
	}
	return m
}

func (h *harness) register() string {
	rec := h.do("POST", "/oauth/register", map[string]string{"Content-Type": "application/json"},
		`{"client_name":"<b>Muse</b>","redirect_uris":["`+testRedirect+`"],"token_endpoint_auth_method":"none"}`)
	if rec.Code != 201 {
		h.t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	h.client = decode(h.t, rec)["client_id"].(string)
	return h.client
}

func (h *harness) authQuery() url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {h.client}, "redirect_uri": {testRedirect}, "state": {"st-1"},
		"code_challenge": {challengeOf(testVerifier)}, "code_challenge_method": {"S256"},
	}
}

// approve walks the consent page and returns the authorization code.
func (h *harness) approve(extra url.Values) string {
	h.t.Helper()
	if rec := h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, ""); rec.Code != 200 {
		h.t.Fatalf("consent page: %d %s", rec.Code, rec.Body.String())
	}
	if len(h.codes) == 0 {
		h.t.Fatal("no pairing code was announced")
	}
	v := h.authQuery()
	v.Set("pairing_code", h.codes[len(h.codes)-1])
	for k, vals := range extra {
		v[k] = vals
	}
	rec := h.form("/oauth/authorize", v)
	if rec.Code != 302 {
		h.t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Host != "client.example" || loc.Query().Get("state") != "st-1" {
		h.t.Fatalf("redirect %s", loc)
	}
	return loc.Query().Get("code")
}

func (h *harness) exchange(code, verifier string) *httptest.ResponseRecorder {
	return h.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"code_verifier": {verifier}, "client_id": {h.client}})
}

func (h *harness) login(extra url.Values) (access, refresh string) {
	h.t.Helper()
	h.register()
	rec := h.exchange(h.approve(extra), testVerifier)
	if rec.Code != 200 {
		h.t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	m := decode(h.t, rec)
	return m["access_token"].(string), m["refresh_token"].(string)
}

func (h *harness) rpc(token, body string) *httptest.ResponseRecorder {
	hdr := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	if token != "" {
		hdr["Authorization"] = "Bearer " + token
	}
	return h.do("POST", "/mcp", hdr, body)
}

func toolText(t *testing.T, rec *httptest.ResponseRecorder) (string, bool) {
	t.Helper()
	m := decode(t, rec)
	res, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %s", rec.Body.String())
	}
	isErr, _ := res["isError"].(bool)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), isErr
}

func TestHealthAndMetadata(t *testing.T) {
	h := newHarness(t)
	if rec := h.do("GET", "/health", nil, ""); rec.Code != 200 || decode(t, rec)["service"] != "secondphone-mac" {
		t.Fatalf("health %d %s", rec.Code, rec.Body.String())
	}
	as := decode(t, h.do("GET", "/.well-known/oauth-authorization-server", nil, ""))
	if as["issuer"] != "https://dev.sp.example" || as["registration_endpoint"] != "https://dev.sp.example/oauth/register" ||
		as["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("as metadata %v", as)
	}
	pr := decode(t, h.do("GET", "/.well-known/oauth-protected-resource/mcp", nil, ""))
	if pr["resource"] != "https://dev.sp.example/mcp" {
		t.Fatalf("resource metadata %v", pr)
	}
	if rec := h.do("GET", "/nope", nil, ""); rec.Code != 404 {
		t.Fatalf("unknown path %d", rec.Code)
	}
}

func TestMCPRequiresToken(t *testing.T) {
	h := newHarness(t)
	for _, tok := range []string{"", "at_nope"} {
		rec := h.rpc(tok, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if rec.Code != 401 || !strings.Contains(rec.Header().Get("WWW-Authenticate"), `resource_metadata="https://dev.sp.example/.well-known/oauth-protected-resource"`) {
			t.Fatalf("token %q: %d %v", tok, rec.Code, rec.Header())
		}
	}
}

func TestFullFlowListsAndCallsTools(t *testing.T) {
	h := newHarness(t)
	access, _ := h.login(nil)
	if len(h.codes) != 1 {
		t.Fatalf("announced %d codes", len(h.codes))
	}
	init := decode(t, h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`))
	res := init["result"].(map[string]any)
	if res["protocolVersion"] != "2025-06-18" || res["capabilities"].(map[string]any)["tools"] == nil {
		t.Fatalf("initialize %v", init)
	}
	if rec := h.rpc(access, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != 202 {
		t.Fatalf("notification %d", rec.Code)
	}
	list := decode(t, h.rpc(access, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools %v", tools)
	}
	note := tools[1].(map[string]any)
	schema := note["inputSchema"].(map[string]any)
	if note["name"] != "note" || schema["additionalProperties"] != false || schema["required"].([]any)[0] != "text" ||
		note["annotations"].(map[string]any)["readOnlyHint"] != false {
		t.Fatalf("note tool %v", note)
	}
	text, isErr := toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"look","arguments":{}}}`))
	if isErr || !strings.Contains(text, "seen") || strings.Contains(text, "abcdefgh12345678") {
		t.Fatalf("look -> %q err=%v", text, isErr)
	}
	text, isErr = toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"note","arguments":{"text":"hi; rm -rf /"}}}`))
	if isErr || !strings.Contains(text, "note hi; rm -rf /") {
		t.Fatalf("note -> %q err=%v", text, isErr)
	}
	// Bad arguments, unknown tools and the rate limit are tool errors, not crashes.
	if text, isErr = toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"note","arguments":{"text":"x","cmd":"y"}}}`)); !isErr {
		t.Fatalf("extra argument accepted: %q", text)
	}
	if _, isErr = toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"shell","arguments":{}}}`)); !isErr {
		t.Fatal("unknown tool accepted")
	}
	toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"note","arguments":{"text":"two"}}}`))
	if text, isErr = toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"note","arguments":{"text":"three"}}}`)); !isErr || strings.Contains(text, "note three") {
		t.Fatalf("rate limit not applied: %q", text)
	}
	if m := decode(t, h.rpc(access, `{"jsonrpc":"2.0","id":9,"method":"resources/write"}`)); m["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown method %v", m)
	}
	if rec := h.rpc(access, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`); rec.Code != 400 {
		t.Fatalf("batch %d", rec.Code)
	}
	if rec := h.rpc(access, strings.Repeat("x", maxMCPBody+1)); rec.Code != 413 {
		t.Fatalf("oversized body %d", rec.Code)
	}
}

func TestReadOnlyGrantHidesAndRefusesWriteTools(t *testing.T) {
	h := newHarness(t)
	access, _ := h.login(url.Values{"read_only": {"1"}})
	list := decode(t, h.rpc(access, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if tools := list["result"].(map[string]any)["tools"].([]any); len(tools) != 1 || tools[0].(map[string]any)["name"] != "look" {
		t.Fatalf("tools %v", tools)
	}
	if text, isErr := toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"note","arguments":{"text":"hi"}}}`)); !isErr || strings.Contains(text, "note hi") {
		t.Fatalf("write tool ran on a read grant: %q", text)
	}
}

func TestAuthorizeRejectsBadRequestsWithoutRedirect(t *testing.T) {
	h := newHarness(t)
	h.register()
	mutate := map[string]func(url.Values){
		"unknown client":      func(v url.Values) { v.Set("client_id", "client_nope") },
		"foreign redirect":    func(v url.Values) { v.Set("redirect_uri", "https://evil.example/cb") },
		"no pkce":             func(v url.Values) { v.Del("code_challenge") },
		"plain pkce":          func(v url.Values) { v.Set("code_challenge_method", "plain") },
		"missing method":      func(v url.Values) { v.Del("code_challenge_method") },
		"malformed challenge": func(v url.Values) { v.Set("code_challenge", "short") },
	}
	for name, f := range mutate {
		v := h.authQuery()
		f(v)
		rec := h.do("GET", "/oauth/authorize?"+v.Encode(), nil, "")
		if rec.Code != 400 || rec.Header().Get("Location") != "" {
			t.Errorf("%s: %d location=%q", name, rec.Code, rec.Header().Get("Location"))
		}
	}
	if len(h.codes) != 0 {
		t.Fatalf("a rejected request announced a pairing code")
	}
}

func TestRegisterValidatesRedirects(t *testing.T) {
	h := newHarness(t)
	for _, uris := range []string{`[]`, `["http://evil.example/cb"]`, `["javascript:alert(1)"]`, `["https://a.example/cb#frag"]`, `["https://user@a.example/cb"]`} {
		rec := h.do("POST", "/oauth/register", nil, `{"redirect_uris":`+uris+`}`)
		if rec.Code != 400 {
			t.Errorf("%s: %d", uris, rec.Code)
		}
	}
	if rec := h.do("POST", "/oauth/register", nil, `{"redirect_uris":["http://127.0.0.1:9999/cb"]}`); rec.Code != 201 {
		t.Errorf("loopback redirect: %d", rec.Code)
	}
}

func TestUnpairedRegistrationsAreCapped(t *testing.T) {
	h := newHarness(t)
	access, _ := h.login(nil)
	for i := 0; i < maxUnpairedClients+10; i++ {
		h.now = h.now.Add(time.Second)
		h.register()
	}
	h.s.mu.Lock()
	n := len(h.s.st.Clients)
	h.s.mu.Unlock()
	if n != maxUnpairedClients+1 {
		t.Fatalf("clients=%d", n)
	}
	if rec := h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("paired client was pruned: %d", rec.Code)
	}
}

func TestConsentPageIsHardenedAndEscaped(t *testing.T) {
	h := newHarness(t)
	h.register()
	rec := h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	hd := rec.Header()
	if !strings.Contains(hd.Get("Content-Security-Policy"), "default-src 'none'") || hd.Get("X-Content-Type-Options") != "nosniff" ||
		hd.Get("X-Frame-Options") != "DENY" || hd.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", hd)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<b>Muse</b>") || !strings.Contains(body, "&lt;b&gt;Muse&lt;/b&gt;") {
		t.Fatal("client name not escaped")
	}
	if strings.Contains(body, h.codes[0]) {
		t.Fatal("pairing code is in the page")
	}
	if !strings.Contains(body, "client.example") || !strings.Contains(body, "note") {
		t.Fatal("page does not say where it redirects or which tools it grants")
	}
}

func TestPairingCodeIsSingleUseAndExpires(t *testing.T) {
	h := newHarness(t)
	h.register()
	h.approve(nil)
	used := h.codes[0]
	v := h.authQuery()
	v.Set("pairing_code", used)
	if rec := h.form("/oauth/authorize", v); rec.Code == 302 {
		t.Fatal("pairing code worked twice")
	}
	h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	if len(h.codes) != 2 || h.codes[1] == used {
		t.Fatalf("codes %d", len(h.codes))
	}
	// Reloading the page inside the lifetime does not announce again.
	h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	if len(h.codes) != 2 {
		t.Fatalf("page reload announced a new code")
	}
	h.now = h.now.Add(pairingCodeTTL + time.Second)
	v.Set("pairing_code", h.codes[1])
	if rec := h.form("/oauth/authorize", v); rec.Code == 302 {
		t.Fatal("expired pairing code worked")
	}
}

func TestWrongPairingCodesLockThenNeedLocalUnlock(t *testing.T) {
	h := newHarness(t)
	h.register()
	h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	wrong := "000000"
	if h.codes[0] == wrong {
		wrong = "111111"
	}
	guess := func(code string) int {
		v := h.authQuery()
		v.Set("pairing_code", code)
		return h.form("/oauth/authorize", v).Code
	}
	for i := 0; i < pairingFreeAttempts-1; i++ {
		if c := guess(wrong); c != 401 {
			t.Fatalf("guess %d: %d", i, c)
		}
	}
	if c := guess(wrong); c != 429 {
		t.Fatalf("fifth wrong guess: %d", c)
	}
	if c := guess(h.codes[0]); c != 429 {
		t.Fatalf("right code during lockout: %d", c)
	}
	// Keep failing after each lockout until the hard limit.
	for i := pairingFreeAttempts; i < pairingHardLimit; i++ {
		h.now = h.now.Add(pairingMaxLockout + time.Second)
		guess(wrong)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	if c := guess(h.codes[len(h.codes)-1]); c != 429 {
		t.Fatalf("hard lock expired by itself: %d", c)
	}
	// The lock survives a restart.
	s2, err := newServer(h.s.base, h.s.statePath, h.s.tools)
	if err != nil {
		t.Fatal(err)
	}
	if s2.st.PairFailures < pairingHardLimit {
		t.Fatalf("failures not persisted: %d", s2.st.PairFailures)
	}
	h.s.unlockPairing()
	h.do("GET", "/oauth/authorize?"+h.authQuery().Encode(), nil, "")
	if c := guess(h.codes[len(h.codes)-1]); c != 302 {
		t.Fatalf("after local unlock: %d", c)
	}
}

func TestTokenExchangeChecks(t *testing.T) {
	h := newHarness(t)
	h.register()
	if rec := h.exchange(h.approve(nil), "wrong-verifier-wrong-verifier-wrong-verifier-00"); rec.Code != 400 {
		t.Fatalf("wrong verifier: %d", rec.Code)
	}
	code := h.approve(nil)
	if rec := h.exchange(code, ""); rec.Code != 400 {
		t.Fatalf("missing verifier: %d", rec.Code)
	}
	if rec := h.exchange(code, testVerifier); rec.Code != 400 {
		t.Fatalf("code reused after a failed attempt: %d", rec.Code)
	}
	code = h.approve(nil)
	other := h.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {testVerifier}, "client_id": {"client_other"}})
	if other.Code != 400 {
		t.Fatalf("other client redeemed the code: %d", other.Code)
	}
	code = h.approve(nil)
	h.now = h.now.Add(authCodeTTL + time.Second)
	if rec := h.exchange(code, testVerifier); rec.Code != 400 {
		t.Fatalf("expired code: %d", rec.Code)
	}
	if rec := h.form("/oauth/token", url.Values{"grant_type": {"password"}}); rec.Code != 400 {
		t.Fatalf("unsupported grant: %d", rec.Code)
	}
}

func TestRefreshRotatesAndAccessExpires(t *testing.T) {
	h := newHarness(t)
	access, refresh := h.login(nil)
	rec := h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {h.client}})
	if rec.Code != 200 {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body.String())
	}
	m := decode(t, rec)
	access2 := m["access_token"].(string)
	if access2 == access || m["refresh_token"] == refresh {
		t.Fatal("tokens were not rotated")
	}
	h.now = h.now.Add(refreshReuseGrace + time.Second)
	if rec := h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); rec.Code != 400 {
		t.Fatalf("old refresh token still works: %d", rec.Code)
	}
	if rec := h.rpc(access2, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("new access token: %d", rec.Code)
	}
	h.now = h.now.Add(accessTokenTTL + time.Second)
	if rec := h.rpc(access2, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 {
		t.Fatalf("expired access token: %d", rec.Code)
	}
}

func TestStateIsPrivateHashedAndSurvivesRestart(t *testing.T) {
	h := newHarness(t)
	access, refresh := h.login(nil)
	info, err := os.Stat(h.s.statePath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode %v err %v", info.Mode(), err)
	}
	raw, _ := os.ReadFile(h.s.statePath)
	if strings.Contains(string(raw), access) || strings.Contains(string(raw), refresh) || strings.Contains(string(raw), h.codes[0]) {
		t.Fatal("state file holds a usable secret")
	}
	s2, err := newServer(h.s.base, h.s.statePath, h.s.tools)
	if err != nil {
		t.Fatal(err)
	}
	s2.now = h.s.now
	h.s = s2
	if rec := h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("token lost on restart: %d", rec.Code)
	}
	h.s.revokeAll()
	if rec := h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 {
		t.Fatalf("token works after revoke: %d", rec.Code)
	}
	if rec := h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); rec.Code != 400 {
		t.Fatalf("refresh works after revoke: %d", rec.Code)
	}
}

func TestCorruptStateIsNotOverwritten(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(p, []byte("{broken"), 0o600)
	if _, err := newServer("https://dev.sp.example", p, nil); err == nil {
		t.Fatal("corrupt state accepted")
	}
}

func TestEventStreamNeedsTokenAndOtherMethodsAreRefused(t *testing.T) {
	h := newHarness(t)
	if rec := h.do("GET", "/mcp", nil, ""); rec.Code != 401 {
		t.Fatalf("GET without token: %d", rec.Code)
	}
	access, _ := h.login(nil)
	if rec := h.do("PUT", "/mcp", map[string]string{"Authorization": "Bearer " + access}, ""); rec.Code != 405 {
		t.Fatalf("PUT: %d", rec.Code)
	}
	srv := httptest.NewServer(h.s)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 12)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream %q %v %v", buf, err, resp.Header)
	}
}

func TestMCPRejectsForeignOriginAndResource(t *testing.T) {
	h := newHarness(t)
	access, _ := h.login(nil)
	if rec := h.do("POST", "/mcp", map[string]string{"Origin": "https://unrelated.example", "Authorization": "Bearer " + access}, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 403 {
		t.Error("accepted foreign Origin")
	}
	v := h.authQuery()
	v.Set("resource", "https://unrelated.example/mcp")
	if rec := h.do("GET", "/oauth/authorize?"+v.Encode(), nil, ""); rec.Code != 400 {
		t.Error("accepted foreign resource")
	}
}
