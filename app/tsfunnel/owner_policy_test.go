package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testLinkKey  = "owner-link-key-owner-link-key-0123456789"
	chatRedirect = "https://chatgpt.com/cb"
)

func testOwnerKey(b byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, ed25519.SeedSize))
}

func hexHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func postJSON(t *testing.T, srv *httptest.Server, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// pinOwner pins key with the pairing code and returns the pin the phone made.
func pinOwner(t *testing.T, srv *httptest.Server, key ed25519.PrivateKey) string {
	t.Helper()
	status, out := postJSON(t, srv, "/owner/key", map[string]any{
		"key": base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), "pairing_code": testCode})
	pin, _ := out["pin"].(string)
	if status != http.StatusOK || len(pin) < 16 {
		t.Fatalf("pin owner key: %d %v", status, out)
	}
	return pin
}

func signedPolicy(key ed25519.PrivateKey, policy map[string]any) map[string]any {
	raw, _ := json.Marshal(policy)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return map[string]any{"policy": body,
		"signature": base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(ownerPolicyContext+body)))}
}

func basePolicy(clock *fakeClock, pin string, serial int64) map[string]any {
	return map[string]any{"pin": pin, "serial": serial, "expires": clock.now().Add(24 * time.Hour).Unix(),
		"autoApprove": true, "linkHash": hexHash(testLinkKey),
		"allow": []any{map[string]any{"name": "ChatGPT", "redirectHosts": []string{"chatgpt.com"}}}}
}

// ownedApp is a phone with a pinned owner key and the usual policy, on which
// no pairing code can be had: whatever is approved was approved by policy.
func ownedApp(t *testing.T) (*App, *fakeClock, *httptest.Server, ed25519.PrivateKey, string) {
	t.Helper()
	app, clock, srv := newTestApp(t)
	key := testOwnerKey(1)
	pin := pinOwner(t, srv, key)
	if status, out := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, pin, 1))); status != http.StatusOK {
		t.Fatalf("policy: %d %v", status, out)
	}
	app.pairingCode = func() (string, error) { return "", errors.New("no window is open") }
	return app, clock, srv, key, pin
}

func registerNamed(t *testing.T, srv *httptest.Server, prefix, name, redirect string) string {
	t.Helper()
	status, out := postJSON(t, srv, prefix+"/oauth/register", map[string]any{
		"client_name": name, "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none"})
	id, _ := out["client_id"].(string)
	if status != http.StatusCreated || id == "" {
		t.Fatalf("register: %d %v", status, out)
	}
	return id
}

func getAuthorize(t *testing.T, srv *httptest.Server, prefix, clientID, redirect, scope string) (*http.Response, string) {
	t.Helper()
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"state-xyz"},
		"code_challenge": {sha256B64(testVerifier)}, "code_challenge_method": {"S256"}, "scope": {scope}}
	resp, err := noRedirect.Get(srv.URL + prefix + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func autoCode(t *testing.T, srv *httptest.Server, prefix, clientID, redirect, scope string) string {
	t.Helper()
	resp, body := getAuthorize(t, srv, prefix, clientID, redirect, scope)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected approval without a code: %d %s", resp.StatusCode, body)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Query().Get("state") != "state-xyz" || loc.Query().Get("code") == "" {
		t.Fatalf("redirect %s", loc)
	}
	return loc.Query().Get("code")
}

func mustBeHeld(t *testing.T, why string, resp *http.Response, body string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `name="pairing_code"`) {
		t.Fatalf("%s: not held for the pairing code: %d %s", why, resp.StatusCode, resp.Header.Get("Location"))
	}
}

func policyToken(t *testing.T, srv *httptest.Server, clientID, code, redirect string) map[string]any {
	t.Helper()
	status, out := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"client_id": {clientID}, "redirect_uri": {redirect}, "code_verifier": {testVerifier}})
	if status != http.StatusOK || out["access_token"] == nil {
		t.Fatalf("token: %d %v", status, out)
	}
	return out
}

