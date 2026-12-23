package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

// Google takes 100 orders an hour from one project. New phones and renewals
// have a share each, so that a rush of new phones cannot stop a renewal, and
// together they stay below it.
const (
	DefaultOrdersPerPhoneDay = 5
	DefaultOrdersPerIPHour   = 3
	DefaultOrdersPerHour     = 50
	DefaultRenewalsPerHour   = 30

	// A phone that got its certificate this long ago is renewing it. One that
	// asks sooner, or after the certificate is long gone, counts as new.
	renewalFrom = 30 * 24 * time.Hour
	renewalTo   = 120 * 24 * time.Hour

	// orderTimeout bounds one order, from the account to the certificate.
	orderTimeout = 90 * time.Second
	// orderLater is what a phone is told to wait after a failure, and
	// orderMuchLater when the authority's own limit is reached.
	orderLater     = 15 * time.Minute
	orderMuchLater = time.Hour
)

// SecondCA orders certificates for phones that met a limit at their first
// certificate authority (see internal/proto/cert.go), with one account that
// never leaves the relay. It is off until LoadSecondCAFile switches it on.
type SecondCA struct {
	// NewEAB gets a fresh account secret, which opening the account takes. Its
	// error is logged, so it must hold nothing secret.
	NewEAB func(ctx context.Context) (acme.EAB, error)
	// Directory is the ACME directory; default Google's. Tests replace it.
	Directory string
	// Email is the account's contact; default certs@<the phones' domain>.
	Email string
	// StateDir keeps the account and the counts across restarts.
	StateDir string
	// Limits (zero means default).
	OrdersPerPhoneDay, OrdersPerIPHour, OrdersPerHour, RenewalsPerHour int
}

func (c *SecondCA) withDefaults(domain string) *SecondCA {
	d := *c
	if d.Email == "" {
		d.Email = "certs@" + domain
	}
	if d.Directory == "" {
		d.Directory = proto.GoogleDirectory
	}
	for _, l := range []struct {
		v   *int
		def int
	}{{&d.OrdersPerPhoneDay, DefaultOrdersPerPhoneDay}, {&d.OrdersPerIPHour, DefaultOrdersPerIPHour},
		{&d.OrdersPerHour, DefaultOrdersPerHour}, {&d.RenewalsPerHour, DefaultRenewalsPerHour}} {
		if *l.v <= 0 {
			*l.v = l.def
		}
	}
	return &d
}

// certDesk orders certificates and counts them.
type certDesk struct {
	cfg *SecondCA

	mu   sync.Mutex
	on   bool
	busy map[string]bool            // phones with an order under way
	byIP map[netip.Addr][]time.Time // orders in the last hour; never written down

	accountMu sync.Mutex // one account, however many ask at once
}

func newCertDesk(c *SecondCA, domain string) *certDesk {
	return &certDesk{cfg: c.withDefaults(domain), busy: map[string]bool{}, byIP: map[netip.Addr][]time.Time{}}
}

const maxSecondCAFile = 4 << 10

// LoadSecondCAFile switches the second authority: on while path holds the line
// "google" ("#" starts a comment), off when it is empty or missing. A file that
// cannot be read, or that says anything else, switches it off as well.
func (s *Server) LoadSecondCAFile(path string) error {
	if s.desk == nil {
		return errors.New("no second certificate authority configured")
	}
	on, err := readSecondCAFile(path)
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	if on != s.desk.on {
		s.cfg.Logf("second CA: %s", map[bool]string{true: proto.GoogleCA, false: "off"}[on])
	}
	s.desk.on = on
	return err
}

func readSecondCAFile(path string) (on bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSecondCAFile+1))
	if err != nil {
		return false, err
	}
	if len(data) > maxSecondCAFile {
		return false, errors.New("too large")
	}
	for i, line := range strings.Split(string(data), "\n") {
		switch line = strings.TrimSpace(line); {
		case line == "" || strings.HasPrefix(line, "#"):
		case line == proto.GoogleCA:
			on = true
		default:
			return false, fmt.Errorf("line %d: unknown authority", i+1)
		}
	}
	return on, nil
}

