package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"golang.org/x/crypto/acme"
	"golang.org/x/sys/unix"
)

const defaultRelayAddr = "relay.sp.log8.kr:443"
const stagingACMEURL = "https://acme-staging-v02.api.letsencrypt.org/directory"

// May be set at link time for a development build; see also acmeDirectory.
// Production uses Let's Encrypt's default directory. The cache is separate, but both builds share one identity.
var relayACMEDirectory string

// Set to "1" at link time to leave the first certificate authority out, to try
// the second one on a phone of your own.
var relaySecondCAOnly string

// secondCA is who gives a certificate when the first authority's limit is
// reached. The relay at addr orders it for the phone. With test certificates
// (directory is set) there is none.
func secondCA(addr string, key ed25519.PrivateKey, directory string) *client.SecondAuthority {
	if directory != "" {
		return nil
	}
	second := client.Google(client.Options{RelayAddr: addr, Key: key})
	second.Only = relaySecondCAOnly == "1"
	return second
}

func validDNSName(host string) bool {
	if len(host) > 253 || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func normalizeRelayAddr(raw string) (string, error) {
	if raw == "" {
		raw = defaultRelayAddr
	}
	host, portText, err := net.SplitHostPort(strings.ToLower(strings.TrimSpace(raw)))
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || port < 1 || port > 65535 || !validDNSName(host) {
		return "", errors.New("relay address must be a DNS hostname and port")
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func validRelayHost(pub ed25519.PublicKey, host string) bool {
	_, domain, ok := strings.Cut(host, ".")
	return ok && validDNSName(host) && validDNSName(domain) && client.Host(pub, domain) == host
}

// loadRelayKey creates an identity exactly once. Never replace corrupt state:
// doing so would silently change the public address and break paired clients.
func loadRelayKey(path string) (ed25519.PrivateKey, error) {
	// Android app storage rejects hard links. Serialize creators with a
	// file lock and publish the complete key via an atomic rename.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return nil, err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)

	read := func() (ed25519.PrivateKey, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("relay identity is not a regular file")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if len(b) != ed25519.PrivateKeySize {
			return nil, errors.New("invalid relay identity length")
		}
		k := ed25519.PrivateKey(b)
		if !k.Equal(ed25519.NewKeyFromSeed(k.Seed())) {
			return nil, errors.New("invalid relay identity")
		}
		if err := os.Chmod(path, 0600); err != nil {
			return nil, err
		}
		return k, nil
	}
	key, err := read()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	_, key, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".relay-key-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(key); err != nil {
		tmp.Close()
		return nil, err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err = tmp.Close(); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	return read()
}

// acmeDirectory picks where the certificate comes from. The app sets
// RELAY_ACME=staging when it is signed with a debug key: every fresh install is
// a new name, and test installs once used up part of the weekly limit that all
// phones on the relay share (2026-12-22).
func acmeDirectory(linked, env string) string {
	if env == "staging" {
		return stagingACMEURL
	}
	return linked
}

func relayCertDirectory(stateDir, directoryURL string) string {
	if directoryURL == stagingACMEURL {
		return filepath.Join(stateDir, "relay-certs-staging")
	}
	return filepath.Join(stateDir, "relay-certs-production")
}

// relayLifecycle orders connection and certificate events from two goroutines.
// The phone reports ready only when a live tunnel and usable certificate exist.
type relayLifecycle struct {
	mu                sync.Mutex
	online, certified bool
	expectedHost      string
	errors            chan error
	pub               ed25519.PublicKey
}

// ready says the relay has the phone online and its certificate is issued.
func (r *relayLifecycle) ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online && r.certified
}

func (r *relayLifecycle) onState(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.HasPrefix(state, "online ") {
		host := strings.TrimPrefix(state, "online ")
		if !validRelayHost(r.pub, host) || r.expectedHost != "" && r.expectedHost != host {
			r.online = false
			emit("RELAY_OFFLINE")
			select {
			case r.errors <- errors.New("relay assigned an unexpected hostname"):
			default:
			}
			return
		}
		r.expectedHost = host
		r.online = true
		emit("RELAY_ONLINE")
		if r.certified {
			emit("RELAY_READY")
		}
		return
	}
	r.online = false
	if state == "connecting" {
		emit("RELAY_CONNECTING")
	} else {
		emit("RELAY_OFFLINE")
	}
}

func (r *relayLifecycle) certificateReady() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.certified = true
	emit("CERT_READY=relay")
	if r.online {
		emit("RELAY_READY")
	}
}

func serveRelay(app *App, stateDir, rawAddr string) error {
	address, err := normalizeRelayAddr(rawAddr)
	if err != nil {
		return err
	}
	key, err := loadRelayKey(filepath.Join(stateDir, "relay-device.key"))
	if err != nil {
		return fmt.Errorf("load relay identity: %w", err)
	}
	pub := key.Public().(ed25519.PublicKey)
	// The same key signs this phone's calls to the phones it is a hub for.
	app.setHubKey(key)
	lifecycle := &relayLifecycle{errors: make(chan error, 1), pub: pub}
	l, err := client.Listen(client.Options{RelayAddr: address, Key: key, OnState: lifecycle.onState})
	if err != nil {
		return err
	}
	defer l.Close()
	// Relay retries indefinitely while the Android UI displays the state.
	host, err := l.WaitOnline(context.Background())
	if err != nil {
		return err
	}
	if !validRelayHost(pub, host) {
		return errors.New("relay returned an invalid public hostname")
	}
	app.publicBase = "https://" + host
	emit("PUBLIC_BASE=%s", app.publicBase)
	emit("MCP_URL=%s/mcp", app.publicBase)

	directory := acmeDirectory(relayACMEDirectory, os.Getenv("RELAY_ACME"))
	cacheDir := relayCertDirectory(stateDir, directory)
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return err
	}
	// Another relay can be tried next to this one (relay_trial.go).
	app.setRelay(address, os.Getenv("RELAY_OWNER"), app.relayTrialOpener(pub, relayTrialServer{
		listen: func(addr string, onState func(string)) (*client.Listener, error) {
			return client.Listen(client.Options{RelayAddr: addr, Key: key, OnState: onState})
		},
		tls: func(addr, h string) *tls.Config {
			return client.CertManager(client.CertOptions{Host: h, CacheDir: cacheDir, Directory: directory, Second: secondCA(addr, key, directory)})
		},
		check: func(ctx context.Context, h string) error {
			if directory == stagingACMEURL {
				return probeStagingHealth(ctx, h)
			}
			return probeOwnHealth(h)(ctx)
		},
		retry: relayRetryEvery,
	}))
	tlsCfg := client.CertManager(client.CertOptions{Host: host, CacheDir: cacheDir, Directory: directory, Second: secondCA(address, key, directory)})
	// The connection limiter wraps TLS connections, so net/http does not
	// negotiate HTTP/2 automatically. Keep HTTP/1.1 and the ACME challenge.
	tlsCfg.NextProtos = []string{"http/1.1", acme.ALPNProto}
	app.files.setTLS(host, tlsCfg)
	public := limitListener(tls.NewListener(l, tlsCfg), maxPublicConns)
	defer public.Close()
	go func() { lifecycle.errors <- newPublicServer(app).Serve(public) }()
	go warmRelayCert(tlsCfg, host, lifecycle, app.net.certWakeCh())
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		if directory == stagingACMEURL {
			return // nothing trusts a staging certificate, this check included
		}
		if err := watchSelf(ctx, probeOwnHealth(host), lifecycle.ready, selfProbeEvery, selfProbeLimit); err != nil {
			select {
			case lifecycle.errors <- err:
			default:
			}
		}
	}()
	return <-lifecycle.errors
}

