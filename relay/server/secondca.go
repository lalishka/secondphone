package server

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

const (
	DefaultBindPerPhone  = 3
	DefaultBindPerIPHour = 3
	DefaultBindPerHour   = 20
	DefaultBindPerDay    = 200
	// bindRemember is how long the same question gets the same answer, so
	// that an answer lost on the way costs no second account.
	bindRemember = time.Hour
	// bindTimeout bounds the calls to the authority.
	bindTimeout = 25 * time.Second
	// bindLater is what a phone is told to wait after a failure.
	bindLater = 15 * time.Minute
)

// SecondCA lets phones that met a limit at their first certificate authority
// open an account at a second one that asks for external account binding (see
// internal/proto/bind.go). It is off until LoadSecondCAFile names an authority.
type SecondCA struct {
	// NewEAB gets one fresh account secret from the named authority. Its error
	// is logged, so it must hold nothing secret.
	NewEAB func(ctx context.Context, ca string) (acme.EAB, error)
	// Directories are the ACME directories by name; default Google's alone. Tests replace it.
	Directories map[string]string
	// StateFile keeps how many accounts were given, across restarts.
	StateFile string
	// Limits (zero means default). PerPhone is for as long as the relay lives.
	PerPhone, PerIPHour, PerHour, PerDay int
}

func (c *SecondCA) withDefaults() *SecondCA {
	d := *c
	if d.Directories == nil {
		d.Directories = map[string]string{proto.GoogleCA: proto.GoogleDirectory}
	}
	for _, l := range []struct {
		v   *int
		def int
	}{{&d.PerPhone, DefaultBindPerPhone}, {&d.PerIPHour, DefaultBindPerIPHour}, {&d.PerHour, DefaultBindPerHour}, {&d.PerDay, DefaultBindPerDay}} {
		if *l.v <= 0 {
			*l.v = l.def
		}
	}
	return &d
}

// bindDesk hands out account bindings and counts them.
type bindDesk struct {
	cfg *SecondCA

	mu     sync.Mutex
	on     map[string]bool
	byIP   map[netip.Addr][]time.Time // questions in the last hour; never written down
	recent map[string]givenBinding    // by phone and authority
}

type givenBinding struct {
	key     [sha256.Size]byte
	at      time.Time
	binding json.RawMessage
}

// bindCounts is the state file.
type bindCounts struct {
	Phones map[string]int `json:"phones"`
	Recent []time.Time    `json:"recent"` // the last day, oldest first
}

const maxSecondCAFile = 4 << 10

// LoadSecondCAFile switches second authorities on and off: path names the ones
// to offer, one per line, with "#" comments. No file means none. On any other
// error the previous choice stays in force.
func (s *Server) LoadSecondCAFile(path string) error {
	if s.bind == nil {
		return errors.New("no second certificate authority configured")
	}
	on := map[string]bool{}
	f, err := os.Open(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxSecondCAFile+1))
		if err != nil {
			return err
		}
		if len(data) > maxSecondCAFile {
			return errors.New("second CA file too large")
		}
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if s.bind.cfg.Directories[line] == "" {
				return fmt.Errorf("second CA file line %d: unknown authority", i+1)
			}
			on[line] = true
		}
	}
	s.bind.mu.Lock()
	defer s.bind.mu.Unlock()
	if !maps.Equal(on, s.bind.on) {
		state := strings.Join(slices.Sorted(maps.Keys(on)), ", ")
		s.cfg.Logf("second CA: %s", cmp.Or(state, "off"))
	}
	s.bind.on = on
	return nil
}

// serveBind answers one BindRequest.
func (s *Server) serveBind(tc *tls.Conn, ip netip.Addr) {
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(s.cfg.HelloTimeout))
	id, req, err := s.readBindRequest(tc)
	var a proto.BindAnswer
	if err != nil {
		a.Error = proto.BindBad
	} else {
		_ = tc.SetDeadline(time.Now().Add(bindTimeout + 5*time.Second))
		ctx, cancel := context.WithTimeout(context.Background(), bindTimeout)
		a = s.bindAccount(ctx, ip, id, req)
		cancel()
	}
	_ = proto.WriteMsg(tc, a)
}

func (s *Server) readBindRequest(tc *tls.Conn) (id string, req proto.BindRequest, err error) {
	pub, nonce, err := challenge(tc)
	if err != nil {
		return "", req, err
	}
	if err := proto.ReadMsg(tc, &req); err != nil {
		return "", req, err
	}
	if !ed25519.Verify(pub, proto.BindMessage(nonce, s.cfg.ControlHost, req.CA, req.Key), req.Sig) {
		return "", req, errors.New("signature check failed")
	}
	return proto.DeviceID(pub), req, nil
}

