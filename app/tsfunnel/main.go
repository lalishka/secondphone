package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// AuthCodeRecord has no challenge method: S256 is the only one accepted.
type AuthCodeRecord struct {
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	ExpiresAt     int64
}

const (
	// maxUnlinkedClients bounds the registrations that never finished pairing.
	// Registering is open to anyone who can reach the endpoint, so without a
	// bound the state file would grow for as long as someone keeps posting.
	maxUnlinkedClients = 50
	// maxRegisterBody bounds a single registration for the same reason.
	maxRegisterBody = 16 << 10
)

type App struct {
	mu        sync.Mutex
	statePath string
	state     PersistedState
	// stateReadOnly is set when the state file exists but could neither be
	// read nor moved aside. Nothing is written over it.
	stateReadOnly bool
	// unsaved are the revokes that are not on disk yet (revoke.go).
	unsaved     unsavedRevokes
	devices     map[string]*deviceGrant
	authCodes   map[string]AuthCodeRecord
	localRPCURL string
	// link seals everything exchanged with the Android app over loopback.
	link       *localLink
	publicBase string
	httpClient *http.Client
	// longHTTPClient waits for the actions with a longer budget (read_list).
	longHTTPClient *http.Client

	// pairingCode returns the 6-digit code currently shown in the Android app.
	// It is looked up on every approval so rotating it in the app takes effect
	// immediately, without restarting this process.
	pairingCode func() (string, error)
	now         func() time.Time
	window      windowCache

	// Pairing attempts are limited globally, not per remote address: traffic
	// arrives through the relay, and a per-IP limit would not slow a
	// distributed guesser anyway.
	pairFailures    int
	pairLastFailure time.Time
	pairLockedUntil time.Time

	// bodyTimeout is how long a request body may take to arrive.
	bodyTimeout time.Duration

	// Android persists pause. Only recovery and minimal status remain
	// available to existing MCP clients while it is on.
	paused atomic.Bool
	// pauses counts them, so that a run notices one that was over before it looked.
	pauses atomic.Int64
	// hubUpdates: the hub may start this phone's update (the app's setting, update_gate.go).
	hubUpdates atomic.Bool
	// agentConn: a connected AI may approve and revoke connections (the app's
	// setting, connections.go). Off unless the app says otherwise.
	agentConn atomic.Bool
	// agentWindowUntil ends the window an AI opened for a new connection, and
	// agentTries are its wrong numbers of the last hour. Guarded by mu.
	agentWindowUntil time.Time
	// hubInvite is the one hub an AI lets in for a few minutes (hub_join.go).
	hubInvite  *hubInvite
	agentTries []agentTry

	webhooks *webhookSender
	lease    *screenLease
	// scripts are the saved scripts (scripts.json next to the state file).
	scripts *scriptStore
	recipes []recipeSpec
	// recipeCode is the code each built-in recipe runs (shippedRecipeCode).
	recipeCode func(name string) string
	// activity is the owner's record of tool calls and access changes
	// (mcp-activity.jsonl next to the state file).
	activity *activityLog
	// updates passes on that there is a newer DroidPod.
	updates updateNotices
	// phoneApproval is the one consent waiting for the owner's tap on the
	// phone; phoneApprovalBlockedUntil ends the fallback to the code after a
	// contested request (phone_approval.go).
	phoneApproval             *phoneApproval
	phoneApprovalBlockedUntil time.Time
	// usbArmedAt / usbArmedUntil: the window in which the app's adb-only
	// provider may approve one phone request (usb_approval.go).
	usbArmedAt    time.Time
	usbArmedUntil time.Time
	// usbTicket is the SHA-256 (hex) of the one-time ticket the computer
	// armed with; usbBrowser the SHA-256 of the cookie the claim link gave
	// the browser that brought it (usb_approval.go).
	usbTicket  string
	usbBrowser string
	// ownerGate orders approvals against Revoke All: an approval holds it
	// shared while it gives access (unlessRevoked), Revoke All holds it
	// exclusively while it takes all access away.
	ownerGate sync.RWMutex
	// authGen changes on every Revoke All; a caller authenticated under an
	// earlier generation is no longer valid (see callerRevoked).
	authGen atomic.Uint64
	// runs are the in-flight MCP requests and scripts, by client, so Revoke
	// All and Revoke stop them where they stand.
	runsMu sync.Mutex
	runs   map[uint64]activeRun
	runSeq uint64
	net    *networkManager
	// hub is the signing key and memory of calls between phones (hub.go);
	// hubClient sends them and hubURL, set by tests, says where.
	hub       hubRuntime
	hubClient *http.Client
	hubURL    func(host string) string
	// relay is the relay in use and the one an AI tries (relay_trial.go).
	relay relayRuntime
	// files are the files on their way to and from the phone (files.go).
	files *fileStore
}