func TestOwnerKeyIsPinnedOnlyWithThePairingCode(t *testing.T) {
	app, _, srv := newTestApp(t)
	pub := base64.RawURLEncoding.EncodeToString(testOwnerKey(1).Public().(ed25519.PublicKey))
	if status, _ := postJSON(t, srv, "/owner/key", map[string]any{"key": pub, "pairing_code": "000000"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong code: %d", status)
	}
	if status, _ := postJSON(t, srv, "/owner/key", map[string]any{"key": pub}); status != http.StatusUnauthorized {
		t.Fatalf("no code: %d", status)
	}
	for _, bad := range []string{"", "AAAA", pub + "AA", "not base64 !"} {
		if status, _ := postJSON(t, srv, "/owner/key", map[string]any{"key": bad, "pairing_code": testCode}); status != http.StatusBadRequest {
			t.Fatalf("key %q: %d", bad, status)
		}
	}
	if app.state.Owner != nil {
		t.Fatal("a key was pinned without the code")
	}
	app.setPaused(true)
	if status, _ := postJSON(t, srv, "/owner/key", map[string]any{"key": pub, "pairing_code": testCode}); status != http.StatusServiceUnavailable {
		t.Fatalf("paused: %d", status)
	}
	app.setPaused(false)
	if resp, err := http.Get(srv.URL + "/owner/key"); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %v %v", resp, err)
	}
	pin := pinOwner(t, srv, testOwnerKey(1))
	if app.state.Owner == nil || app.state.Owner.Key != pub || app.state.Owner.Pin != pin {
		t.Fatalf("pinned %+v", app.state.Owner)
	}
	if got := activityKinds(app.activity.list()); got[0] != activityOwnerKeySet {
		t.Fatalf("activity %v", got)
	}
	raw, _ := os.ReadFile(app.statePath)
	if !strings.Contains(string(raw), pub) {
		t.Fatal("the pinned key was not saved")
	}
	// Pinning again replaces the key and drops the policy of the old one.
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(testOwnerKey(1), map[string]any{"pin": pin, "serial": 1,
		"expires": app.now().Add(time.Hour).Unix(), "autoApprove": true})); status != http.StatusOK {
		t.Fatalf("policy: %d", status)
	}
	if again := pinOwner(t, srv, testOwnerKey(2)); again == pin || app.state.Owner.Policy != nil {
		t.Fatal("a new key kept the old pin or policy")
	}
}

