// Command secondphone-relay runs the SecondPhone pass-through relay.
//
//	secondphone-relay -domain sp.example.com -control relay.sp.example.com -listen :443 -cache /var/lib/secondphone-relay
//
// DNS: point both relay.<domain> and *.<domain> at this host (no proxying CDN).
package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net"

	"github.com/sweetheart-dev/secondphone/relay/server"
	"golang.org/x/crypto/acme/autocert"
)

func main() {
	domain := flag.String("domain", "", "parent zone for phone names, e.g. sp.example.com")
	control := flag.String("control", "", "relay control host (default relay.<domain>)")
	listen := flag.String("listen", ":443", "TCP listen address")
	cache := flag.String("cache", "/var/lib/secondphone-relay", "certificate cache directory for the control host")
	email := flag.String("email", "", "optional ACME contact email")
	maxStreams := flag.Int("max-streams", 64, "concurrent public connections per phone")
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
		HostPolicy: autocert.HostWhitelist(*control),
		Email:      *email,
	}
	tcfg := m.TLSConfig()
	tcfg.MinVersion = tls.VersionTLS12
	srv := server.New(server.Config{
		Domain:             *domain,
		ControlHost:        *control,
		TLS:                tcfg,
		MaxStreamsPerPhone: *maxStreams,
	})
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("secondphone relay: control=%s phones=*.%s listen=%s", *control, *domain, *listen)
	log.Fatal(srv.Serve(ln))
}