// certHello matches modern TLS clients so warming uses the same ECDSA
// certificate rather than needlessly issuing an additional RSA certificate.
func certHello(host string) *tls.ClientHelloInfo {
	return &tls.ClientHelloInfo{
		ServerName:       host,
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedCurves:  []tls.CurveID{tls.CurveP256},
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		SupportedProtos:  []string{"http/1.1"},
	}
}

func warmRelayCert(cfg *tls.Config, host string, lifecycle *relayLifecycle, wake <-chan struct{}) {
	emit("CERT_PROVISIONING=relay")
	backoff := 10 * time.Second
	hello := certHello(host)
	for {
		_, err := cfg.GetCertificate(hello)
		if err == nil {
			lifecycle.certificateReady()
			return
		}
		text, wait := relayCertFailure(err, host, backoff, time.Now())
		emit("CERT_ERROR=%s", text)
		select {
		case <-time.After(wait):
		case <-wake:
		}
		backoff = min(2*backoff, certMaxBackoff)
	}
}

// certLimitReminder is how often a phone that waits for a limit says so again.
// Asking CertManager again before the limit passes does not reach the CA.
const certLimitReminder = 30 * time.Minute

// relayCertFailure words a failed request for the app and the setup command,
// which look for "rate limit" and the time after it, and says how long to wait.
func relayCertFailure(err error, host string, backoff time.Duration, now time.Time) (string, time.Duration) {
	var limited *client.RateLimitError
	if errors.As(err, &limited) {
		wait := max(limited.RetryAt.Sub(now), 0) + time.Second
		return limited.Error(), min(wait, certLimitReminder)
	}
	return formatCertError(errors.New(strings.ReplaceAll(err.Error(), host, "this phone"))), backoff
}
