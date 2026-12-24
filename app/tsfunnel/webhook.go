package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Outbound notification webhooks. The Android app decides what may leave the
// phone (pause, Sensitive App Guard, package filter) and hands each delivery
// to POST /control/webhook; this process only sends it.

const (
	webhookTimeout    = 8 * time.Second
	webhookQueueSize  = 64
	webhookWorkers    = 2
	webhookMaxRequest = 256 << 10

	eventNotification = "notification"
	eventTest         = "test"
)

var (
	tailnetV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	// 0.0.0.0/8 is "this host": connecting to it reaches local listeners.
	thisHostV4 = netip.MustParsePrefix("0.0.0.0/8")
)

var (
	errWebhookTarget    = errors.New("loopback and unspecified addresses are not allowed")
	errWebhookTailnet   = errors.New("Tailscale addresses are not supported")
	errWebhookNotPublic = errors.New("the server name is not a public one")
	errWebhookNoAddress = errors.New("the server name has no address")
)

// webhookNotification is the notification half of a delivery, as the app
// sends it and as the receiver gets it.
type webhookNotification struct {
	ID        string `json:"id"`
	Package   string `json:"package"`
	App       string `json:"app"`
	Title     string `json:"title"`
	Room      string `json:"room,omitempty"`
	Text      string `json:"text"`
	Timestamp int64  `json:"timestamp"`
	Replyable bool   `json:"replyable"`
	ReplyKey  string `json:"reply_key,omitempty"`
}

// webhookRequest is the body of POST /control/webhook.
type webhookRequest struct {
	URL          string               `json:"url"`
	Secret       string               `json:"secret"`
	Event        string               `json:"event"`
	Notification *webhookNotification `json:"notification"`
	// Wait delivers before answering and reports the result (the Send Test
	// button). Without it the delivery is queued and the call returns at once.
	Wait bool `json:"wait"`
}

type webhookJob struct {
	url    string
	secret string
	event  string
	body   []byte
}

