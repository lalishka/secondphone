// Command secondphone-relay runs the SecondPhone pass-through relay.
//
//	secondphone-relay -domain sp.example.com -control relay.sp.example.com -listen :443 -cache /var/lib/secondphone-relay
//
// DNS: point <domain>, relay.<domain> and *.<domain> at this host (no proxying CDN).
//
// Under systemd socket activation (one ListenStream socket) the relay uses that
// socket and ignores -listen. On SIGTERM it stops accepting, lets calls in
// flight finish for up to -drain, then closes the phone tunnels. Connections
// that arrive meanwhile wait in the socket's queue for the next relay process,
// and calls for a phone that is reconnecting wait for it, so a restart loses
// no call. See relay/deploy.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/internal/googleca"
	"github.com/sweetheart-dev/secondphone/relay/server"
	"golang.org/x/crypto/acme/autocert"
)

func main() {
	domain := flag.String("domain", "", "parent zone for phone names, e.g. sp.example.com")
	control := flag.String("control", "", "relay control host (default relay.<domain>)")
	listen := flag.String("listen", ":443", "TCP listen address")
	cache := flag.String("cache", "/var/lib/secondphone-relay", "certificate cache directory for the control host")
	email := flag.String("email", "", "optional ACME contact email")
	maxStreams := flag.Int("max-streams", server.DefaultMaxStreamsPerPhone, "concurrent public connections per phone")
	maxStreamsIP := flag.Int("max-streams-per-ip", server.DefaultMaxStreamsPerIP, "concurrent public connections from one IP to one phone")
	maxConns := flag.Int("max-conns", server.DefaultMaxConnections, "concurrent TCP connections in total")
	maxConnsIP := flag.Int("max-conns-per-ip", server.DefaultMaxConnectionsPerIP, "concurrent TCP connections from one IP")
	maxPhones := flag.Int("max-phones", server.DefaultMaxPhones, "phones online at once")
	regsPerIP := flag.Int("registrations-per-ip-hour", server.DefaultRegistrationsPerIPHour, "new device keys accepted from one IP per hour")
	idle := flag.Duration("idle", server.DefaultIdleTimeout, "close a forwarded connection after this long with no bytes")
	denyFile := flag.String("deny-file", "", "file of blocked device IDs, one per line; reloaded on SIGHUP and every 30s")
	filesOff := flag.String("files-off-file", "", "while this file, or the same name with .month added, exists, phones start no new file transfer through this relay; everything else goes on")
	abuseEmail := flag.String("abuse-email", "", "abuse contact shown on the info page and in security.txt")
	securityEmail := flag.String("security-email", "", "security contact for security.txt")
	drain := flag.Duration("drain", 10*time.Second, "on SIGTERM, wait up to this long for calls in flight")
	phoneWait := flag.Duration("phone-wait", server.DefaultPhoneWait, "hold a call this long for a phone that is reconnecting (negative: refuse at once)")
	secondCA := flag.String("second-ca-file", "", "file that switches on the second certificate authority, where the relay orders for phones that met Let's Encrypt's limit: a line \"google\". Anything else: off. Reloaded on SIGHUP and every 30s")
	googleKey := flag.String("google-key-file", os.Getenv("SECONDPHONE_GOOGLE_KEY_FILE"), "key file of the Google Cloud service account that opens the relay's account at the second authority (default $SECONDPHONE_GOOGLE_KEY_FILE)")
	flag.Parse()
	if *domain == "" {
		log.Fatal("-domain is required")
	}
	if *control == "" {
		*control = "relay." + *domain
	}
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(*cache),
		HostPolicy: autocert.HostWhitelist(*control, *domain),
		Email:      *email,
	}
	tcfg := m.TLSConfig()
	tcfg.MinVersion = tls.VersionTLS12
	google := &googleca.Source{KeyFile: *googleKey}
	var second *server.SecondCA
	if *secondCA != "" {
		second = &server.SecondCA{NewEAB: google.NewEAB, Email: *email, StateDir: *cache}
	}
	srv := server.New(server.Config{
		SecondCA:               second,
		FilesOffFile:           *filesOff,
		Domain:                 *domain,
		ControlHost:            *control,
		TLS:                    tcfg,
		MaxStreamsPerPhone:     *maxStreams,
		MaxStreamsPerIP:        *maxStreamsIP,
		MaxConnections:         *maxConns,
		MaxConnectionsPerIP:    *maxConnsIP,
		MaxPhones:              *maxPhones,
		RegistrationsPerIPHour: *regsPerIP,
		IdleTimeout:            *idle,
		PhoneWait:              *phoneWait,
		AbuseEmail:             *abuseEmail,
		SecurityEmail:          *securityEmail,
	})
	if *denyFile != "" {
		if err := srv.LoadDenyFile(*denyFile); err != nil {
			log.Fatalf("deny file: %v", err)
		}
		go reload("deny file", "previous list kept", *denyFile, srv.LoadDenyFile)
	}
	if *secondCA != "" {
		// Only the second authority depends on it: a mistake in it must not keep the relay down.
		if err := google.Check(); err != nil {
			log.Printf("google key file: %v", err)
		}
		if err := srv.LoadSecondCAFile(*secondCA); err != nil {
			log.Printf("second CA file: %v (off)", err)
		}
		go reload("second CA file", "off", *secondCA, srv.LoadSecondCAFile)
	}
	ln, from, err := listener(*listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("secondphone relay: control=%s phones=*.%s listen=%s", *control, *domain, from)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-served:
		log.Fatal(err)
	case sig := <-term:
		start := time.Now()
		log.Printf("%v: draining for up to %v", sig, *drain)
		ctx, cancel := context.WithTimeout(context.Background(), *drain)
		err := srv.Shutdown(ctx)
		cancel()
		if err != nil {
			log.Printf("stopped after %v with calls still open", time.Since(start).Round(time.Millisecond))
		} else {
			log.Printf("stopped after %v", time.Since(start).Round(time.Millisecond))
		}
	}
}

// listener returns the socket systemd passed (LISTEN_FDS=1), or listens on addr.
func listener(addr string) (net.Listener, string, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) && os.Getenv("LISTEN_FDS") == "1" {
		f := os.NewFile(3, "systemd-socket")
		ln, err := net.FileListener(f)
		f.Close()
		if err != nil {
			return nil, "", err
		}
		return ln, ln.Addr().String() + " (systemd socket)", nil
	}
	ln, err := net.Listen("tcp", addr)
	return ln, addr, err
}

// reload loads path again when it changes or goes away, and on SIGHUP. onError
// says what a failure leaves in force.
func reload(name, onError, path string, load func(string) error) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	tick := time.NewTicker(30 * time.Second)
	var last time.Time
	var failed string // said once, not every 30s
	for {
		select {
		case <-hup:
			last = time.Time{}
		case <-tick.C:
		}
		var changed time.Time
		if fi, err := os.Stat(path); err == nil {
			if changed = fi.ModTime(); changed.Equal(last) {
				continue
			}
		}
		if err := load(path); err != nil {
			if err.Error() != failed {
				log.Printf("%s: %v (%s)", name, err, onError)
			}
			failed = err.Error()
			continue
		}
		last, failed = changed, ""
	}
}
