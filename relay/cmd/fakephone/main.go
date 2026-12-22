// Command fakephone stands in for a phone: it opens a tunnel to a relay, gets a
// certificate for its own name on this machine, and serves /health. Use it to
// check a relay deployment end to end.
//
//	fakephone -relay relay.sp.example.com:443 -domain sp.example.com -state ./fakephone-state
//
// Certificates come from Let's Encrypt's staging directory, which clients do not
// trust. -production asks for a real one: each new state directory then uses up
// one of the 50 certificates a week that the whole registered domain gets.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

const stagingURL = "https://acme-staging-v02.api.letsencrypt.org/directory"

func main() {
	relay := flag.String("relay", "", "relay host:port")
	domain := flag.String("domain", "", "phone domain on that relay")
	state := flag.String("state", "fakephone-state", "directory for the device key and certificates")
	flag.Bool("staging", true, "use the Let's Encrypt staging directory (the default; kept for older scripts)")
	production := flag.Bool("production", false, "get a real certificate, which counts toward the domain's weekly limit")
	flag.Parse()
	if err := os.MkdirAll(*state, 0o700); err != nil {
		log.Fatal(err)
	}
	key := loadKey(filepath.Join(*state, "device.key"))
	host := client.Host(key.Public().(ed25519.PublicKey), *domain)
	tlsCfg := client.CertManager(host, filepath.Join(*state, "certs"), "", directory(*production))
	l, err := client.Listen(client.Options{
		RelayAddr: *relay,
		Key:       key,
		OnState:   func(s string) { log.Print("relay: ", s) },
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := l.WaitOnline(ctx); err != nil {
		log.Fatal(err)
	}
	log.Printf("serving https://%s/health", host)
	log.Fatal(http.Serve(tls.NewListener(l, tlsCfg), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ok":true,"service":"fakephone"}`)
	})))
}

func loadKey(path string) ed25519.PrivateKey {
	if b, err := os.ReadFile(path); err == nil && len(b) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(b)
	}
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, k, 0o600); err != nil {
		log.Fatal(err)
	}
	return k
}

func directory(production bool) string {
	if production {
		return ""
	}
	return stagingURL
}
