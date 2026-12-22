package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func refreshWith(t *testing.T, srv *httptest.Server, refresh string) (int, string, string) {
	t.Helper()
	status, out := exchange(t, srv, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	access, _ := out["access_token"].(string)
	next, _ := out["refresh_token"].(string)
	return status, access, next
}

func mcpStatus(t *testing.T, srv *httptest.Server, token string) int {
	t.Helper()
	status, _ := postMCP(t, srv, token)
	return status
}

func TestMCPBearerSchemeAfterRestart(t *testing.T) {
	app, clock, srv := newTestApp(t)
	clock.t = time.Now()
	access, _ := issueToken(t, srv, registerClient(t, srv, testRedirect))
	srv.Close()

	restarted := newApp(filepath.Dir(app.statePath), app.localRPCURL, "new local secret")
	for _, tc := range []struct {
		name, auth string
		want       int
	}{
		{"original", "Bearer " + access, http.StatusOK},
		{"lowercase", "bearer " + access, http.StatusOK},
		{"mixed case", "BeArEr " + access, http.StatusOK},
		{"changed token case", "bearer " + strings.ToUpper(access), http.StatusUnauthorized},
		{"wrong scheme", "Basic " + access, http.StatusUnauthorized},
		{"no separator", "Bearer" + access, http.StatusUnauthorized},
		{"no credential", "Bearer ", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			req.Header.Set("Authorization", tc.auth)
			w := httptest.NewRecorder()
			restarted.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("POST /mcp status %d, want %d", w.Code, tc.want)
			}
		})
	}
}

// restartApp loads the stored state again, as an app update or a reboot does.
func restartApp(t *testing.T, app *App) (*App, *httptest.Server) {
	t.Helper()
	next := newApp(filepath.Dir(app.statePath), app.localRPCURL, "another secret")
	next.now, next.pairingCode = app.now, app.pairingCode
	srv := httptest.NewServer(next)
	t.Cleanup(srv.Close)
	return next, srv
}

// One approval lasts: a client that starts every job from the refresh token
// it got when it was approved is never sent back to pairing, not days later,
// not after a restart, not after more jobs than it may hold access tokens.
func TestOneApprovalLastsUntilRevoked(t *testing.T) {
	app, clock, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	_, first := issueToken(t, srv, clientID)
	// A second sign-in of the same client that stays idle meanwhile.
	_, idle := issueToken(t, srv, clientID)

	var access string
	for job := 0; job < 3*maxTokensPerClient; job++ {
		status, at, rt := refreshWith(t, srv, first)
		if status != http.StatusOK || mcpStatus(t, srv, at) != http.StatusOK {
			t.Fatalf("job %d: refresh status %d", job, status)
		}
		if rt != first {
			t.Fatalf("job %d: the refresh token changed", job)
		}
		access = at
		clock.t = clock.t.Add(10 * time.Minute)
		if job%10 == 9 {
			clock.t = clock.t.Add(5 * 24 * time.Hour)
			app, srv = restartApp(t, app)
		}
	}

	// Unused for years, and expired access tokens cleaned up in between.
	clock.t = clock.t.Add(3 * 365 * 24 * time.Hour)
	app, srv = restartApp(t, app)
	if mcpStatus(t, srv, access) != http.StatusUnauthorized {
		t.Fatal("an access token outlived its lifetime")
	}
	for name, rt := range map[string]string{"first": first, "idle": idle} {
		status, at, _ := refreshWith(t, srv, rt)
		if status != http.StatusOK || mcpStatus(t, srv, at) != http.StatusOK {
			t.Fatalf("%s refresh token after years: status %d", name, status)
		}
		access = at
	}

	// The owner's Revoke ends all of it at once, also after a restart.
	if found, _, err := app.revokeClient(clientID); !found || err != nil {
		t.Fatalf("revoke: found=%v err=%v", found, err)
	}
	_, restarted := restartApp(t, app)
	for _, s := range []*httptest.Server{srv, restarted} {
		if mcpStatus(t, s, access) != http.StatusUnauthorized {
			t.Fatal("an access token works after Revoke")
		}
		for _, rt := range []string{first, idle} {
			if status, _, _ := refreshWith(t, s, rt); status != http.StatusBadRequest {
				t.Fatalf("a refresh token after Revoke: status %d, want 400", status)
			}
		}
	}
}

func TestRevokeAllEndsRefreshTokens(t *testing.T) {
	app, _, srv := newTestApp(t)
	_, refresh := issueToken(t, srv, registerClient(t, srv, testRedirect))
	if _, _, err := app.revokeAll(); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := refreshWith(t, srv, refresh); status != http.StatusBadRequest {
		t.Fatalf("refresh after Revoke All: status %d, want 400", status)
	}
}