func (s *Server) bindAccount(ctx context.Context, ip netip.Addr, id string, req proto.BindRequest) proto.BindAnswer {
	key, err := x509.ParsePKIXPublicKey(req.Key)
	account, ok := key.(*ecdsa.PublicKey)
	if err != nil || !ok || account.Curve != elliptic.P256() {
		return proto.BindAnswer{Error: proto.BindBad}
	}
	d := s.bind
	now := time.Now()
	d.mu.Lock()
	on := d.on[req.CA]
	d.mu.Unlock()
	if !on {
		return proto.BindAnswer{Error: proto.BindOff}
	}
	if !s.Online(id) {
		return proto.BindAnswer{Error: proto.BindNotOnline, RetryAfter: 60}
	}
	sum := sha256.Sum256(req.Key)
	if known := d.given(id, req.CA, sum, now); known != nil {
		return proto.BindAnswer{Binding: known}
	}
	limit, wait, err := d.take(ip, id, now)
	if limit != "" {
		s.limits.hit(limit, id)
		return proto.BindAnswer{Error: proto.BindLimit, RetryAfter: int(wait/time.Second) + 1}
	}
	failed := proto.BindAnswer{Error: proto.BindFailed, RetryAfter: int(bindLater / time.Second)}
	if err != nil {
		s.cfg.Logf("second CA: the counts cannot be kept, so no account is given: %v", err)
		return failed
	}
	binding, err := d.newBinding(ctx, req.CA, account)
	if err != nil {
		if undo := d.giveBack(id, now); undo != nil {
			s.cfg.Logf("second CA: %v", undo)
		}
		s.cfg.Logf("second CA gave no account to phone %s: %v", short(id), err)
		return failed
	}
	d.mu.Lock()
	d.recent[id+" "+req.CA] = givenBinding{key: sum, at: now, binding: binding}
	d.mu.Unlock()
	s.cfg.Logf("second CA account given to phone %s", short(id))
	return proto.BindAnswer{Binding: binding}
}

// given returns the binding this phone got for the same key a moment ago.
func (d *bindDesk) given(id, ca string, key [sha256.Size]byte, now time.Time) json.RawMessage {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, g := range d.recent {
		if now.Sub(g.at) >= bindRemember {
			delete(d.recent, k)
		}
	}
	if g, ok := d.recent[id+" "+ca]; ok && g.key == key {
		return g.binding
	}
	return nil
}

// take counts one account before it is asked for, or names the limit that
// forbids it and how long that lasts.
func (d *bindDesk) take(ip netip.Addr, id string, now time.Time) (limit string, wait time.Duration, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, at := range d.byIP {
		if at = since(at, now.Add(-time.Hour)); len(at) == 0 {
			delete(d.byIP, k)
		} else {
			d.byIP[k] = at
		}
	}
	if at := d.byIP[ip]; len(at) >= d.cfg.PerIPHour {
		return limitBindIP, at[0].Add(time.Hour).Sub(now), nil
	}
	c, err := d.load()
	if err != nil {
		return "", 0, err
	}
	if c.Phones[id] >= d.cfg.PerPhone {
		return limitBindPhone, 24 * time.Hour, nil
	}
	c.Recent = since(c.Recent, now.Add(-24*time.Hour))
	if len(c.Recent) >= d.cfg.PerDay {
		return limitBindDay, c.Recent[0].Add(24 * time.Hour).Sub(now), nil
	}
	if hour := since(c.Recent, now.Add(-time.Hour)); len(hour) >= d.cfg.PerHour {
		return limitBindHour, hour[0].Add(time.Hour).Sub(now), nil
	}
	c.Phones[id]++
	c.Recent = append(c.Recent, now)
	if err := d.save(c); err != nil {
		return "", 0, err
	}
	d.byIP[ip] = append(d.byIP[ip], now)
	return "", 0, nil
}

// giveBack undoes take when the authority gave nothing. The question still
// counts for the address, so a phone that keeps failing does not keep asking.
func (d *bindDesk) giveBack(id string, at time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := d.load()
	if err != nil {
		return err
	}
	if c.Phones[id]--; c.Phones[id] <= 0 {
		delete(c.Phones, id)
	}
	for i, t := range c.Recent {
		if t.Equal(at) {
			c.Recent = append(c.Recent[:i], c.Recent[i+1:]...)
			break
		}
	}
	return d.save(c)
}

// since drops the times up to and including from; at is in order.
func since(at []time.Time, from time.Time) []time.Time {
	for len(at) > 0 && !at[0].After(from) {
		at = at[1:]
	}
	return at
}

func (d *bindDesk) load() (bindCounts, error) {
	c := bindCounts{Phones: map[string]int{}}
	data, err := os.ReadFile(d.cfg.StateFile)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, errors.New("the state file is damaged")
	}
	if c.Phones == nil {
		c.Phones = map[string]int{}
	}
	return c, nil
}

func (d *bindDesk) save(c bindCounts) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(d.cfg.StateFile), ".second-ca-") // 0600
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
	return os.Rename(tmp.Name(), d.cfg.StateFile)
}

// publicOnly lets acme build a binding from the public half, all the relay has.
type publicOnly struct{ key crypto.PublicKey }

func (p publicOnly) Public() crypto.PublicKey { return p.key }
func (publicOnly) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, errors.New("the relay has no account key")
}

// newBinding gets an account secret, signs account with it and forgets it.
func (d *bindDesk) newBinding(ctx context.Context, ca string, account *ecdsa.PublicKey) (json.RawMessage, error) {
	directory := &acme.Client{Directory: d.cfg.Directories[ca]}
	if _, err := directory.GetDirectory(ctx); err != nil {
		return nil, errors.New("the authority's directory cannot be read")
	}
	eab, err := d.cfg.NewEAB(ctx, ca)
	if err != nil {
		return nil, err
	}
	a := acme.Account{PrivateKey: publicOnly{account}}
	if err := a.SetExternalAccountBinding(ctx, directory, eab); err != nil {
		return nil, errors.New("the account secret is not usable") // err could quote it
	}
	return a.ExternalAccountBinding, nil
}