func TestOwnerPolicyMustBeSignedForThisPin(t *testing.T) {
	app, clock, srv := newTestApp(t)
	key := testOwnerKey(1)
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, "none", 1))); status != http.StatusForbidden {
		t.Fatalf("no key pinned: %d", status)
	}
	pin := pinOwner(t, srv, key)
	app.pairingCode = func() (string, error) { return "", errors.New("closed") }
	good := basePolicy(clock, pin, 5)
	with := func(k string, v any) map[string]any {
		p := basePolicy(clock, pin, 5)
		p[k] = v
		return p
	}
	tampered := signedPolicy(key, good)
	tampered["policy"] = signedPolicy(key, with("reconnect", true))["policy"]
	refused := map[string]map[string]any{
		"another key":         signedPolicy(testOwnerKey(2), good),
		"another pin":         signedPolicy(key, with("pin", "some-other-phone-pin")),
		"changed after sign":  tampered,
		"already expired":     signedPolicy(key, with("expires", clock.now().Add(-time.Second).Unix())),
		"no expiry":           signedPolicy(key, with("expires", 0)),
		"expiry too far":      signedPolicy(key, with("expires", clock.now().Add(ownerPolicyMaxLife+time.Hour).Unix())),
		"unknown field":       signedPolicy(key, with("autoapproveAll", true)),
		"bad link hash":       signedPolicy(key, with("linkHash", "abc")),
		"not an envelope":     {"policy": "!!", "signature": "!!"},
		"rule without a name": signedPolicy(key, with("allow", []any{map[string]any{"redirectHosts": []string{"chatgpt.com"}}})),
	}
	for why, env := range refused {
		if status, _ := postJSON(t, srv, "/owner/policy", env); status != http.StatusForbidden {
			t.Fatalf("%s: %d", why, status)
		}
	}
	if app.state.Owner.Policy != nil {
		t.Fatal("a refused policy was stored")
	}
	if status, out := postJSON(t, srv, "/owner/policy", signedPolicy(key, good)); status != http.StatusOK {
		t.Fatalf("good policy: %d %v", status, out)
	}
	// An older or repeated policy cannot replace a newer one.
	for _, serial := range []int64{5, 4} {
		if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, pin, serial))); status != http.StatusForbidden {
			t.Fatalf("serial %d replaced serial 5: %d", serial, status)
		}
	}
	off := basePolicy(clock, pin, 6)
	off["autoApprove"] = false
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, off)); status != http.StatusOK || app.state.Owner.Policy.AutoApprove {
		t.Fatalf("turning the policy off: %d", status)
	}
	kinds := activityKinds(app.activity.list())
	if kinds[0] != activityOwnerPolicySet || kinds[1] != activityOwnerPolicySet || kinds[2] != activityOwnerKeySet {
		t.Fatalf("activity %v", kinds)
	}
	app.setPaused(true)
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, pin, 9))); status != http.StatusServiceUnavailable {
		t.Fatalf("paused: %d", status)
	}
}

