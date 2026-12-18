// Command secondphone-relay runs the SecondPhone pass-through relay.
//
//	secondphone-relay -domain sp.example.com -control relay.sp.example.com -listen :443 -cache /var/lib/secondphone-relay
//
// DNS: point <domain>, relay.<domain> and *.<domain> at this host (no proxying CDN).
package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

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
	abuseEmail := flag.String("abuse-email", "", "abuse contact shown on the info page and in security.txt")
	securityEmail := flag.String("security-email", "", "security contact for security.txt")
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
	srv := server.New(server.Config{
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
		AbuseEmail:             *abuseEmail,
		SecurityEmail:          *securityEmail,
	})
	if *denyFile != "" {
		if err := srv.LoadDenyFile(*denyFile); err != nil {
			log.Fatalf("deny file: %v", err)
		}
		go reloadDenyFile(srv, *denyFile)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("secondphone relay: control=%s phones=*.%s listen=%s", *control, *domain, *listen)
	log.Fatal(srv.Serve(ln))
}

func reloadDenyFile(srv *server.Server, path string) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	tick := time.NewTicker(30 * time.Second)
	var last time.Time
	for {
		select {
		case <-hup:
			last = time.Time{}
		case <-tick.C:
		}
		fi, err := os.Stat(path)
		if err != nil {
			log.Printf("deny file: %v", err)
			continue
		}
		if fi.ModTime().Equal(last) {
			continue
		}
		if err := srv.LoadDenyFile(path); err != nil {
			log.Printf("deny file: %v (previous list kept)", err)
			continue
		}
		last = fi.ModTime()
	}
}