// serveCert answers one CertRequest.
func (s *Server) serveCert(tc *tls.Conn, ip netip.Addr) {
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(s.cfg.HelloTimeout))
	id, req, err := s.readCertRequest(tc)
	a := proto.CertAnswer{Error: proto.CertBad}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), orderTimeout)
		defer cancel()
		_ = tc.SetDeadline(time.Now().Add(orderTimeout + s.cfg.HelloTimeout))
		a = s.orderCert(ctx, ip, id, req, func(keyAuth string) error {
			_ = tc.SetReadDeadline(time.Now().Add(s.cfg.HelloTimeout))
			if err := proto.WriteMsg(tc, proto.CertAnswer{KeyAuth: keyAuth}); err != nil {
				return err
			}
			return proto.ReadMsg(tc, &proto.CertReady{})
		})
	}
	_ = proto.WriteMsgMax(tc, a, proto.MaxCertAnswer)
}

func (s *Server) readCertRequest(tc *tls.Conn) (id string, req proto.CertRequest, err error) {
	pub, nonce, err := challenge(tc)
	if err != nil {
		return "", req, err
	}
	if err := proto.ReadMsg(tc, &req); err != nil {
		return "", req, err
	}
	if !ed25519.Verify(pub, proto.CertMessage(nonce, s.cfg.ControlHost, req.CA, req.CSR), req.Sig) {
		return "", req, errors.New("signature check failed")
	}
	return proto.DeviceID(pub), req, nil
}

// orderCert gets phone id a certificate for its own name. prove has the phone
// answer the authority's check with the given key authorization.
func (s *Server) orderCert(ctx context.Context, ip netip.Addr, id string, req proto.CertRequest, prove func(keyAuth string) error) proto.CertAnswer {
	d := s.desk
	host := id + "." + s.cfg.Domain
	if req.CA != proto.GoogleCA || checkCSR(req.CSR, host) != nil {
		return proto.CertAnswer{Error: proto.CertBad}
	}
	if !s.Online(id) {
		return proto.CertAnswer{Error: proto.CertNotOnline, RetryAfter: 60}
	}
	now := time.Now()
	d.mu.Lock()
	on, busy := d.on, d.busy[id]
	if on && !busy {
		d.busy[id] = true
	}
	d.mu.Unlock()
	switch {
	case !on:
		return proto.CertAnswer{Error: proto.CertOff}
	case busy:
		return proto.CertAnswer{Error: proto.CertBusy, RetryAfter: 60}
	}
	defer func() {
		d.mu.Lock()
		delete(d.busy, id)
		d.mu.Unlock()
	}()
	limit, wait, err := d.take(ip, id, now)
	if limit != "" {
		s.limits.hit(limit, id)
		return proto.CertAnswer{Error: proto.CertLimit, RetryAfter: int(wait/time.Second) + 1}
	}
	if err != nil {
		s.cfg.Logf("second CA: the counts cannot be kept, so nothing is ordered: %v", err)
		return proto.CertAnswer{Error: proto.CertFailed, RetryAfter: int(orderLater / time.Second)}
	}
	chain, err := d.order(ctx, host, req.CSR, prove)
	if undo := d.settle(id, now, err); undo != nil {
		s.cfg.Logf("second CA: the counts cannot be kept: %v", undo)
	}
	if err != nil {
		s.cfg.Logf("second CA gave no certificate to phone %s: %v", short(id), err)
		wait := orderLater
		if errors.Is(err, errAuthorityLimit) {
			wait = orderMuchLater
		}
		return proto.CertAnswer{Error: proto.CertFailed, RetryAfter: int(wait / time.Second)}
	}
	s.cfg.Logf("second CA certificate given to phone %s", short(id))
	return proto.CertAnswer{Chain: chain}
}

