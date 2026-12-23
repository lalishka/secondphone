package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestParseAndroidDNS(t *testing.T) {
	got := parseAndroidDNS(
		"164.124.101.2; 127.0.0.1; ::1; ::1%12; ::ffff:127.0.0.1; 0.0.0.0; ::; ::%12; " +
			"224.0.0.251; 169.254.1.1; fe80::1; fe80::1%wlan0; fe80::1%12; " +
			"2001:4860:4860::8888, 164.124.101.2, 8.8.8.8:5353, bad-host, 1.1.1.1%eth0, 2001:db8::1%eth0",
	)
	want := []string{
		"164.124.101.2:53",
		"[2001:4860:4860::8888]:53",
	}
	if !stringSlicesEqual(got, want) {
		t.Fatalf("parseAndroidDNS = %v, want %v", got, want)
	}

	// Cap at maxAndroidDNSServers.
	many := parseAndroidDNS("1.1.1.1;1.1.1.2;1.1.1.3;1.1.1.4;1.1.1.5;1.1.1.6;1.1.1.7;1.1.1.8;1.1.1.9;1.1.1.10")
	if len(many) != maxAndroidDNSServers {
		t.Fatalf("len(many) = %d, want %d", len(many), maxAndroidDNSServers)
	}
}

// buildTestDNSAnswer creates a DNS response wire message matching query.
func buildTestDNSAnswer(query []byte, rcode dnsmessage.RCode, truncated bool, a []byte, aaaa []byte) ([]byte, error) {
	return buildTestDNSAnswerForName(query, "", rcode, truncated, a, aaaa)
}

func buildTestDNSAnswerForName(query []byte, overrideName string, rcode dnsmessage.RCode, truncated bool, a []byte, aaaa []byte) ([]byte, error) {
	var p dnsmessage.Parser
	hdr, err := p.Start(query)
	if err != nil {
		return nil, err
	}
	q, err := p.Question()
	if err != nil {
		return nil, err
	}
	if overrideName != "" {
		n, err := dnsmessage.NewName(overrideName)
		if err != nil {
			return nil, err
		}
		q.Name = n
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:                 hdr.ID,
		Response:           true,
		RecursionDesired:   hdr.RecursionDesired,
		RecursionAvailable: true,
		Truncated:          truncated,
		RCode:              rcode,
	})
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	if err := b.Question(q); err != nil {
		return nil, err
	}
	if rcode == dnsmessage.RCodeSuccess {
		if err := b.StartAnswers(); err != nil {
			return nil, err
		}
		if q.Type == dnsmessage.TypeA && len(a) == 4 {
			var ip [4]byte
			copy(ip[:], a)
			if err := b.AResource(dnsmessage.ResourceHeader{
				Name:  q.Name,
				Type:  dnsmessage.TypeA,
				Class: dnsmessage.ClassINET,
				TTL:   60,
			}, dnsmessage.AResource{A: ip}); err != nil {
				return nil, err
			}
		}
		if q.Type == dnsmessage.TypeAAAA && len(aaaa) == 16 {
			var ip [16]byte
			copy(ip[:], aaaa)
			if err := b.AAAAResource(dnsmessage.ResourceHeader{
				Name:  q.Name,
				Type:  dnsmessage.TypeAAAA,
				Class: dnsmessage.ClassINET,
				TTL:   60,
			}, dnsmessage.AAAAResource{AAAA: ip}); err != nil {
				return nil, err
			}
		}
	}
	return b.Finish()
}

func startMockUDPDNS(t *testing.T, respond func(query []byte) ([]byte, bool)) (string, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	var hits atomic.Int32
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			hits.Add(1)
			if resp, ok := respond(buf[:n]); ok {
				_, _ = pc.WriteTo(resp, addr)
			}
		}
	}()
	return pc.LocalAddr().String(), &hits
}

