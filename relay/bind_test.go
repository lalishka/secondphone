package relay_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

const (
	testEABKey = "zWNDZM6eQGHWpSRTPal5eIUYFTu7EajVIoguysqZ9wG44nMEtx3MUAsUDkMTQ12W"
	testEABID  = "secret-key-id"
)

// bindHarness is a relay that offers the second authority, with a stand-in for
// the call that gets an account secret.
type bindHarness struct {
	*harness
	asked      atomic.Int32
	fail       atomic.Bool
	log        logLines
	state      string
	newAccount string
}

func startBindRelay(t *testing.T, cfg server.SecondCA) *bindHarness {
	t.Helper()
	b := &bindHarness{state: filepath.Join(t.TempDir(), "second-ca.json")}
	mux := http.NewServeMux()
	acmeServer := httptest.NewServer(mux)
	t.Cleanup(acmeServer.Close)
	b.newAccount = acmeServer.URL + "/new-account"
	mux.HandleFunc("/directory", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"newNonce": acmeServer.URL + "/nonce", "newAccount": b.newAccount, "newOrder": acmeServer.URL + "/order"})
	})
	cfg.Directories = map[string]string{proto.GoogleCA: acmeServer.URL + "/directory"}
	cfg.NewEAB = func(context.Context, string) (acme.EAB, error) {
		b.asked.Add(1)
		if b.fail.Load() {
			return acme.EAB{}, errors.New("HTTP 403")
		}
		return acme.EAB{KeyID: testEABID, MACKey: testEABKey}, nil
	}
	if cfg.StateFile == "" {
		cfg.StateFile = b.state
	}
	b.state = cfg.StateFile
	b.harness = startRelayWith(t, server.Config{Logf: b.log.logf, SecondCA: &cfg})
	b.enable(t, proto.GoogleCA+"\n")
	return b
}

func (b *bindHarness) enable(t *testing.T, contents string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "second-ca")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.srv.LoadSecondCAFile(path); err != nil {
		t.Fatal(err)
	}
}

func (b *bindHarness) options(key ed25519.PrivateKey) client.Options {
	return client.Options{RelayAddr: b.relayAddr, ControlHost: control, Key: key, TLS: &tls.Config{RootCAs: b.ca.pool}}
}

func (b *bindHarness) bind(key ed25519.PrivateKey, account *ecdsa.PrivateKey) (json.RawMessage, error) {
	return client.BindAccount(context.Background(), b.options(key), proto.GoogleCA, account.Public())
}

func accountKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func refusal(t *testing.T, err error) *client.BindError {
	t.Helper()
	var refused *client.BindError
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want a refusal", err)
	}
	return refused
}

// The answer is a binding for the phone's own account key (RFC 8555 7.3.4), and
// nothing that made it is sent, logged or kept.
func TestBindingIsForThePhonesKeyAndTheSecretStaysOnTheRelay(t *testing.T) {
	b := startBindRelay(t, server.SecondCA{})
	key, account := newKey(t), accountKey(t)
	host, _ := b.startPhone(t, key, "ok")
	raw, err := b.bind(key, account)
	if err != nil {
		t.Fatal(err)
	}
	var jws struct{ Protected, Payload, Signature string }
	if err := json.Unmarshal(raw, &jws); err != nil {
		t.Fatal(err)
	}
	part := func(s string) []byte {
		out, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	mac := hmac.New(sha256.New, part(testEABKey))
	mac.Write([]byte(jws.Protected + "." + jws.Payload))
	if !hmac.Equal(mac.Sum(nil), part(jws.Signature)) {
		t.Fatal("the binding is not signed with the account secret")
	}
	var head struct{ Alg, Kid, URL string }
	json.Unmarshal(part(jws.Protected), &head)
	if head.Alg != "HS256" || head.Kid != testEABID || head.URL != b.newAccount {
		t.Fatalf("protected header %+v", head)
	}
	var jwk struct{ X, Y string }
	json.Unmarshal(part(jws.Payload), &jwk)
	want, err := account.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if got := append(append([]byte{4}, part(jwk.X)...), part(jwk.Y)...); string(got) != string(want) {
		t.Fatal("the binding is for another key")
	}

	state, err := os.ReadFile(b.state)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(b.state); info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode %v", info.Mode())
	}
	b.log.mu.Lock()
	logged := strings.Join(b.log.lines, "\n")
	b.log.mu.Unlock()
	kept := logged + string(state)
	if strings.Contains(string(raw), testEABKey) {
		t.Fatal("the secret was sent to the phone")
	}
	id := strings.TrimSuffix(host, "."+domain)
	for name, secret := range map[string]string{"account secret": testEABKey, "key ID": testEABID, "binding": jws.Signature, "address": "127.0.0.1"} {
		if strings.Contains(kept, secret) {
			t.Errorf("the %s is in the log or the state file", name)
		}
	}
	if strings.Contains(logged, id) {
		t.Error("the whole phone ID is in the log")
	}
	if !strings.Contains(kept, "second CA account given to phone "+id[:6]) {
		t.Errorf("nothing says that an account was given:\n%s", kept)
	}
}