func randomB64(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256B64(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func setupAndroidNetworkEnv() {
	// Android lacks /etc/resolv.conf; configure Go pure-Go DNS resolver to use
	// Android's active LinkProperties DNS servers first, with real-response
	// failover to interleaved IPv4/IPv6 public DNS and IP-literal DoH.
	updateAndroidDNS(os.Getenv("ANDROID_DNS"))
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial:     androidDNS.Dial,
	}

	// Ensure Android Conscrypt / system CA certs are visible to Go's crypto/x509.
	if os.Getenv("SSL_CERT_DIR") == "" {
		candidates := []string{
			"/apex/com.android.conscrypt/cacerts",
			"/system/etc/security/cacerts",
		}
		var found []string
		for _, dir := range candidates {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				found = append(found, dir)
			}
		}
		if len(found) > 0 {
			_ = os.Setenv("SSL_CERT_DIR", strings.Join(found, ":"))
		}
	}

	// Quick sanity check on system cert pool
	if pool, err := x509.SystemCertPool(); err != nil || pool == nil {
		log.Printf("[WARN] SystemCertPool init: err=%v", err)
	}
}

func newApp(stateDir, localRPCURL, localSecret string) *App {
	a := &App{
		statePath:      filepath.Join(stateDir, "mcp-state.json"),
		devices:        make(map[string]*deviceGrant),
		authCodes:      make(map[string]AuthCodeRecord),
		localRPCURL:    localRPCURL,
		link:           newLocalLink(localSecret),
		httpClient:     &http.Client{Timeout: phoneRPCTimeout},
		longHTTPClient: &http.Client{Timeout: longPhoneRPCTimeout},
		now:            time.Now,
		bodyTimeout:    publicBodyTimeout,
		runs:           make(map[uint64]activeRun),
		// A hub call is never sent again to wherever a redirect points.
		hubClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	a.hub.scriptsKick = make(chan struct{}, 1)
	a.authGen.Store(1)
	a.recipes = loadRecipeCatalog()
	a.recipeCode = shippedRecipeCode
	a.scripts = newScriptStore(filepath.Join(stateDir, scriptsFileName), func() time.Time { return a.now() })
	a.clearSavedRecipes()
	a.activity = newActivityLog(filepath.Join(stateDir, activityFileName), func() time.Time { return a.now() })
	a.pairingCode = a.fetchPairingCode
	a.webhooks = newWebhookSender(a.isPaused)
	a.lease = newScreenLease(func() time.Time { return a.now() })
	a.files = newFileStore(a, stateDir)
	a.net = newNetworkManager(os.Getenv("ANDROID_IFACES"), os.Getenv("ANDROID_DEFAULT_IFACE"))
	a.net.changed = a.files.networkChanged
	// Like the app's switch: on unless the owner turned it off (owner decision 2026-12-22).
	a.hubUpdates.Store(true)
	a.loadState()
	return a
}

func (a *App) baseURL(r *http.Request) string {
	if r != nullRequest {
		if base := servedBase(r.Context()); base != "" {
			return base
		}
	}
	if a.publicBase != "" {
		return a.publicBase
	}
	if r != nullRequest && r.Host != "" {
		return "https://" + r.Host
	}
	return "https://localhost"
}

var nullRequest *http.Request = nil

func setCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, MCP-Protocol-Version, Mcp-Session-Id")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	setCORS(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) authenticateBearer(r *http.Request) (rpcCaller, bool) {
	// HTTP authentication schemes are case-insensitive. The token is not.
	scheme, credentials, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return rpcCaller{}, false
	}
	tok := strings.TrimSpace(credentials)
	if tok == "" {
		return rpcCaller{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.state.Tokens[tokenHash(tok)]
	if !ok {
		return rpcCaller{}, false
	}
	if rec.ExpiresAt == 0 || a.now().UnixMilli() > rec.ExpiresAt {
		return rpcCaller{}, false
	}
	caller := rpcCaller{ClientID: rec.ClientID, Scope: rec.Scope, TokenHash: tokenHash(tok), AuthGen: a.authGen.Load()}
	if c, ok := a.state.Clients[rec.ClientID]; ok {
		caller.ClientName = c.ClientName
	}
	return caller, true
}

func (a *App) checkBearer(r *http.Request) bool {
	_, ok := a.authenticateBearer(r)
	return ok
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		setCORS(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	log.Printf("[HTTP] %s %s", methodLabel(r.Method), routeLabel(r.URL.Path))

	switch r.URL.Path {
	case "/", "/health":
		a.handleHealth(w, r)
		return
	case "/favicon.ico":
		serveIcon(w, r, "image/x-icon", secondPhoneFaviconICO)
		return
	case "/favicon.png":
		serveIcon(w, r, "image/png", secondPhoneFaviconPNG)
		return
	case "/apple-touch-icon.png", "/apple-touch-icon-precomposed.png":
		serveIcon(w, r, "image/png", secondPhoneTouchIcon)
		return
	case "/logo.png":
		serveIcon(w, r, "image/png", secondPhoneLogo)
		return
	case "/icon.png":
		serveIcon(w, r, "image/png", secondPhoneIconPNG)
		return
	case "/favicon.svg", "/icon.svg":
		serveIcon(w, r, "image/svg+xml", secondPhoneIconSVG)
		return
	case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		a.handleResourceMetadata(w, r)
		return
	case "/.well-known/oauth-authorization-server", "/.well-known/openid-configuration":
		a.handleServerMetadata(w, r)
		return
	case "/oauth/device":
		a.handleDevice(w, r)
		return
	case "/oauth/verify":
		a.handleVerify(w, r)
		return
	case "/oauth/register":
		a.handleRegister(w, r)
		return
	case "/oauth/authorize":
		a.handleAuthorize(w, r)
		return
	case "/oauth/token":
		a.handleToken(w, r)
		return
	case "/oauth/phone-wait":
		a.handlePhoneWait(w, r)
		return
	case "/oauth/usb-claim":
		a.handleUsbClaim(w, r)
		return
	case hubJoinPath:
		a.handleHubJoin(w, r)
		return
	case "/mcp":
		if a.handleMCP(w, r) {
			return
		}
	default:
		if strings.HasPrefix(r.URL.Path, filePrefix) && a.files.serve(w, r, true) {
			return
		}
	}

	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "path": r.URL.Path})
}