func TestAndroidDNSFailoverOnBlackholeTimeoutAndLastGoodPromotion(t *testing.T) {
	// Blackhole UDP server accepts packets and never replies, matching the
	// cellular UDP/53 drop where net.Dialer.DialContext("udp", ...) succeeds.
	blackhole, blackholeHits := startMockUDPDNS(t, func([]byte) ([]byte, bool) {
		return nil, false
	})
	good, goodHits := startMockUDPDNS(t, func(q []byte) ([]byte, bool) {
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeSuccess, false, []byte{203, 0, 113, 42}, nil)
		return resp, err == nil
	})

	r := newAndroidDNSResolver()
	r.udpTimeout = 150 * time.Millisecond
	r.tcpTimeout = 150 * time.Millisecond
	r.dohClient = nil
	r.dohEndpoints = nil
	r.systemDNS = []string{blackhole}
	r.publicDNS = []string{good}

	res := &net.Resolver{PreferGo: true, Dial: r.Dial}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ips, err := res.LookupNetIP(ctx, "ip4", "acme-v02.api.letsencrypt.org")
	if err != nil {
		t.Fatalf("LookupNetIP failed: %v", err)
	}
	if len(ips) != 1 || ips[0] != netip.MustParseAddr("203.0.113.42") {
		t.Fatalf("ips = %v, want [203.0.113.42]", ips)
	}
	if blackholeHits.Load() == 0 || goodHits.Load() == 0 {
		t.Fatalf("expected blackhole then good hits, got blackhole=%d good=%d", blackholeHits.Load(), goodHits.Load())
	}

	// Second lookup should use promoted lastGood immediately without hitting blackhole again.
	beforeBlackhole := blackholeHits.Load()
	ips, err = res.LookupNetIP(ctx, "ip4", "acme-v02.api.letsencrypt.org")
	if err != nil || len(ips) != 1 {
		t.Fatalf("second LookupNetIP failed: ips=%v err=%v", ips, err)
	}
	if blackholeHits.Load() != beforeBlackhole {
		t.Fatalf("expected lastGood promotion to bypass blackhole, hits went %d -> %d", beforeBlackhole, blackholeHits.Load())
	}

	// Network reset clears lastGood so system DNS is tried first again.
	r.resetOnNetworkChange()
	_, _ = res.LookupNetIP(ctx, "ip4", "acme-v02.api.letsencrypt.org")
	if blackholeHits.Load() == beforeBlackhole {
		t.Fatal("expected resetOnNetworkChange to re-probe system DNS first")
	}
}

func TestAndroidDNSFailoverOnServerErrorButNotNXDOMAIN(t *testing.T) {
	refusing, refusingHits := startMockUDPDNS(t, func(q []byte) ([]byte, bool) {
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeRefused, false, nil, nil)
		return resp, err == nil
	})
	good, goodHits := startMockUDPDNS(t, func(q []byte) ([]byte, bool) {
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeSuccess, false, []byte{198, 51, 100, 7}, nil)
		return resp, err == nil
	})

	r := newAndroidDNSResolver()
	r.udpTimeout = 200 * time.Millisecond
	r.dohClient = nil
	r.dohEndpoints = nil
	r.systemDNS = []string{refusing}
	r.publicDNS = []string{good}

	res := &net.Resolver{PreferGo: true, Dial: r.Dial}
	ips, err := res.LookupNetIP(context.Background(), "ip4", "example.com")
	if err != nil || len(ips) != 1 || ips[0] != netip.MustParseAddr("198.51.100.7") {
		t.Fatalf("REFUSED failover got ips=%v err=%v", ips, err)
	}
	if refusingHits.Load() == 0 || goodHits.Load() == 0 {
		t.Fatalf("expected refusing then good hits, got %d / %d", refusingHits.Load(), goodHits.Load())
	}

	// NXDOMAIN is a valid negative answer and must not fail over to fallback.
	nxServer, nxHits := startMockUDPDNS(t, func(q []byte) ([]byte, bool) {
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeNameError, false, nil, nil)
		return resp, err == nil
	})
	unusedGood, unusedHits := startMockUDPDNS(t, func(q []byte) ([]byte, bool) {
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeSuccess, false, []byte{198, 51, 100, 9}, nil)
		return resp, err == nil
	})
	r2 := newAndroidDNSResolver()
	r2.udpTimeout = 200 * time.Millisecond
	r2.dohClient = nil
	r2.dohEndpoints = nil
	r2.systemDNS = []string{nxServer}
	r2.publicDNS = []string{unusedGood}

	res2 := &net.Resolver{PreferGo: true, Dial: r2.Dial}
	_, err = res2.LookupNetIP(context.Background(), "ip4", "missing.example.invalid")
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
		t.Fatalf("expected IsNotFound DNSError, got %v", err)
	}
	if nxHits.Load() == 0 || unusedHits.Load() != 0 {
		t.Fatalf("NXDOMAIN should stop at first server: nx=%d fallback=%d", nxHits.Load(), unusedHits.Load())
	}
}