var oidSubjectAltName = asn1.ObjectIdentifier{2, 5, 29, 17}

// checkCSR accepts a request for host and nothing else: no other name of any
// kind, no other extension.
func checkCSR(der []byte, host string) error {
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return err
	}
	if err := csr.CheckSignature(); err != nil {
		return err
	}
	if key, ok := csr.PublicKey.(*ecdsa.PublicKey); !ok || key.Curve != elliptic.P256() {
		return errors.New("not a P-256 key")
	}
	if len(csr.Subject.Names) != 0 {
		return errors.New("the request has a subject")
	}
	// Compared as bytes: the parser skips the kinds of names it does not know.
	want, err := asn1.Marshal([]asn1.RawValue{{Class: asn1.ClassContextSpecific, Tag: 2, Bytes: []byte(host)}})
	if err != nil {
		return err
	}
	if len(csr.Extensions) != 1 || !csr.Extensions[0].Id.Equal(oidSubjectAltName) || !bytes.Equal(csr.Extensions[0].Value, want) {
		return errors.New("the request is not for this phone's name alone")
	}
	return nil
}

// orderCounts is the file with the counts.
type orderCounts struct {
	Phones map[string]phoneOrders `json:"phones"`
	// Orders in the last hour, oldest first.
	New      []time.Time `json:"new"`
	Renewals []time.Time `json:"renewals"`
}

type phoneOrders struct {
	Issued time.Time   `json:"issued,omitzero"`  // its last certificate
	Orders []time.Time `json:"orders,omitempty"` // in the last day
}

func (d *certDesk) countsFile() string { return filepath.Join(d.cfg.StateDir, "second-ca-orders.json") }

// take counts one order before it is made, or names the limit that forbids it
// and how long that lasts.
func (d *certDesk) take(ip netip.Addr, id string, now time.Time) (limit string, wait time.Duration, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := d.load()
	if err != nil {
		return "", 0, err
	}
	hourAgo, dayAgo := now.Add(-time.Hour), now.Add(-24*time.Hour)
	for k, p := range c.Phones {
		if p.Orders = since(p.Orders, dayAgo); len(p.Orders) == 0 && now.Sub(p.Issued) >= renewalTo {
			delete(c.Phones, k)
		} else {
			c.Phones[k] = p
		}
	}
	for k, at := range d.byIP {
		if at = since(at, hourAgo); len(at) == 0 {
			delete(d.byIP, k)
		} else {
			d.byIP[k] = at
		}
	}
	c.New, c.Renewals = since(c.New, hourAgo), since(c.Renewals, hourAgo)

	p := c.Phones[id]
	if len(p.Orders) >= d.cfg.OrdersPerPhoneDay {
		return limitOrdersPhone, p.Orders[0].Sub(dayAgo), nil
	}
	age := now.Sub(p.Issued)
	renewal := age >= renewalFrom && age < renewalTo
	if renewal {
		if len(c.Renewals) >= d.cfg.RenewalsPerHour {
			return limitRenewals, c.Renewals[0].Sub(hourAgo), nil
		}
		c.Renewals = append(c.Renewals, now)
	} else {
		if at := d.byIP[ip]; len(at) >= d.cfg.OrdersPerIPHour {
			return limitOrdersIP, at[0].Sub(hourAgo), nil
		}
		if len(c.New) >= d.cfg.OrdersPerHour {
			return limitOrders, c.New[0].Sub(hourAgo), nil
		}
		c.New = append(c.New, now)
	}
	p.Orders = append(p.Orders, now)
	c.Phones[id] = p
	if err := d.save(d.countsFile(), c); err != nil {
		return "", 0, err
	}
	if !renewal {
		d.byIP[ip] = append(d.byIP[ip], now)
	}
	return "", 0, nil
}