func TestLinkedClientInAllowListIsApprovedWithoutCode(t *testing.T) {
	app, _, srv, _, _ := ownedApp(t)
	prefix := "/k/" + testLinkKey
	get := func(path string) map[string]any {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	base := app.baseURL(httptest.NewRequest("GET", srv.URL, nil))
	for _, p := range []string{"/.well-known/oauth-authorization-server" + prefix, "/.well-known/openid-configuration" + prefix,
		prefix + "/.well-known/oauth-authorization-server", prefix + "/.well-known/openid-configuration"} {
		if m := get(p); m["issuer"] != base+prefix || m["registration_endpoint"] != base+prefix+"/oauth/register" ||
			m["authorization_endpoint"] != base+prefix+"/oauth/authorize" || m["token_endpoint"] != base+prefix+"/oauth/token" {
			t.Fatalf("%s: %v", p, m)
		}
	}
	if m := get("/.well-known/oauth-protected-resource" + prefix + "/mcp"); m["resource"] != base+prefix+"/mcp" ||
		m["authorization_servers"].([]any)[0] != base+prefix {
		t.Fatalf("resource metadata %v", m)
	}
	resp, err := http.Post(srv.URL+prefix+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil || resp.StatusCode != http.StatusUnauthorized ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="`+base+"/.well-known/oauth-protected-resource"+prefix+`/mcp"`) {
		t.Fatalf("challenge under the link: %v %v", resp, err)
	}

	id := registerNamed(t, srv, prefix, "ChatGPT", chatRedirect)
	code := autoCode(t, srv, prefix, id, chatRedirect, "phone:read phone:control")
	status, out := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"client_id": {id}, "redirect_uri": {chatRedirect}, "code_verifier": {testVerifier}})
	if status != http.StatusOK || out["scope"] != scopeFull {
		t.Fatalf("token: %d %v", status, out)
	}
	req, _ := http.NewRequest("POST", srv.URL+prefix+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+out["access_token"].(string))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("mcp with the issued token: %v %v", resp, err)
	}
	entries := app.activity.list()
	if e := entries[0]; e.Kind != activityAutoApproved || e.Detail != "control" || e.ClientName != "ChatGPT" {
		t.Fatalf("activity %+v", e)
	}
	raw, _ := os.ReadFile(app.statePath)
	if strings.Contains(string(raw), testLinkKey) {
		t.Fatal("the link key was stored")
	}
}

func TestAllowRuleCanLimitToReadAndRequestCanAskForLess(t *testing.T) {
	_, clock, srv, key, pin := ownedApp(t)
	p := basePolicy(clock, pin, 2)
	p["allow"] = []any{map[string]any{"name": "ChatGPT", "redirectHosts": []string{"chatgpt.com"}, "readOnly": true},
		map[string]any{"name": "Writer", "redirectHosts": []string{"writer.example"}}}
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, p)); status != http.StatusOK {
		t.Fatal("policy refused")
	}
	prefix := "/k/" + testLinkKey
	id := registerNamed(t, srv, prefix, "ChatGPT", chatRedirect)
	out := policyToken(t, srv, id, autoCode(t, srv, prefix, id, chatRedirect, "phone:read phone:control"), chatRedirect)
	if out["scope"] != scopeRead {
		t.Fatalf("read-only rule gave %v", out["scope"])
	}
	id = registerNamed(t, srv, prefix, "Writer", "https://writer.example/cb")
	out = policyToken(t, srv, id, autoCode(t, srv, prefix, id, "https://writer.example/cb", "phone:read"), "https://writer.example/cb")
	if out["scope"] != scopeRead {
		t.Fatalf("a request for read was given %v", out["scope"])
	}
}

func TestRequestsOutsideThePolicyAreHeld(t *testing.T) {
	app, clock, srv, key, pin := ownedApp(t)
	good := "/k/" + testLinkKey
	cases := []struct{ why, prefix, name, redirect string }{
		{"same name and host without the owner link", "", "ChatGPT", chatRedirect},
		{"a wrong link key", "/k/wrong-link-key-wrong-link-key-0123456789", "ChatGPT", chatRedirect},
		{"another name", good, "Evil", chatRedirect},
		{"another redirect host", good, "ChatGPT", "https://chatgpt.com.evil.example/cb"},
	}
	for _, c := range cases {
		id := registerNamed(t, srv, c.prefix, c.name, c.redirect)
		resp, body := getAuthorize(t, srv, c.prefix, id, c.redirect, "")
		mustBeHeld(t, c.why, resp, body)
		if e := app.activity.list()[0]; e.Kind != activityApprovalHeld {
			t.Fatalf("%s: activity %+v", c.why, e)
		}
	}
	id := registerNamed(t, srv, good, "ChatGPT", chatRedirect)
	set := func(serial int64, change func(map[string]any)) {
		t.Helper()
		p := basePolicy(clock, pin, serial)
		change(p)
		if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, p)); status != http.StatusOK {
			t.Fatalf("policy %d refused", serial)
		}
	}
	set(2, func(p map[string]any) { p["autoApprove"] = false })
	resp, body := getAuthorize(t, srv, good, id, chatRedirect, "")
	mustBeHeld(t, "policy switched off", resp, body)
	set(3, func(p map[string]any) { p["linkHash"] = hexHash("another-link-key-another-link-key-01234") })
	resp, body = getAuthorize(t, srv, good, id, chatRedirect, "")
	mustBeHeld(t, "registered under a replaced link", resp, body)
	set(4, func(p map[string]any) {})
	autoCode(t, srv, good, id, chatRedirect, "")
	app.setPaused(true)
	if resp, _ := getAuthorize(t, srv, good, id, chatRedirect, ""); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("paused: %d", resp.StatusCode)
	}
	app.setPaused(false)
	clock.t = clock.t.Add(25 * time.Hour)
	resp, body = getAuthorize(t, srv, good, id, chatRedirect, "")
	mustBeHeld(t, "policy expired", resp, body)
}

func TestApprovedClientReconnectsOnlyWhenPolicySaysSo(t *testing.T) {
	app, clock, srv := newTestApp(t)
	id := registerClient(t, srv, testRedirect)
	form := authorizeForm(id, testCode)
	form.Set("grant_scope", scopeRead)
	resp, body := postAuthorize(t, srv, form)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("manual approval: %d %s", resp.StatusCode, body)
	}
	policyToken(t, srv, id, loc.Query().Get("code"), testRedirect)
	never := registerClient(t, srv, testRedirect)

	key := testOwnerKey(1)
	pin := pinOwner(t, srv, key)
	app.pairingCode = func() (string, error) { return "", errors.New("closed") }
	p := basePolicy(clock, pin, 1)
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, p)); status != http.StatusOK {
		t.Fatal("policy refused")
	}
	resp, body = getAuthorize(t, srv, "", id, testRedirect, "phone:read phone:control")
	mustBeHeld(t, "reconnect is off", resp, body)
	p["serial"], p["reconnect"] = 2, true
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, p)); status != http.StatusOK {
		t.Fatal("policy refused")
	}
	out := policyToken(t, srv, id, autoCode(t, srv, "", id, testRedirect, "phone:read phone:control"), testRedirect)
	if out["scope"] != scopeRead {
		t.Fatalf("reconnect widened a read approval to %v", out["scope"])
	}
	resp, body = getAuthorize(t, srv, "", never, testRedirect, "")
	mustBeHeld(t, "a client that was never approved", resp, body)
}

func TestRevokeAllForgetsTheOwnerKey(t *testing.T) {
	app, clock, srv, key, pin := ownedApp(t)
	prefix := "/k/" + testLinkKey
	if _, _, err := app.revokeAll(); err != nil {
		t.Fatal(err)
	}
	if app.state.Owner != nil {
		t.Fatal("Revoke All kept the owner key")
	}
	if status, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, pin, 9))); status != http.StatusForbidden {
		t.Fatalf("policy after Revoke All: %d", status)
	}
	id := registerNamed(t, srv, prefix, "ChatGPT", chatRedirect)
	resp, body := getAuthorize(t, srv, prefix, id, chatRedirect, "")
	mustBeHeld(t, "after Revoke All", resp, body)
}

func TestOwnerLinkKeyStaysOutOfTheLog(t *testing.T) {
	_, _, srv, _, _ := ownedApp(t)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	prefix := "/k/" + testLinkKey
	id := registerNamed(t, srv, prefix, "ChatGPT", chatRedirect)
	autoCode(t, srv, prefix, id, chatRedirect, "")
	for _, p := range []string{prefix + "/mcp", prefix + "/nope", "/.well-known/oauth-authorization-server" + prefix} {
		if resp, err := http.Get(srv.URL + p); err == nil {
			resp.Body.Close()
		}
	}
	if strings.Contains(buf.String(), testLinkKey) || !strings.Contains(buf.String(), "/oauth/register") {
		t.Fatalf("log: %s", buf.String())
	}
}

// The Mac agent signs what this file holds; its own test checks that it
// produces exactly this envelope.
func TestOwnerPolicyContractWithMacAgent(t *testing.T) {
	raw, err := os.ReadFile("../contract/owner-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Seed     string         `json:"seed"`
		Pin      string         `json:"pin"`
		Now      int64          `json:"now"`
		Envelope map[string]any `json:"envelope"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	seed, _ := base64.RawURLEncoding.DecodeString(c.Seed)
	app, clock, srv := newTestApp(t)
	clock.t = time.Unix(c.Now, 0)
	pinOwner(t, srv, ed25519.NewKeyFromSeed(seed))
	app.mu.Lock()
	app.state.Owner.Pin = c.Pin
	app.mu.Unlock()
	if status, out := postJSON(t, srv, "/owner/policy", c.Envelope); status != http.StatusOK {
		t.Fatalf("the Mac agent's envelope was refused: %d %v", status, out)
	}
	p := app.state.Owner.Policy
	if !p.AutoApprove || !p.Reconnect || len(p.Allow) != 1 || p.Allow[0].Name != "ChatGPT" || p.Allow[0].RedirectHosts[0] != "chatgpt.com" {
		t.Fatalf("policy %+v", p)
	}
}

func TestControlShowsAndRemovesTheOwnerKey(t *testing.T) {
	app, clock, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	status := func() map[string]any {
		t.Helper()
		code, out := control(t, ctl, "secret", "GET", "/control/status", "")
		if code != http.StatusOK {
			t.Fatalf("status: %d", code)
		}
		return out
	}
	if status()["owner"] != nil {
		t.Fatal("an owner key is reported before one is pinned")
	}
	if code, out := control(t, ctl, "secret", "POST", "/control/owner-unpin", "{}"); code != http.StatusOK || out["removed"] != false {
		t.Fatalf("nothing to remove: %d %v", code, out)
	}
	// A client the owner paired by hand, to be kept.
	manual := registerClient(t, srv, testRedirect)
	policyToken(t, srv, manual, approve(t, srv, manual), testRedirect)

	key := testOwnerKey(1)
	pin := pinOwner(t, srv, key)
	owner := status()["owner"].(map[string]any)
	if owner["pin_prefix"] != pin[:8] || int64(owner["pinned_at"].(float64)) != clock.now().UnixMilli() || owner["policy_serial"] != nil {
		t.Fatalf("pinned, no policy: %v", owner)
	}
	if raw, _ := json.Marshal(owner); strings.Contains(string(raw), pin) {
		t.Fatal("the whole pin left the server")
	}
	p := basePolicy(clock, pin, 7)
	if code, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, p)); code != http.StatusOK {
		t.Fatal("policy refused")
	}
	owner = status()["owner"].(map[string]any)
	if owner["policy_serial"] != float64(7) || int64(owner["policy_expires"].(float64)) != p["expires"].(int64) || owner["auto_approve"] != true {
		t.Fatalf("with a policy: %v", owner)
	}

	// A code the policy handed out but nobody exchanged yet goes with the key.
	prefix := "/k/" + testLinkKey
	auto := registerNamed(t, srv, prefix, "ChatGPT", chatRedirect)
	pending := autoCode(t, srv, prefix, auto, chatRedirect, "")
	if code, _ := control(t, ctl, "secret", "GET", "/control/owner-unpin", ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", code)
	}
	if code, out := control(t, ctl, "secret", "POST", "/control/owner-unpin", "{}"); code != http.StatusOK || out["removed"] != true {
		t.Fatalf("unpin: %d %v", code, out)
	}
	if app.state.Owner != nil || status()["owner"] != nil {
		t.Fatal("the key is still pinned")
	}
	if code, _ := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {pending},
		"client_id": {auto}, "redirect_uri": {chatRedirect}, "code_verifier": {testVerifier}}); code == http.StatusOK {
		t.Fatal("a code from the removed policy still worked")
	}
	if code, _ := postJSON(t, srv, "/owner/policy", signedPolicy(key, basePolicy(clock, pin, 8))); code != http.StatusForbidden {
		t.Fatalf("policy after the key was removed: %d", code)
	}
	resp, body := getAuthorize(t, srv, prefix, auto, chatRedirect, "")
	mustBeHeld(t, "after the key was removed", resp, body)
	if st := status(); st["client_count"] != float64(1) || st["clients"].([]any)[0].(map[string]any)["client_id"] != manual {
		t.Fatalf("removing the key touched the clients: %v", st["clients"])
	}
	if got := activityKinds(app.activity.list()); got[0] != activityOwnerKeyRemoved {
		t.Fatalf("activity %v", got)
	}
	raw, _ := os.ReadFile(app.statePath)
	if strings.Contains(string(raw), `"owner"`) {
		t.Fatal("the removed key is still in the state file")
	}
}
