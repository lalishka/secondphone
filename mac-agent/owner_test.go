package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testLinkKey = "owner-link-key-owner-link-key-0123456789"

func (h *harness) policy(body string) {
	h.t.Helper()
	if err := os.WriteFile(h.s.policyPath, []byte(body), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) linkedPolicy(rest string) {
	h.policy(`{"autoApprove":true,"linkHash":"` + hashOf(testLinkKey) + `"` + rest + `}`)
}

func (h *harness) registerAs(prefix, name, redirect string) string {
	h.t.Helper()
	rec := h.do("POST", prefix+"/oauth/register", map[string]string{"Content-Type": "application/json"},
		`{"client_name":"`+name+`","redirect_uris":["`+redirect+`"]}`)
	if rec.Code != 201 {
		h.t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	h.client = decode(h.t, rec)["client_id"].(string)
	return h.client
}

func (h *harness) authorizeGet(prefix, redirect string) *httptest.ResponseRecorder {
	v := h.authQuery()
	v.Set("redirect_uri", redirect)
	return h.do("GET", prefix+"/oauth/authorize?"+v.Encode(), nil, "")
}

func (h *harness) events() []map[string]string {
	h.t.Helper()
	raw, err := os.ReadFile(h.s.approvalsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	var out []map[string]string
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var m map[string]string
		if err := json.Unmarshal(line, &m); err != nil {
			h.t.Fatalf("approval record %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func codeFrom(t *testing.T, rec *httptest.ResponseRecorder) (code string, loc *url.URL) {
	t.Helper()
	if rec.Code != 302 {
		t.Fatalf("expected a redirect with a code: %d %s", rec.Code, rec.Body.String())
	}
	loc, _ = url.Parse(rec.Header().Get("Location"))
	return loc.Query().Get("code"), loc
}

func TestWithoutOwnerPolicyEverythingStaysManual(t *testing.T) {
	h := newHarness(t)
	key := testKey(t)
	h.s.localKey = key.Public().(ed25519.PublicKey)
	access, _ := h.login(nil)
	if rec := h.authorizeGet("", testRedirect); rec.Code != 200 || !strings.Contains(rec.Body.String(), "pairing_code") {
		t.Fatalf("an approved client reconnected without a code: %d", rec.Code)
	}
	h.registerAs("/k/"+testLinkKey, "ChatGPT", "https://chatgpt.com/cb")
	if rec := h.authorizeGet("/k/"+testLinkKey, "https://chatgpt.com/cb"); rec.Code != 200 {
		t.Fatalf("auto approval without a policy: %d", rec.Code)
	}
	if rec := h.rpc(mintLocalToken(key, "worker", false, h.now, time.Hour), `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 {
		t.Fatalf("local token accepted without a policy: %d", rec.Code)
	}
	if rec := h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("manual grant: %d", rec.Code)
	}
}

func TestApprovedClientReconnectsWithoutCode(t *testing.T) {
	h := newHarness(t)
	h.login(url.Values{"read_only": {"1"}})
	h.policy(`{"autoApprove":true,"reconnect":true}`)
	code, loc := codeFrom(t, h.authorizeGet("", testRedirect))
	if len(h.codes) != 1 || loc.Host != "client.example" || loc.Query().Get("state") != "st-1" || loc.Query().Get("iss") != h.s.base {
		t.Fatalf("codes announced %d, redirect %s", len(h.codes), loc)
	}
	rec := h.exchange(code, testVerifier)
	if rec.Code != 200 {
		t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	access := decode(t, rec)["access_token"].(string)
	if text, isErr := toolText(t, h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note","arguments":{"text":"x"}}}`)); !isErr || !strings.Contains(text, "read only") {
		t.Fatalf("reconnect widened a read-only grant: %q", text)
	}
	ev := h.events()
	if len(ev) != 2 || ev[0]["event"] != "approved" || ev[1]["event"] != "auto-approved" || ev[1]["rule"] != "reconnect" ||
		ev[1]["client"] != h.client || ev[1]["redirectHost"] != "client.example" {
		t.Fatalf("approval records %v", ev)
	}
	raw, _ := os.ReadFile(h.s.approvalsPath)
	if info, _ := os.Stat(h.s.approvalsPath); info.Mode().Perm() != 0o600 || strings.Contains(string(raw), code) || strings.Contains(string(raw), access) {
		t.Fatal("approval log is exposed or holds a secret")
	}
	// A client that was never approved gains nothing from reconnect.
	h.registerAs("", "Other", testRedirect)
	if rec := h.authorizeGet("", testRedirect); rec.Code != 200 {
		t.Fatalf("unapproved client was auto approved: %d", rec.Code)
	}
}

func TestNewClientThroughOwnerLinkAndAllowList(t *testing.T) {
	h := newHarness(t)
	h.linkedPolicy(`,"allow":[{"name":"ChatGPT","redirectHosts":["chatgpt.com"]}]`)
	prefix := "/k/" + testLinkKey
	as := decode(t, h.do("GET", "/.well-known/oauth-authorization-server"+prefix, nil, ""))
	if as["issuer"] != h.s.base+prefix || as["registration_endpoint"] != h.s.base+prefix+"/oauth/register" ||
		as["authorization_endpoint"] != h.s.base+prefix+"/oauth/authorize" || as["token_endpoint"] != h.s.base+prefix+"/oauth/token" {
		t.Fatalf("linked metadata %v", as)
	}
	for _, p := range []string{"/.well-known/openid-configuration" + prefix, prefix + "/.well-known/openid-configuration", prefix + "/.well-known/oauth-authorization-server"} {
		if m := decode(t, h.do("GET", p, nil, "")); m["issuer"] != h.s.base+prefix {
			t.Fatalf("%s: %v", p, m)
		}
	}
	pr := decode(t, h.do("GET", "/.well-known/oauth-protected-resource"+prefix+"/mcp", nil, ""))
	if pr["resource"] != h.s.base+prefix+"/mcp" || pr["authorization_servers"].([]any)[0] != h.s.base+prefix {
		t.Fatalf("linked resource metadata %v", pr)
	}
	if rec := h.do("POST", prefix+"/mcp", nil, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 ||
		!strings.Contains(rec.Header().Get("WWW-Authenticate"), `resource_metadata="`+h.s.base+`/.well-known/oauth-protected-resource`+prefix+`/mcp"`) {
		t.Fatalf("linked challenge %d %v", rec.Code, rec.Header())
	}

	h.registerAs(prefix, "ChatGPT", "https://chatgpt.com/cb")
	v := h.authQuery()
	v.Set("redirect_uri", "https://chatgpt.com/cb")
	v.Set("resource", h.s.base+prefix+"/mcp")
	code, loc := codeFrom(t, h.do("GET", prefix+"/oauth/authorize?"+v.Encode(), nil, ""))
	if len(h.codes) != 0 || loc.Host != "chatgpt.com" || loc.Query().Get("iss") != h.s.base+prefix {
		t.Fatalf("codes announced %d, redirect %s", len(h.codes), loc)
	}
	rec := h.form(prefix+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"code_verifier": {testVerifier}, "client_id": {h.client}, "resource": {h.s.base + prefix + "/mcp"}})
	if rec.Code != 200 {
		t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	access := decode(t, rec)["access_token"].(string)
	hdr := map[string]string{"Authorization": "Bearer " + access}
	if rec := h.do("POST", prefix+"/mcp", hdr, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("linked mcp: %d", rec.Code)
	}
	ev := h.events()
	if len(ev) != 1 || ev[0]["event"] != "auto-approved" || ev[0]["rule"] != "allow:ChatGPT" || ev[0]["name"] != "ChatGPT" {
		t.Fatalf("approval records %v", ev)
	}
	raw, _ := os.ReadFile(h.s.approvalsPath)
	state, _ := os.ReadFile(h.s.statePath)
	if strings.Contains(string(raw)+string(state), testLinkKey) {
		t.Fatal("the owner link key was written to disk")
	}
}

func TestAllowRuleCanGrantReadOnly(t *testing.T) {
	h := newHarness(t)
	h.linkedPolicy(`,"allow":[{"name":"Viewer","redirectHosts":["viewer.example"],"readOnly":true}]`)
	prefix := "/k/" + testLinkKey
	h.registerAs(prefix, "Viewer", "https://viewer.example/cb")
	code, _ := codeFrom(t, h.authorizeGet(prefix, "https://viewer.example/cb"))
	access := decode(t, h.exchange(code, testVerifier))["access_token"].(string)
	list := decode(t, h.rpc(access, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if tools := list["result"].(map[string]any)["tools"].([]any); len(tools) != 1 {
		t.Fatalf("read-only rule lists %v", tools)
	}
}

func TestClientsOutsideAllowListAreHeldAndRecorded(t *testing.T) {
	h := newHarness(t)
	h.linkedPolicy(`,"allow":[{"name":"ChatGPT","redirectHosts":["chatgpt.com"]}]`)
	good := "/k/" + testLinkKey
	cases := []struct{ why, prefix, name, redirect string }{
		{"same name and host without the owner link", "", "ChatGPT", "https://chatgpt.com/cb"},
		{"a wrong link key", "/k/wrong-link-key-wrong-link-key-0123456789", "ChatGPT", "https://chatgpt.com/cb"},
		{"another name", good, "Evil", "https://chatgpt.com/cb"},
		{"another redirect host", good, "ChatGPT", "https://chatgpt.com.evil.example/cb"},
	}
	for i, c := range cases {
		h.registerAs(c.prefix, c.name, c.redirect)
		for range 2 { // a reload neither announces nor records again
			rec := h.authorizeGet(c.prefix, c.redirect)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pairing_code") {
				t.Fatalf("%s: %d %s", c.why, rec.Code, rec.Header().Get("Location"))
			}
		}
		ev := h.events()
		if len(ev) != i+1 || ev[i]["event"] != "held" || ev[i]["client"] != h.client || ev[i]["name"] != c.name {
			t.Fatalf("%s: records %v", c.why, ev)
		}
	}
	// A held client is still approved by hand with the code from the Mac.
	if len(h.codes) != 1 {
		t.Fatalf("announced %d codes", len(h.codes))
	}
	v := h.authQuery()
	v.Set("redirect_uri", cases[3].redirect)
	v.Set("pairing_code", h.codes[0])
	if rec := h.form(good+"/oauth/authorize", v); rec.Code != 302 {
		t.Fatalf("manual approval of a held client: %d", rec.Code)
	}
	// A rule with no redirect host matches nothing, and a rotated link drops old registrations.
	h.linkedPolicy(`,"allow":[{"name":"Evil"}]`)
	h.registerAs(good, "Evil", "https://evil.example/cb")
	if rec := h.authorizeGet(good, "https://evil.example/cb"); rec.Code != 200 {
		t.Fatalf("rule without hosts approved: %d", rec.Code)
	}
	h.linkedPolicy(`,"allow":[{"name":"ChatGPT","redirectHosts":["chatgpt.com"]}]`)
	h.registerAs(good, "ChatGPT", "https://chatgpt.com/cb")
	h.policy(`{"autoApprove":true,"linkHash":"` + hashOf("another-link-key-another-link-key-01234") + `","allow":[{"name":"ChatGPT","redirectHosts":["chatgpt.com"]}]}`)
	if rec := h.authorizeGet(good, "https://chatgpt.com/cb"); rec.Code != 200 {
		t.Fatalf("registration under a rotated link approved: %d", rec.Code)
	}
}

func TestOwnerPolicyMustBePrivateAndWellFormed(t *testing.T) {
	h := newHarness(t)
	h.login(nil)
	for _, body := range []string{`{"autoApprove":true,"reconnect":true`, `{"autoApprove":true,"reconect":true,"reconnect":true}`, `{"reconnect":true}`} {
		h.policy(body)
		if rec := h.authorizeGet("", testRedirect); rec.Code != 200 {
			t.Fatalf("policy %s approved: %d", body, rec.Code)
		}
	}
	h.policy(`{"autoApprove":true,"reconnect":true}`)
	if err := os.Chmod(h.s.policyPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := h.authorizeGet("", testRedirect); rec.Code != 200 {
		t.Fatalf("a readable policy file was trusted: %d", rec.Code)
	}
	os.Chmod(h.s.policyPath, 0o600)
	if rec := h.authorizeGet("", testRedirect); rec.Code != 302 {
		t.Fatalf("private policy: %d", rec.Code)
	}
}

func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestLocalTokenSignedByDeviceKey(t *testing.T) {
	h := newHarness(t)
	key := testKey(t)
	h.s.localKey = key.Public().(ed25519.PublicKey)
	h.policy(`{"autoApprove":true,"local":true}`)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	token := mintLocalToken(key, "orca worker", false, h.now, time.Hour)
	if rec := h.rpc(token, ping); rec.Code != 200 {
		t.Fatalf("local token: %d %s", rec.Code, rec.Body.String())
	}
	if text, isErr := toolText(t, h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note","arguments":{"text":"x"}}}`)); isErr || !strings.Contains(text, "note x") {
		t.Fatalf("local write: %q", text)
	}
	ro := mintLocalToken(key, "viewer", true, h.now, time.Hour)
	if text, isErr := toolText(t, h.rpc(ro, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note","arguments":{"text":"x"}}}`)); !isErr || !strings.Contains(text, "read only") {
		t.Fatalf("read-only local token wrote: %q", text)
	}
	body, sig, _ := strings.Cut(token, ".")
	refused := map[string]string{
		"another key":        mintLocalToken(testKey(t), "orca worker", false, h.now, time.Hour),
		"changed payload":    body[:len(body)-2] + "AA." + sig,
		"no signature":       body + ".",
		"too long a life":    mintLocalToken(key, "orca worker", false, h.now, localTokenMaxTTL+time.Hour),
		"issued in future":   mintLocalToken(key, "orca worker", false, h.now.Add(time.Hour), time.Hour),
		"unsafe name":        mintLocalToken(key, "<b>", false, h.now, time.Hour),
		"oauth-style prefix": "at_" + strings.TrimPrefix(token, "lt_"),
	}
	for why, tok := range refused {
		if rec := h.rpc(tok, ping); rec.Code != 401 {
			t.Fatalf("%s: %d", why, rec.Code)
		}
	}
	h.now = h.now.Add(time.Hour + time.Second)
	if rec := h.rpc(token, ping); rec.Code != 401 {
		t.Fatalf("expired local token: %d", rec.Code)
	}
	// The owner cuts off every local token issued before a moment.
	fresh := mintLocalToken(key, "orca worker", false, h.now, time.Hour)
	h.policy(`{"autoApprove":true,"local":true,"localNotBefore":` + jsonInt(h.now.Unix()+1) + `}`)
	if rec := h.rpc(fresh, ping); rec.Code != 401 {
		t.Fatalf("local token from before the cut-off: %d", rec.Code)
	}
	h.policy(`{"autoApprove":true}`)
	if rec := h.rpc(mintLocalToken(key, "orca worker", false, h.now, time.Hour), ping); rec.Code != 401 {
		t.Fatalf("local tokens are off: %d", rec.Code)
	}
}

func jsonInt(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func TestOwnerPolicyLengthensRefresh(t *testing.T) {
	h := newHarness(t)
	_, refresh := h.login(nil)
	again := func(tok string) *httptest.ResponseRecorder {
		return h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok}})
	}
	h.now = h.now.Add(refreshTokenTTL + time.Hour)
	if rec := again(refresh); rec.Code != 400 {
		t.Fatalf("default refresh lifetime: %d", rec.Code)
	}
	h.policy(`{"autoApprove":true,"refreshDays":365,"refreshGraceMinutes":60}`)
	rec := again(refresh)
	if rec.Code != 200 {
		t.Fatalf("lengthened refresh: %d %s", rec.Code, rec.Body.String())
	}
	h.now = h.now.Add(59 * time.Minute)
	rec = again(refresh) // the answer to the last refresh was lost
	if rec.Code != 200 {
		t.Fatalf("repeat inside the owner's grace: %d", rec.Code)
	}
	live := decode(t, rec)["refresh_token"].(string)
	h.now = h.now.Add(2 * time.Hour)
	if rec := again(refresh); rec.Code != 400 {
		t.Fatalf("repeat after the grace: %d", rec.Code)
	}
	h.now = h.now.Add(100 * 24 * time.Hour)
	rec = again(live)
	if rec.Code != 200 {
		t.Fatalf("refresh after 100 idle days: %d", rec.Code)
	}
	live = decode(t, rec)["refresh_token"].(string)
	h.now = h.now.Add(366 * 24 * time.Hour)
	if rec := again(live); rec.Code != 400 {
		t.Fatalf("refresh outlived the owner's limit: %d", rec.Code)
	}
}

func TestRevokeOneClientOnly(t *testing.T) {
	h := newHarness(t)
	h.policy(`{"autoApprove":true,"reconnect":true}`)
	keepAccess, _ := h.login(nil)
	keep := h.client
	access, refresh := h.login(nil)
	gone := h.client
	if !h.s.revoke(gone) || h.s.revoke(gone) || h.s.revoke("client_unknown") {
		t.Fatal("revoke must report whether the client existed")
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if rec := h.rpc(access, ping); rec.Code != 401 {
		t.Fatalf("revoked access token: %d", rec.Code)
	}
	if rec := h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); rec.Code != 400 {
		t.Fatalf("revoked refresh token: %d", rec.Code)
	}
	if rec := h.authorizeGet("", testRedirect); rec.Code != 400 {
		t.Fatalf("revoked client can still ask: %d", rec.Code)
	}
	if rec := h.rpc(keepAccess, ping); rec.Code != 200 {
		t.Fatalf("the other client lost access: %d", rec.Code)
	}
	ev := h.events()
	if last := ev[len(ev)-1]; last["event"] != "revoked" || last["client"] != gone {
		t.Fatalf("records %v", ev)
	}
	s2, err := newServer(h.s.base, h.s.statePath, h.s.tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.st.Grants) != 1 || s2.st.Grants[0].Client != keep || s2.st.Clients[gone] != nil {
		t.Fatal("revocation was not saved")
	}
}

func TestOwnerSocketListsAndRevokes(t *testing.T) {
	h := newHarness(t)
	access, _ := h.login(nil)
	dir, err := os.MkdirTemp("/tmp", "spo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "owner.sock")
	stop, err := h.s.serveOwner(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if info, _ := os.Stat(sock); info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("socket mode %v", info.Mode())
	}
	var out bytes.Buffer
	if err := ownerCLI([]string{"owner", "clients", "-state", dir}, &out); err != nil || !strings.Contains(out.String(), h.client) ||
		!strings.Contains(out.String(), "client.example") || strings.Contains(out.String(), access) {
		t.Fatalf("clients: %v %q", err, out.String())
	}
	if err := ownerCLI([]string{"owner", "revoke", "-state", dir, h.client}, &out); err != nil {
		t.Fatal(err)
	}
	if rec := h.rpc(access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 {
		t.Fatalf("revoked over the socket: %d", rec.Code)
	}
	if err := ownerCLI([]string{"owner", "revoke", "-state", dir, h.client}, &out); err == nil {
		t.Fatal("revoking an unknown client must fail")
	}
}

func TestOwnerCLIWritesLinkAndToken(t *testing.T) {
	dir := t.TempDir()
	key, err := deviceKey(filepath.Join(dir, "device.key"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ownerCLI([]string{"owner", "link", "-state", dir}, &out); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimSpace(out.String())
	linkKey := strings.TrimSuffix(strings.TrimPrefix(path, "/k/"), "/mcp")
	if !linkPath.MatchString("/k/"+linkKey+"/mcp") || len(linkKey) < 40 {
		t.Fatalf("link output %q", path)
	}
	pol, err := loadPolicy(filepath.Join(dir, "owner.json"))
	info, _ := os.Stat(filepath.Join(dir, "owner.json"))
	if err != nil || pol.LinkHash != hashOf(linkKey) || pol.AutoApprove || info.Mode().Perm() != 0o600 {
		t.Fatalf("policy after link: %+v %v", pol, err)
	}
	if err := ownerCLI([]string{"owner", "link", "-state", dir}, &out); err == nil {
		t.Fatal("replacing the link needs -rotate")
	}
	if err := ownerCLI([]string{"owner", "link", "-state", dir, "-rotate"}, &out); err != nil {
		t.Fatal(err)
	}
	if again, _ := loadPolicy(filepath.Join(dir, "owner.json")); again.LinkHash == pol.LinkHash {
		t.Fatal("rotate kept the old link")
	}

	out.Reset()
	if err := ownerCLI([]string{"token", "-state", dir, "-name", "orca worker", "-ttl", "10m"}, &out); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.s.localKey = key.Public().(ed25519.PublicKey)
	h.now = time.Now()
	h.policy(`{"autoApprove":true,"local":true}`)
	if rec := h.rpc(strings.TrimSpace(out.String()), `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 200 {
		t.Fatalf("token from the CLI: %d", rec.Code)
	}
	if err := ownerCLI([]string{"token", "-state", dir, "-ttl", "9000h"}, &out); err == nil {
		t.Fatal("a token longer than the limit was issued")
	}
	if err := ownerCLI([]string{"token", "-state", filepath.Join(dir, "missing")}, &out); err == nil {
		t.Fatal("a token was issued without the device key")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing", "device.key")); err == nil {
		t.Fatal("the token command created a device key")
	}
}
