package googleca

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const macKey = "zWNDZM6eQGHWpSRTPal5eIUYFTu7EajVIoguysqZ9wG44nMEtx3MUAsUDkMTQ12W"

// google stands in for the token endpoint and the Public CA API.
type google struct {
	*httptest.Server
	key                     *rsa.PrivateKey
	tokenStatus, keyStatus  int
	b64MacKey               string
	keyFile                 string
	gotPath, gotBearer, jwt string
}

func startGoogle(t *testing.T) *google {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &google{key: key, tokenStatus: 200, keyStatus: 200, b64MacKey: base64.StdEncoding.EncodeToString([]byte(macKey))}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		g.jwt = r.PostFormValue("assertion")
		if r.PostFormValue("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Error("grant type")
		}
		w.WriteHeader(g.tokenStatus)
		io.WriteString(w, `{"access_token":"the-access-token","expires_in":3599,"token_type":"Bearer"}`)
	})
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		g.gotPath, g.gotBearer = r.Method+" "+r.URL.Path, r.Header.Get("Authorization")
		w.WriteHeader(g.keyStatus)
		json.NewEncoder(w).Encode(map[string]string{"name": "projects/p/locations/global/externalAccountKeys/kid-1", "keyId": "kid-1", "b64MacKey": g.b64MacKey})
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	g.keyFile = filepath.Join(t.TempDir(), "key.json")
	data, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "secondphone-test", "private_key_id": "key-1", "client_email": "relay@example.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": g.URL + "/token",
	})
	if err := os.WriteFile(g.keyFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *google) source() *Source {
	return &Source{KeyFile: g.keyFile, Endpoint: g.URL}
}

func TestNewEAB(t *testing.T) {
	g := startGoogle(t)
	// The API's field is bytes that hold base64url text, so JSON encodes it
	// twice. Should Google ever send the key itself, that works too.
	raw, _ := base64.RawURLEncoding.DecodeString(macKey)
	for _, encoded := range []string{g.b64MacKey, base64.StdEncoding.EncodeToString(raw)} {
		g.b64MacKey = encoded
		eab, err := g.source().NewEAB(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if eab.KeyID != "kid-1" || eab.MACKey != macKey {
			t.Fatalf("got %+v", eab)
		}
	}
	if g.gotPath != "POST /v1/projects/secondphone-test/locations/global/externalAccountKeys" || g.gotBearer != "Bearer the-access-token" {
		t.Fatalf("asked %q with %q", g.gotPath, g.gotBearer)
	}
	head, sig, _ := cutLast(g.jwt)
	sum := sha256.Sum256([]byte(head))
	signature, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, sum[:], signature) != nil {
		t.Fatal("the assertion is not signed by the service account")
	}
	claims, _ := base64.RawURLEncoding.DecodeString(strings.Split(g.jwt, ".")[1])
	var c struct {
		Iss, Aud, Scope string
		Iat, Exp        int64
	}
	json.Unmarshal(claims, &c)
	if c.Iss != "relay@example.com" || c.Aud != g.URL+"/token" || c.Scope != "https://www.googleapis.com/auth/cloud-platform" || c.Exp <= c.Iat || c.Exp-c.Iat > 3600 {
		t.Fatalf("claims %+v", c)
	}
}

func cutLast(s string) (string, string, bool) {
	i := strings.LastIndex(s, ".")
	return s[:max(i, 0)], s[i+1:], i > 0
}

// Errors go to the relay's log.
func TestErrorsSayWhatFailedAndHoldNoSecret(t *testing.T) {
	for _, c := range []struct {
		name, want string
		breakIt    func(*google)
	}{
		{"token refused", "Google sign-in: HTTP 400", func(g *google) { g.tokenStatus = 400 }},
		{"no permission", "Google account key: HTTP 403", func(g *google) { g.keyStatus = 403 }},
		{"quota", "Google account key: HTTP 429", func(g *google) { g.keyStatus = 429 }},
		{"unreachable", "Google sign-in: no answer", func(g *google) { g.Close() }},
		{"empty key", "Google account key: unexpected answer", func(g *google) { g.b64MacKey = "" }},
		{"no key file", "service account key file cannot be read", func(g *google) { os.Remove(g.keyFile) }},
		{"key file open to all", "service account key file is open to every user of this machine: chmod 600 it", func(g *google) { os.Chmod(g.keyFile, 0o644) }},
		{"damaged key file", "not a service account key file", func(g *google) { os.WriteFile(g.keyFile, []byte(`{"private_key":"top-secret"`), 0o600) }},
		{"damaged private key", "not a service account key file", func(g *google) {
			os.WriteFile(g.keyFile, []byte(`{"client_email":"relay@example.com","project_id":"p","token_uri":"x","private_key":"top-secret"}`), 0o600)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := startGoogle(t)
			c.breakIt(g)
			eab, err := g.source().NewEAB(context.Background())
			if err == nil || err.Error() != c.want {
				t.Fatalf("got %v, want %s", err, c.want)
			}
			if eab.KeyID != "" || eab.MACKey != "" {
				t.Fatal("an account secret came with the error")
			}
		})
	}
	// What systemd's LoadCredential makes of the file: see account.
	g := startGoogle(t)
	os.Chmod(g.keyFile, 0o440)
	if err := g.source().Check(); err != nil {
		t.Fatal(err)
	}
}