// settle writes down how the order counted at that time ended. One that failed
// through no fault of the phone does not count for the phone. It still counts
// for the hour, because the authority may have counted it too.
func (d *certDesk) settle(id string, at time.Time, failed error) error {
	var fault *orderError
	if errors.As(failed, &fault) && fault.phones {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := d.load()
	if err != nil {
		return err
	}
	p := c.Phones[id]
	if failed == nil {
		p.Issued = at
	} else {
		p.Orders = slices.DeleteFunc(p.Orders, at.Equal)
	}
	c.Phones[id] = p
	return d.save(d.countsFile(), c)
}

// since drops the times up to and including from; at is in order.
func since(at []time.Time, from time.Time) []time.Time {
	for len(at) > 0 && !at[0].After(from) {
		at = at[1:]
	}
	return at
}

func (d *certDesk) load() (orderCounts, error) {
	c := orderCounts{}
	data, err := os.ReadFile(d.countsFile())
	if err == nil && json.Unmarshal(data, &c) != nil {
		return c, errors.New("the file is damaged")
	}
	if c.Phones == nil {
		c.Phones = map[string]phoneOrders{}
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return c, err
}

// save replaces the file at path, readable by the relay only.
func (d *certDesk) save(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.cfg.StateDir, ".second-ca-") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// orderError is why an order failed, fit for the log: what the authority wrote
// can name the phone or the account, so only its kind is kept.
type orderError struct {
	step, why string
	phones    bool // the phone's own fault
	limit     bool
}

var errAuthorityLimit = errors.New("the authority's limit is reached")

func (e *orderError) Error() string        { return e.step + ": " + e.why }
func (e *orderError) Is(target error) bool { return e.limit && target == errAuthorityLimit }

var problemName = regexp.MustCompile(`^urn:ietf:params:acme:error:([A-Za-z]{1,40})$`)

// phonesProblems are the authority's answers that the phone brings about: it
// did not answer the check, or answered it wrongly, or made a bad key.
var phonesProblems = []string{"connection", "tls", "unauthorized", "incorrectResponse", "badCSR", "badPublicKey"}

// failure words err. checked says that the authority has begun to look at the phone.
func failure(step string, err error, checked bool) *orderError {
	e := &orderError{step: step, why: "no answer"}
	var problem acme.Problem
	switch {
	case errors.As(err, &problem):
		e.why = "refused"
		if m := problemName.FindStringSubmatch(problem.Type); m != nil {
			e.why = m[1]
		}
		e.phones = checked && problem.Status < 500 && slices.Contains(phonesProblems, e.why)
		e.limit = problem.Type == acme.ProblemTypeRateLimited || problem.Status == http.StatusTooManyRequests
		e.why += fmt.Sprintf(" (HTTP %d)", problem.Status)
	case errors.Is(err, context.DeadlineExceeded):
		e.why = "took too long"
	}
	return e
}

// order makes one order for host and sees it through. It never makes a second
// one: every order counts at the authority.
func (d *certDesk) order(ctx context.Context, host string, csr []byte, prove func(keyAuth string) error) ([][]byte, error) {
	c := &acme.Client{Directory: d.cfg.Directory}
	if _, err := c.GetDirectory(ctx); err != nil {
		return nil, failure("directory", err, false)
	}
	a, err := d.account(ctx, c)
	if err != nil {
		return nil, err
	}
	o, err := c.NewOrder(ctx, a, acme.Order{Identifiers: []acme.Identifier{{Type: "dns", Value: host}}})
	if err != nil {
		return nil, failure("order", err, false)
	}
	for _, url := range o.Authorizations {
		if err := d.authorize(ctx, c, a, url, prove); err != nil {
			return nil, err
		}
	}
	if o, err = c.FinalizeOrder(ctx, a, o, csr); err != nil {
		return nil, failure("finalize", err, true)
	}
	chains, err := c.GetCertificateChain(ctx, a, o.Certificate)
	if err != nil || len(chains) == 0 {
		return nil, failure("download", err, false)
	}
	var chain [][]byte // the authority's default one
	for block, rest := pem.Decode(chains[0].ChainPEM); block != nil; block, rest = pem.Decode(rest) {
		chain = append(chain, block.Bytes)
	}
	if len(chain) == 0 {
		return nil, &orderError{step: "download", why: "no certificate in it"}
	}
	return chain, nil
}

// authorize has the authority check that the phone answers for its name.
func (d *certDesk) authorize(ctx context.Context, c *acme.Client, a acme.Account, url string, prove func(keyAuth string) error) error {
	z, err := c.GetAuthorization(ctx, a, url)
	if err != nil {
		return failure("authorization", err, false)
	}
	if z.Status == acme.StatusValid {
		return nil // from the phone's last order
	}
	i := slices.IndexFunc(z.Challenges, func(ch acme.Challenge) bool { return ch.Type == acme.ChallengeTypeTLSALPN01 })
	if i < 0 {
		return &orderError{step: "authorization", why: "no tls-alpn-01"}
	}
	if err := prove(z.Challenges[i].KeyAuthorization); err != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = c.DeactivateAuthorization(ctx, a, url) // open ones add up at the authority
		return &orderError{step: "check", why: "the phone went away", phones: true}
	}
	if _, err := c.InitiateChallenge(ctx, a, z.Challenges[i]); err != nil {
		return failure("check", err, true)
	}
	if _, err := c.PollAuthorization(ctx, a, z); err != nil {
		return failure("check", err, true)
	}
	return nil
}

// caAccount is the file with the relay's account at the authority.
type caAccount struct {
	Directory string `json:"directory"`
	Location  string `json:"location,omitempty"` // empty until the authority has opened it
	Key       []byte `json:"key"`                // PKCS #8
}

// account returns the relay's one account, and opens it the first time.
func (d *certDesk) account(ctx context.Context, c *acme.Client) (acme.Account, error) {
	d.accountMu.Lock()
	defer d.accountMu.Unlock()
	fail := func(why string) (acme.Account, error) {
		return acme.Account{}, &orderError{step: "account", why: why}
	}
	path := filepath.Join(d.cfg.StateDir, "second-ca-account.json")
	var kept caAccount
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail("its file cannot be read")
	}
	if err == nil && json.Unmarshal(data, &kept) != nil {
		return fail("its file is damaged")
	}
	if kept.Directory != d.cfg.Directory {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return fail("no key")
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return fail("no key")
		}
		// Kept before it is used: should the answer get lost, the next try
		// finds the same account.
		kept = caAccount{Directory: d.cfg.Directory, Key: der}
		if d.save(path, kept) != nil {
			return fail("its file cannot be written")
		}
	}
	parsed, err := x509.ParsePKCS8PrivateKey(kept.Key)
	key, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok {
		return fail("its file is damaged")
	}
	a := acme.Account{Status: acme.StatusValid, Location: kept.Location, PrivateKey: key}
	if a.Location != "" {
		return a, nil
	}
	eab, err := d.cfg.NewEAB(ctx)
	if err != nil {
		return fail(err.Error())
	}
	open := acme.Account{Contact: []string{"mailto:" + d.cfg.Email}, TermsOfServiceAgreed: true, PrivateKey: key}
	if err := open.SetExternalAccountBinding(ctx, c, eab); err != nil {
		return fail("the account secret is not usable") // err could quote it
	}
	if open, err = c.NewAccount(ctx, open); err != nil {
		return acme.Account{}, failure("account", err, false)
	}
	if open.Location == "" {
		return fail("the authority did not say where it is")
	}
	a.Location, kept.Location = open.Location, open.Location
	if d.save(path, kept) != nil {
		return fail("its file cannot be written")
	}
	return a, nil
}