// 0.4.6 and older replaced a refresh token at each use. One it had already
// replaced works again after the update for the client it belongs to, which
// has to name itself, and cuts nobody off.
func TestReplacedRefreshTokenFromOlderVersion(t *testing.T) {
	app, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	other := registerClient(t, srv, testRedirect)
	access, refresh := issueToken(t, srv, clientID)
	app.mu.Lock()
	rec := app.state.Tokens[tokenHash(access)]
	rec.RefreshRetiredAt = 1
	app.state.Tokens[tokenHash(access)] = rec
	app.mu.Unlock()

	for _, sent := range []string{"", other} {
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
		if sent != "" {
			form.Set("client_id", sent)
		}
		if status, _ := exchange(t, srv, form); status != http.StatusBadRequest {
			t.Fatalf("client_id %q: status %d, want 400", sent, status)
		}
	}
	for i := 0; i < 2; i++ {
		status, out := exchange(t, srv, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}})
		if status != http.StatusOK {
			t.Fatalf("use %d by its own client: %d %v", i, status, out)
		}
	}
	if mcpStatus(t, srv, access) != http.StatusOK {
		t.Fatal("the client was cut off")
	}
}

// Tokens written by a version that stored them in the clear and shared one
// refresh token between access tokens keep working after the upgrade.
func TestLegacyTokensKeepWorkingAfterUpgrade(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	legacy := map[string]any{
		"clients": map[string]any{
			"client_old": map[string]any{
				"client_id": "client_old", "client_name": "Old Client",
				"redirect_uris": []string{testRedirect}, "created_at": now.Unix(),
			},
		},
		"tokens": map[string]any{
			// Two access tokens that share one refresh token, as the old
			// refresh left them, and one whose access token has expired.
			"at_first":   map[string]any{"client_id": "client_old", "scope": "phone:read phone:control", "refresh_token": "rt_shared", "expires_at": now.Add(time.Hour).UnixMilli()},
			"at_second":  map[string]any{"client_id": "client_old", "scope": "phone:read phone:control", "refresh_token": "rt_shared", "expires_at": now.Add(48 * time.Hour).UnixMilli()},
			"at_expired": map[string]any{"client_id": "client_old", "scope": "phone:read phone:control", "refresh_token": "rt_other", "expires_at": now.Add(-time.Hour).UnixMilli()},
			// From before access tokens expired: it gets a lifetime on loading.
			"at_forever": map[string]any{"client_id": "client_old", "scope": "phone:read"},
		},
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "mcp-state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(dir, "http://127.0.0.1:1/rpc", "secret")
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)

	if len(app.state.Tokens) != 4 {
		t.Fatalf("%d of 4 legacy records survived loading", len(app.state.Tokens))
	}
	if rec := app.state.Tokens[tokenHash("at_forever")]; rec.ExpiresAt == 0 || rec.ExpiresAt > time.Now().Add(accessTokenTTL+time.Minute).UnixMilli() {
		t.Fatalf("a token without expiry kept none, or more than %v: %d", accessTokenTTL, rec.ExpiresAt)
	}
	if mcpStatus(t, srv, "at_first") != http.StatusOK || mcpStatus(t, srv, "at_second") != http.StatusOK {
		t.Fatal("legacy access tokens stopped working")
	}
	if mcpStatus(t, srv, "at_expired") != http.StatusUnauthorized {
		t.Fatal("an expired legacy access token works")
	}
	// The refresh token of the expired record still gets the client back in.
	if status, access, _ := refreshWith(t, srv, "rt_other"); status != http.StatusOK || mcpStatus(t, srv, access) != http.StatusOK {
		t.Fatalf("legacy refresh token behind an expired access token: status %d", status)
	}
	status, access, refresh := refreshWith(t, srv, "rt_shared")
	if status != http.StatusOK || refresh != "rt_shared" || mcpStatus(t, srv, access) != http.StatusOK {
		t.Fatalf("legacy refresh: status %d, refresh %q", status, refresh)
	}
	if mcpStatus(t, srv, "at_first") != http.StatusOK {
		t.Fatal("a legacy access token was cut off by the refresh")
	}
}