func TestAndroidDNSDoHFallbackWithinBudgetWhenManyUDPServersBlackholed(t *testing.T) {
	// Simulate 3 system DNS + 4 public DNS all dropping UDP packets: the UDP
	// budget cap must clamp UDP probing and jump to DoH inside the first Go
	// exchange, well before all 7 UDP servers could time out.
	var blackholes []string
	var udpHits []*atomic.Int32
	for i := 0; i < 7; i++ {
		addr, hits := startMockUDPDNS(t, func([]byte) ([]byte, bool) {
			return nil, false
		})
		blackholes = append(blackholes, addr)
		udpHits = append(udpHits, hits)
	}

	var dohHits atomic.Int32
	dohSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" {
			http.Error(w, "bad doh request", http.StatusBadRequest)
			return
		}
		q, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dohHits.Add(1)
		resp, err := buildTestDNSAnswer(q, dnsmessage.RCodeSuccess, false, []byte{198, 51, 100, 88},
			netip.MustParseAddr("2001:db8::88").AsSlice())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(resp)
	}))
	t.Cleanup(dohSrv.Close)

	r := newAndroidDNSResolver()
	// Without maxUDPBudget clamping, 7 * 150ms = 1050ms per query (A+AAAA).
	// With maxUDPBudget = 220ms, the 2nd UDP attempt is clamped to ~70ms so
	// at most 2 UDP servers are probed per query before jumping to DoH.
	r.udpTimeout = 150 * time.Millisecond
	r.maxUDPBudget = 220 * time.Millisecond
	r.tcpTimeout = 150 * time.Millisecond
	r.dohTimeout = 1 * time.Second
	r.systemDNS = blackholes[:3]
	r.publicDNS = blackholes[3:]
	r.dohEndpoints = []string{dohSrv.URL + "/dns-query"}
	r.dohClient = dohSrv.Client()

	res := &net.Resolver{PreferGo: true, Dial: r.Dial}
	start := time.Now()
	ips, err := res.LookupNetIP(context.Background(), "ip", "acme-v02.api.letsencrypt.org")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DoH fallback failed after %v: %v", elapsed, err)
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("DoH fallback took too long (%v); UDP budget cap did not clamp probing", elapsed)
	}
	if dohHits.Load() == 0 {
		t.Fatal("expected DoH server to be called")
	}
	probedServers := 0
	for _, h := range udpHits {
		if h.Load() > 0 {
			probedServers++
		}
	}
	if probedServers >= len(blackholes) {
		t.Fatalf("all %d blackhole UDP servers were probed; maxUDPBudget did not short-circuit to DoH", probedServers)
	}
	if probedServers > 3 {
		t.Fatalf("too many UDP servers probed (%d) for maxUDPBudget=220ms / udpTimeout=150ms", probedServers)
	}
	var gotV4, gotV6 bool
	for _, ip := range ips {
		if ip == netip.MustParseAddr("198.51.100.88") {
			gotV4 = true
		}
		if ip == netip.MustParseAddr("2001:db8::88") {
			gotV6 = true
		}
	}
	if !gotV4 || !gotV6 {
		t.Fatalf("expected both IPv4 and IPv6 answers from DoH, got %v", ips)
	}
}

func TestFormatCertError(t *testing.T) {
	got := formatCertError(errors.New(
		"acme.GetReg:\n\tGet \"https://acme-v02.api.letsencrypt.org/acme/acct/secret?token=1\": dial tcp: lookup acme-v02.api.letsencrypt.org: i/o timeout",
	))
	if strings.Contains(got, "/acme/acct") || strings.Contains(got, "token=1") {
		t.Fatalf("formatCertError leaked URL path/query: %q", got)
	}
	if !strings.Contains(got, "acme-v02.api.letsencrypt.org") || !strings.Contains(got, "i/o timeout") {
		t.Fatalf("formatCertError dropped host or cause: %q", got)
	}
}