// webhookResult is what became of one delivery. It never holds the URL or any
// part of it, the secret or the payload, so it is safe to log and to show in the app.
type webhookResult struct {
	Event  string `json:"event"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Error  string `json:"error,omitempty"`
	At     int64  `json:"at"`
}

type webhookStatus struct {
	Last    *webhookResult `json:"last,omitempty"`
	Sent    int            `json:"sent"`
	Failed  int            `json:"failed"`
	Dropped int            `json:"dropped"`
}

type webhookSender struct {
	client *http.Client
	queue  chan webhookJob
	start  sync.Once
	now    func() time.Time
	// paused is asked again right before a queued notification leaves, so one
	// that was accepted just before the kill switch does not slip out after it.
	paused func() bool

	// How a public name is resolved and a public address dialed. Tests
	// replace them; the guard in dialContext stays in front of both.
	resolve    func(ctx context.Context, host string) ([]netip.Addr, error)
	directDial func(ctx context.Context, network, addr string) (net.Conn, error)

	mu     sync.Mutex
	status webhookStatus
}

func newWebhookSender(paused func() bool) *webhookSender {
	s := &webhookSender{
		queue:  make(chan webhookJob, webhookQueueSize),
		now:    time.Now,
		paused: paused,
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		directDial: (&net.Dialer{Timeout: webhookTimeout}).DialContext,
	}
	s.client = &http.Client{
		Timeout: webhookTimeout,
		Transport: &http.Transport{
			// Every connection, whatever the URL said, goes through the guard.
			DialContext:           s.dialContext,
			Proxy:                 nil,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   webhookTimeout,
			ResponseHeaderTimeout: webhookTimeout,
		},
		// A redirect could point anywhere, including a scheme or host the URL
		// check never saw. The receiver's answer is reported as it is instead.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return s
}

func isTailnetIP(ip netip.Addr) bool {
	return tailnetV4.Contains(ip) || tailnetV6.Contains(ip)
}

// blockedWebhookIP reports addresses a webhook may never be sent to: the
// app's RPC server and this process's control API both listen on loopback.
func blockedWebhookIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() ||
		thisHostV4.Contains(ip) || ip.Zone() != ""
}

func isLocalhostName(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// validateWebhookURL is the check on the URL as written. Names that only
// turn out to be loopback once resolved are caught at dial time.
func validateWebhookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("the webhook URL is not valid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("the webhook URL must start with http:// or https://")
	}
	host := normalizeHost(u.Hostname())
	if host == "" {
		return nil, errors.New("the webhook URL has no host")
	}
	if isLocalhostName(host) {
		return nil, errWebhookTarget
	}
	if ip, err := netip.ParseAddr(host); err == nil && blockedWebhookIP(ip) {
		return nil, errWebhookTarget
	}
	return u, nil
}

// resolveTarget turns the host of a connection into the addresses it may be
// dialed at. If any address a name resolves to is blocked, the whole name is.
func (s *webhookSender) resolveTarget(ctx context.Context, host string) ([]netip.Addr, error) {
	host = normalizeHost(host)
	if host == "" || isLocalhostName(host) {
		return nil, errWebhookTarget
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if blockedWebhookIP(ip) {
			return nil, errWebhookTarget
		}
		return []netip.Addr{ip.Unmap()}, nil
	}

	if !strings.Contains(host, ".") {
		return nil, errWebhookNotPublic
	}
	addrs, err := s.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errWebhookNoAddress
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, ip := range addrs {
		if blockedWebhookIP(ip) {
			return nil, errWebhookTarget
		}
		out = append(out, ip.Unmap())
	}
	// IPv4 first: many mobile networks have no IPv6 route, and a dead
	// address would eat the whole timeout.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Is4() && !out[j].Is4() })
	return out, nil
}

// dialContext is the transport's only way out. It dials vetted IP addresses,
// never names, so what was checked is what gets connected to.
func (s *webhookSender) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs, err := s.resolveTarget(ctx, host)
	if err != nil {
		return nil, err
	}
	var firstErr error
	for _, ip := range addrs {
		target := net.JoinHostPort(ip.String(), port)
		if isTailnetIP(ip) {
			return nil, errWebhookTailnet
		}
		conn, err := s.directDial(ctx, "tcp", target)
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

func signWebhook(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// webhookBody builds the JSON a receiver gets. The event name comes first so
// the payload reads the same way in every log.
func webhookBody(req webhookRequest, now time.Time) ([]byte, error) {
	switch req.Event {
	case eventTest:
		return json.Marshal(struct {
			Event     string `json:"event"`
			Service   string `json:"service"`
			Timestamp int64  `json:"timestamp"`
		}{eventTest, "droidpod", now.Unix()})
	case eventNotification:
		if req.Notification == nil {
			return nil, errors.New("notification is required for a notification event")
		}
		return json.Marshal(struct {
			Event string `json:"event"`
			webhookNotification
		}{eventNotification, *req.Notification})
	}
	return nil, errors.New("event must be \"notification\" or \"test\"")
}

// webhookErrText says what kind of failure a delivery met, in words the owner
// can act on. Never the error's own text: that can hold parts of the URL, and
// this one is logged and shown on the screen.
func webhookErrText(err error) string {
	for _, own := range []error{errWebhookTarget, errWebhookTailnet, errWebhookNotPublic, errWebhookNoAddress} {
		if errors.Is(err, own) {
			return own.Error()
		}
	}
	var (
		timeout  net.Error
		dns      *net.DNSError
		hostname x509.HostnameError
		cert     *tls.CertificateVerificationError
	)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "timed out after " + webhookTimeout.String()
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return "the server name was not found"
		}
		return "the server name could not be looked up"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the server refused the connection"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "there is no route to the server"
	case errors.As(err, &hostname):
		return "the server's certificate is not valid for this address"
	case errors.As(err, &cert):
		return "the server's certificate is not trusted"
	case errors.Is(err, http.ErrSchemeMismatch):
		return "the server does not answer with HTTPS"
	}
	return "the connection failed"
}

// clipText cuts s to at most max bytes without splitting a character, and
// marks the cut.
func clipText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// deliver sends one job and records the result. It never returns an error:
// a webhook that cannot be reached must not disturb anything else.
func (s *webhookSender) deliver(ctx context.Context, job webhookJob) webhookResult {
	res := webhookResult{Event: job.event, At: s.now().Unix()}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, job.url, bytes.NewReader(job.body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "DroidPod/"+serverVersion)
		req.Header.Set("X-DroidPod-Event", job.event)
		if job.secret != "" {
			req.Header.Set("X-DroidPod-Signature", signWebhook(job.secret, job.body))
		}
		var resp *http.Response
		if resp, err = s.client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			res.Status = resp.StatusCode
			res.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
			if !res.OK {
				res.Error = strings.TrimSpace("HTTP " + strconv.Itoa(resp.StatusCode) + " " + http.StatusText(resp.StatusCode))
			}
		}
	}
	if err != nil {
		res.Error = webhookErrText(err)
	}

	s.mu.Lock()
	s.status.Last = &res
	if res.OK {
		s.status.Sent++
	} else {
		s.status.Failed++
	}
	s.mu.Unlock()
	// The outcome only: no address, no secret, no notification content.
	if res.OK {
		log.Printf("[Webhook] %s: %d", job.event, res.Status)
	} else {
		log.Printf("[Webhook] %s failed: status=%d %s", job.event, res.Status, res.Error)
	}
	return res
}

func (s *webhookSender) worker() {
	for job := range s.queue {
		if job.event == eventNotification && s.paused != nil && s.paused() {
			s.countDropped()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), webhookTimeout)
		s.deliver(ctx, job)
		cancel()
	}
}

func (s *webhookSender) countDropped() {
	s.mu.Lock()
	s.status.Dropped++
	s.mu.Unlock()
}

// enqueue hands a job to the workers, or reports false when the queue is
// full: a burst of notifications is dropped rather than buffered without end.
func (s *webhookSender) enqueue(job webhookJob) bool {
	s.start.Do(func() {
		for i := 0; i < webhookWorkers; i++ {
			go s.worker()
		}
	})
	select {
	case s.queue <- job:
		return true
	default:
		s.countDropped()
		return false
	}
}

func (s *webhookSender) snapshot() webhookStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	if st.Last != nil {
		last := *st.Last
		st.Last = &last
	}
	return st
}

// handleControlWebhook is POST /control/webhook. Like the rest of the control
// API it is only reachable on loopback with the per-launch secret.
func (a *App) handleControlWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var req webhookRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, webhookMaxRequest)).Decode(&req); err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "the request is not valid JSON"})
		return
	}
	u, err := validateWebhookURL(req.URL)
	if err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	body, err := webhookBody(req, a.webhooks.now())
	if err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// The kill switch stops phone content from leaving. A test carries none
	// and is started by the person holding the phone, so it still goes out.
	if req.Event == eventNotification && a.isPaused() {
		a.webhooks.countDropped()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "paused"})
		return
	}
	job := webhookJob{url: u.String(), secret: req.Secret, event: req.Event, body: body}

	if req.Wait {
		ctx, cancel := context.WithTimeout(r.Context(), webhookTimeout)
		defer cancel()
		res := a.webhooks.deliver(ctx, job)
		writeControlJSON(w, http.StatusOK, map[string]any{
			"ok": res.OK, "delivered": res.OK, "status": res.Status, "error": res.Error,
		})
		return
	}
	if !a.webhooks.enqueue(job) {
		writeControlJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "queue_full"})
		return
	}
	writeControlJSON(w, http.StatusAccepted, map[string]any{"ok": true, "queued": true})
}