func TestBindingIsRefused(t *testing.T) {
	t.Run("without a tunnel", func(t *testing.T) {
		b := startBindRelay(t, server.SecondCA{})
		_, err := b.bind(newKey(t), accountKey(t))
		if r := refusal(t, err); r.Code != proto.BindNotOnline {
			t.Fatal(r)
		}
	})
	t.Run("while switched off, and again after switching on", func(t *testing.T) {
		b := startBindRelay(t, server.SecondCA{})
		key := newKey(t)
		b.startPhone(t, key, "ok")
		for _, off := range []string{"", "# google\n", " \n"} {
			b.enable(t, off)
			_, err := b.bind(key, accountKey(t))
			if r := refusal(t, err); r.Code != proto.BindOff {
				t.Fatalf("%q: %v", off, r)
			}
		}
		b.enable(t, proto.GoogleCA+"\n")
		if _, err := b.bind(key, accountKey(t)); err != nil {
			t.Fatal(err)
		}
		// Taking the file away is the quickest way to stop, so it has to work.
		if err := b.srv.LoadSecondCAFile(filepath.Join(t.TempDir(), "gone")); err != nil {
			t.Fatal(err)
		}
		_, err := b.bind(key, accountKey(t))
		if r := refusal(t, err); r.Code != proto.BindOff {
			t.Fatal(r)
		}
	})
	t.Run("by a relay without a second authority", func(t *testing.T) {
		h := startRelay(t)
		b := &bindHarness{harness: h}
		key := newKey(t)
		h.startPhone(t, key, "ok")
		if _, err := b.bind(key, accountKey(t)); !errors.Is(err, client.ErrBindUnsupported) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("signed by another key", func(t *testing.T) {
		b := startBindRelay(t, server.SecondCA{})
		victim, attacker := newKey(t), newKey(t)
		b.startPhone(t, victim, "ok")
		forged := append(ed25519.PrivateKey(nil), attacker...)
		copy(forged[32:], victim.Public().(ed25519.PublicKey))
		_, err := b.bind(forged, accountKey(t))
		if r := refusal(t, err); r.Code != proto.BindBad {
			t.Fatal(r)
		}
	})
	t.Run("for another kind of account key", func(t *testing.T) {
		b := startBindRelay(t, server.SecondCA{})
		key := newKey(t)
		b.startPhone(t, key, "ok")
		_, err := client.BindAccount(context.Background(), b.options(key), proto.GoogleCA, newKey(t).Public())
		if r := refusal(t, err); r.Code != proto.BindBad {
			t.Fatal(r)
		}
	})
	t.Run("for an authority this relay does not know", func(t *testing.T) {
		b := startBindRelay(t, server.SecondCA{})
		path := filepath.Join(t.TempDir(), "on")
		if err := os.WriteFile(path, []byte("another\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := b.srv.LoadSecondCAFile(path); err == nil {
			t.Fatal("unknown authority accepted")
		}
	})
}

func TestBindingLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  server.SecondCA
		// phones that ask once each, and how often the first of them asks before
		phones, repeats int
	}{
		{"for one phone", server.SecondCA{PerPhone: 2, PerIPHour: 100}, 0, 2},
		{"for one address", server.SecondCA{PerIPHour: 2}, 2, 0},
		{"for an hour", server.SecondCA{PerHour: 2, PerIPHour: 100}, 2, 0},
		{"for a day", server.SecondCA{PerDay: 2, PerIPHour: 100}, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
			b := startBindRelay(t, c.cfg)
			last := newKey(t)
			b.startPhone(t, last, "ok")
			for range c.repeats {
				if _, err := b.bind(last, accountKey(t)); err != nil {
					t.Fatal(err)
				}
			}
			for range c.phones {
				key := newKey(t)
				b.startPhone(t, key, "ok")
				if _, err := b.bind(key, accountKey(t)); err != nil {
					t.Fatal(err)
				}
			}
			_, err := b.bind(last, accountKey(t))
			if r := refusal(t, err); r.Code != proto.BindLimit || r.RetryAfter <= 0 {
				t.Fatalf("%+v", r)
			}
			if n := b.asked.Load(); n != 2 {
				t.Fatalf("asked the authority %d times, want 2", n)
			}
			if len(b.log.limits()) == 0 {
				t.Fatal("the limit is not in the log")
			}
			if c.cfg.PerIPHour == 2 {
				return // counted by address, which is never written down
			}
			// A restart must not hand out the same number again.
			again := startBindRelay(t, c.cfg)
			again.startPhone(t, last, "ok")
			_, err = again.bind(last, accountKey(t))
			if r := refusal(t, err); r.Code != proto.BindLimit {
				t.Fatalf("after a restart: %+v", r)
			}
		})
	}
}