func registerConfidential(t *testing.T, srv *httptest.Server) (id, secret string) {
	t.Helper()
	body := `{"client_name":"Server Client","redirect_uris":["` + testRedirect + `"],"token_endpoint_auth_method":"client_secret_post"}`
	resp, err := http.Post(srv.URL+"/oauth/register", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ClientID == "" || out.ClientSecret == "" {
		t.Fatalf("registration returned no secret (err=%v)", err)
	}
	return out.ClientID, out.ClientSecret
}

func TestClientSecretIsChecked(t *testing.T) {
	app, _, srv := newTestApp(t)
	clientID, secret := registerConfidential(t, srv)
	codeForm := func() url.Values {
		return url.Values{
			"grant_type": {"authorization_code"}, "code": {approve(t, srv, clientID)},
			"code_verifier": {testVerifier}, "client_id": {clientID},
		}
	}

	if status, out := exchange(t, srv, codeForm()); status != http.StatusUnauthorized || out["error"] != "invalid_client" {
		t.Fatalf("code without the secret: %d %v, want 401 invalid_client", status, out)
	}
	wrong := codeForm()
	wrong.Set("client_secret", secret+"x")
	if status, out := exchange(t, srv, wrong); status != http.StatusUnauthorized || out["access_token"] != nil {
		t.Fatalf("code with a wrong secret: %d %v, want 401", status, out)
	}
	right := codeForm()
	right.Set("client_secret", secret)
	status, out := exchange(t, srv, right)
	refresh, _ := out["refresh_token"].(string)
	if status != http.StatusOK || refresh == "" {
		t.Fatalf("code with the secret: %d %v", status, out)
	}

	// The refresh grant asks for it too, in the body or as HTTP Basic.
	if status, _ := exchange(t, srv, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); status != http.StatusUnauthorized {
		t.Fatalf("refresh without the secret: status %d, want 401", status)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/oauth/token", strings.NewReader(
		url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh with HTTP Basic: status %d", resp.StatusCode)
	}

	// A client registered before the secret was checked was never asked for
	// it: leaving it out still works, sending a wrong one does not.
	app.mu.Lock()
	c := app.state.Clients[clientID]
	c.SecretRequired = false
	app.state.Clients[clientID] = c
	app.mu.Unlock()
	if status, out := exchange(t, srv, codeForm()); status != http.StatusOK {
		t.Fatalf("older client without the secret: %d %v", status, out)
	}
	wrong = codeForm()
	wrong.Set("client_secret", "nope")
	if status, _ := exchange(t, srv, wrong); status != http.StatusUnauthorized {
		t.Fatalf("older client with a wrong secret: status %d, want 401", status)
	}
}

func TestTokenRequestMustMatchTheGrant(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect, "https://client.example/other")
	other := registerClient(t, srv, testRedirect)
	codeForm := func() url.Values {
		return url.Values{
			"grant_type": {"authorization_code"}, "code": {approve(t, srv, clientID)},
			"code_verifier": {testVerifier},
		}
	}

	// redirect_uri: optional, but if sent it is the one the code was issued for.
	mismatch := codeForm()
	mismatch.Set("redirect_uri", "https://client.example/other")
	if status, out := exchange(t, srv, mismatch); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("another registered redirect_uri: %d %v, want 400 invalid_grant", status, out)
	}
	status, out := exchange(t, srv, codeForm())
	refresh, _ := out["refresh_token"].(string)
	if status != http.StatusOK || refresh == "" {
		t.Fatalf("code without redirect_uri or client_id: %d %v", status, out)
	}

	// A refresh token belongs to one client.
	if status, out := exchange(t, srv, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {other}}); status != http.StatusBadRequest || out["access_token"] != nil {
		t.Fatalf("refresh token used by another client: %d %v, want 400", status, out)
	}
	if status, _ := exchange(t, srv, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}}); status != http.StatusOK {
		t.Fatalf("refresh token used by its own client: status %d", status)
	}
}

func TestTokensPerClientAreBounded(t *testing.T) {
	app, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	otherID := registerClient(t, srv, testRedirect)
	otherAccess, _ := issueToken(t, srv, otherID)

	_, refresh := issueToken(t, srv, clientID)
	var last string
	for i := 0; i < maxTokensPerClient+5; i++ {
		var status int
		status, last, refresh = refreshWith(t, srv, refresh)
		if status != http.StatusOK {
			t.Fatalf("refresh %d: status %d", i, status)
		}
	}
	app.mu.Lock()
	own := 0
	for _, rec := range app.state.Tokens {
		if rec.ClientID == clientID {
			own++
		}
	}
	app.mu.Unlock()
	if own != maxTokensPerClient {
		t.Fatalf("client holds %d token records, want the cap of %d", own, maxTokensPerClient)
	}
	if mcpStatus(t, srv, last) != http.StatusOK || mcpStatus(t, srv, otherAccess) != http.StatusOK {
		t.Fatal("the cap dropped the newest token or another client's")
	}
}
