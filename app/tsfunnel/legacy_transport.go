//go:build !android || legacy

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/localapi"
	"tailscale.com/tsnet"
	"tailscale.com/tsweb"
)

func init() {
	// Tailscale omits ipn/localapi/cert.go on GOOS=android; register the ACME cert
	// handler directly using the public LocalBackend().GetCertPEMWithValidity API
	// so tsnet.ListenFunnel can automatically provision Let's Encrypt TLS certs on Android.
	// Other platforms (host-side `go test`) already ship the handler, and a second
	// registration panics.
	if runtime.GOOS != "android" {
		return
	}
	localapi.Register("cert/", func(h *localapi.Handler, w http.ResponseWriter, r *http.Request) {
		if !h.PermitWrite && !h.PermitCert {
			http.Error(w, "cert access denied", http.StatusForbidden)
			return
		}
		domain, ok := strings.CutPrefix(r.URL.Path, "/localapi/v0/cert/")
		if !ok || domain == "" {
			http.Error(w, "invalid cert domain", http.StatusBadRequest)
			return
		}
		var minValidity time.Duration
		if s := r.URL.Query().Get("min_validity"); s != "" {
			if d, err := time.ParseDuration(s); err == nil {
				minValidity = d
			}
		}
		pair, err := h.LocalBackend().GetCertPEMWithValidity(r.Context(), domain, minValidity)
		if err != nil {
			log.Printf("[ACME] GetCertPEMWithValidity(%s) error: %s", domain, formatCertError(err))
			if hs, ok := errors.AsType[tsweb.HTTPStatuser](err); ok {
				resp := hs.HTTPStatus()
				maps.Copy(w.Header(), resp.Header)
				http.Error(w, resp.Msg, resp.Code)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Query().Get("type") {
		case "", "crt", "cert":
			_, _ = w.Write(pair.CertPEM)
		case "key":
			_, _ = w.Write(pair.KeyPEM)
		case "pair":
			_, _ = w.Write(pair.KeyPEM)
			_, _ = w.Write(pair.CertPEM)
		default:
			http.Error(w, "invalid type", http.StatusBadRequest)
		}
	})
}

func init() {
	// Register a localapi hook so tsfunnel can ask its own tsnet LocalBackend
	// to poll netmon and rebind magicsock sockets when Android reports a
	// network change or the watchdog detects a stuck connection.
	localapi.Register(localRebindPath, func(h *localapi.Handler, w http.ResponseWriter, r *http.Request) {
		if !h.PermitWrite {
			http.Error(w, "rebind denied", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		lb := h.LocalBackend()
		if lb == nil {
			http.Error(w, "backend unavailable", http.StatusServiceUnavailable)
			return
		}
		if nm := lb.NetMon(); nm != nil {
			nm.InjectEvent()
		}
		if lb.MagicConn() != nil {
			if err := lb.DebugRebind(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	})
}

// triggerLocalRebind calls the in-process localapi rebind hook on lc.
func triggerLocalRebind(ctx context.Context, lc *local.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://local-tailscaled.sock/localapi/v0/"+localRebindPath, nil)
	if err != nil {
		return err
	}
	resp, err := lc.DoLocalRequest(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("localapi rebind status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func serveLegacy(app *App, mode, hostname, stateDir string) {
	srv := &tsnet.Server{
		Hostname: hostname,
		Dir:      stateDir,
		AuthKey:  os.Getenv("TS_AUTHKEY"),
		UserLogf: userLogf,
	}
	defer srv.Close()

	// Up blocks until the node is logged in. Exiting on a short timeout would
	// restart the process and replace the login URL every few minutes, while
	// the user may only get to tap it much later; the long timeout just makes
	// sure a login URL that has gone stale is eventually reissued.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	st, err := srv.Up(ctx)
	cancel()
	if err != nil {
		code := classifyStartError(err)
		emit("TS_START_ERROR=%s", code)
		log.Fatalf("tsnet.Up failed (%s)", code)
	}
	dnsName := strings.TrimSuffix(st.Self.DNSName, ".")
	app.publicBase = "https://" + dnsName
	emit("PUBLIC_BASE=%s", app.publicBase)
	emit("MCP_URL=%s/mcp", app.publicBase)

	lc, err := srv.LocalClient()
	if err != nil {
		log.Fatalf("tsnet.LocalClient failed: %v", err)
	}

	app.net.setRebind(func(ctx context.Context) error {
		return triggerLocalRebind(ctx, lc)
	})

	// Webhooks to other tailnet devices leave through this node.
	app.webhooks.setTailnet(srv.Dial, func(ctx context.Context, host string) []netip.Addr {
		st, err := lc.Status(ctx)
		if err != nil {
			return nil
		}
		return tailnetPeerAddrs(st, host)
	})

	var ln net.Listener
	if mode == modeTailnet {
		ln = listenTailnet(srv, lc)
	} else {
		ln = listenFunnel(srv, lc)
	}
	defer ln.Close()

	serveErr := make(chan error, 2)
	public := limitListener(ln, maxPublicConns)
	go func() { serveErr <- newPublicServer(app).Serve(public) }()

	// Monitor runtime Tailscale health: detect key expiry / NeedsLogin,
	// trigger a rebind if stuck offline, and recycle the process if recovery
	// still fails so BridgeService brings up a clean session.
	watchdogCtx, watchdogCancel := context.WithCancel(context.Background())
	defer watchdogCancel()
	wd := newTSWatchdog(
		app.now,
		app.net.isOnline,
		app.net.rebind,
		lc.StartLoginInteractive,
		func(reason string) {
			select {
			case serveErr <- fmt.Errorf("watchdog restart: %s", reason):
			default:
			}
			_ = public.Close()
		},
	)
	app.watchdog.Store(wd)
	go wd.run(watchdogCtx, lc, watchdogPollInterval)

	// Provision the Let's Encrypt cert up front so the first client request
	// does not stall on ACME, and so the app can show progress meanwhile.
	go func() {
		warmCert(lc, dnsName, app.net.certWakeCh())
		if mode == modeTailnet {
			emit("READY Tailnet-only listening on %s/mcp", app.publicBase)
		} else {
			emit("READY Funnel listening on %s/mcp", app.publicBase)
		}
	}()

	if err := <-serveErr; err != nil {
		log.Fatalf("http.Serve failed: %v", err)
	}
}

// listenFunnel blocks until the Funnel listener is up. Funnel being disabled
// for the tailnet is a state the user fixes in the Tailscale admin console,
// so it is reported (FUNNEL_ERROR / FUNNEL_HELP_URL) and retried in place
// instead of exiting, which would tear the tsnet node down every few seconds.
func listenFunnel(srv *tsnet.Server, lc *local.Client) net.Listener {
	lastMsg := ""
	for {
		ln, err := srv.ListenFunnel("tcp", ":443")
		if err == nil {
			emit("FUNNEL_LISTENING")
			return ln
		}
		if msg := err.Error(); msg != lastMsg {
			lastMsg = msg
			emit("FUNNEL_ERROR=%s", msg)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			if resp, qerr := lc.QueryFeature(ctx, "funnel"); qerr == nil && resp != nil && resp.URL != "" {
				emit("FUNNEL_HELP_URL=%s", resp.URL)
			}
			cancel()
		}
		time.Sleep(5 * time.Second)
	}
}

// listenTailnet blocks until the tailnet-only HTTPS listener is up. It serves
// the same handler with the same Let's Encrypt certificate as Funnel mode,
// but only devices of the tailnet can connect. HTTPS being disabled for the
// tailnet is reported (TAILNET_ERROR) and retried, like a missing Funnel.
func listenTailnet(srv *tsnet.Server, lc *local.Client) net.Listener {
	lastMsg := ""
	for {
		// An earlier run in Funnel mode leaves its Funnel switch in the node's
		// stored serve config. Clear it first, so the node stops accepting
		// public traffic before the private listener comes up.
		err := disableFunnel(lc)
		if err != nil {
			err = fmt.Errorf("could not switch Funnel off: %w", err)
		} else {
			var ln net.Listener
			if ln, err = srv.ListenTLS("tcp", ":443"); err == nil {
				emit("TAILNET_LISTENING")
				return ln
			}
		}
		if msg := err.Error(); msg != lastMsg {
			lastMsg = msg
			emit("TAILNET_ERROR=%s", msg)
		}
		time.Sleep(5 * time.Second)
	}
}

// disableFunnel removes every Funnel permission from the node's serve config.
func disableFunnel(lc *local.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sc, err := lc.GetServeConfig(ctx)
	if err != nil {
		return err
	}
	if !clearFunnel(sc) {
		return nil
	}
	if err := lc.SetServeConfig(ctx, sc); err != nil {
		return err
	}
	emit("FUNNEL_DISABLED")
	return nil
}

// clearFunnel strips the Funnel permissions from sc and reports whether
// there were any.
func clearFunnel(sc *ipn.ServeConfig) bool {
	if sc == nil || len(sc.AllowFunnel) == 0 {
		return false
	}
	sc.AllowFunnel = nil
	return true
}