func TestBindingAskedAgainWithTheSameKeyIsTheSameOne(t *testing.T) {
	b := startBindRelay(t, server.SecondCA{PerPhone: 1, PerIPHour: 2})
	key, account := newKey(t), accountKey(t)
	b.startPhone(t, key, "ok")
	first, err := b.bind(key, account)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 { // the answer got lost on the way
		again, err := b.bind(key, account)
		if err != nil || string(again) != string(first) {
			t.Fatalf("got %s, %v", again, err)
		}
	}
	if n := b.asked.Load(); n != 1 {
		t.Fatalf("asked the authority %d times, want 1", n)
	}
}

func TestBindingFailuresDoNotUseUpThePhonesShare(t *testing.T) {
	b := startBindRelay(t, server.SecondCA{PerPhone: 1, PerIPHour: 100})
	key := newKey(t)
	b.startPhone(t, key, "ok")
	b.fail.Store(true)
	for range 3 {
		_, err := b.bind(key, accountKey(t))
		if r := refusal(t, err); r.Code != proto.BindFailed || r.RetryAfter <= 0 {
			t.Fatalf("%+v", r)
		}
	}
	b.fail.Store(false)
	if _, err := b.bind(key, accountKey(t)); err != nil {
		t.Fatal(err)
	}
}

// Counts that cannot be read or written must not turn into no limit at all.
func TestBindingNeedsItsCounts(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(state, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{state, filepath.Join(t.TempDir(), "missing", "state.json")} {
		b := startBindRelay(t, server.SecondCA{StateFile: path})
		key := newKey(t)
		b.startPhone(t, key, "ok")
		_, err := b.bind(key, accountKey(t))
		if r := refusal(t, err); r.Code != proto.BindFailed {
			t.Fatal(r)
		}
		if b.asked.Load() != 0 {
			t.Fatal("asked the authority without counting")
		}
	}
}

// What is signed for the tunnel is no proof here, and the other way round.
func TestBindMessageIsItsOwn(t *testing.T) {
	account, err := x509.MarshalPKIXPublicKey(accountKey(t).Public())
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, 32)
	if strings.HasPrefix(string(proto.BindMessage(nonce, control, proto.GoogleCA, account)), string(proto.SignedMessage(nil, control))) {
		t.Fatal("the two messages start alike")
	}
}

func TestTheLogSaysWhenTheSecondAuthorityIsSwitched(t *testing.T) {
	var log logLines
	h := startRelayWith(t, server.Config{Logf: log.logf, SecondCA: &server.SecondCA{StateFile: filepath.Join(t.TempDir(), "state")}})
	path := filepath.Join(t.TempDir(), "on")
	for _, content := range []string{"", "google\n", "google\n", "# later\n", ""} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.srv.LoadSecondCAFile(path); err != nil {
			t.Fatal(err)
		}
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if got := strings.Join(log.lines, "|"); got != "second CA: google|second CA: off" {
		t.Fatalf("log: %s", got)
	}
}