// agentConnAtLaunch: the owner's switch for phone_connections, so it holds from
// the first call after a restart.
func agentConnAtLaunch() bool { return os.Getenv("SECONDPHONE_AGENT_CONNECTIONS") == "1" }

func pausedAtLaunch() bool {
	return os.Getenv("SECONDPHONE_PAUSED") == "1" || os.Getenv("DROIDPOD_PAUSED") == "1"
}

func main() {
	setupAndroidNetworkEnv()

	stateDir := os.Getenv("TS_STATE_DIR")
	if stateDir == "" {
		stateDir = "./tsnet-state"
	}
	_ = os.MkdirAll(stateDir, 0700)

	localRPC := os.Getenv("LOCAL_RPC_URL")
	if localRPC == "" {
		localRPC = "http://127.0.0.1:19787/rpc"
	}
	localSecret := os.Getenv("LOCAL_SECRET")

	setEventTag(localSecret)

	app := newApp(stateDir, localRPC, localSecret)
	// The app passes the persisted kill-switch state, so a restart of this
	// process never silently resumes a paused server.
	app.setPaused(pausedAtLaunch())
	app.setAgentConnections(agentConnAtLaunch())

	// Started before the relay connects, which can take long: the app must be
	// able to pause and revoke whatever state this process is in.
	controlAddr := os.Getenv("LOCAL_CONTROL_ADDR")
	if controlAddr == "" {
		controlAddr = defaultControlAddr
	}
	go app.serveControl(controlAddr)
	go app.hubScriptsLoop(context.Background())

	if err := serveRelay(app, stateDir, os.Getenv("RELAY_ADDR")); err != nil {
		emit("RELAY_OFFLINE")
		log.Fatalf("relay server failed: %v", err)
	}
}

const (
	certMaxBackoff  = 10 * time.Minute
	certMaxErrorLen = 200
)

var certURLPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// formatCertError removes URL paths/queries (keeping only host) and flattens
// whitespace so CERT_ERROR and logs stay concise without leaking URL paths or
// query parameters.
func formatCertError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.Join(strings.Fields(err.Error()), " ")
	msg = certURLPattern.ReplaceAllStringFunc(msg, func(raw string) string {
		trimmed := strings.TrimRight(raw, ".,:;)]}")
		suffix := raw[len(trimmed):]
		u, uerr := url.Parse(trimmed)
		if uerr != nil || u.Host == "" {
			return "[redacted-url]" + suffix
		}
		return u.Host + suffix
	})
	return clipText(strings.TrimSpace(msg), certMaxErrorLen)
}
