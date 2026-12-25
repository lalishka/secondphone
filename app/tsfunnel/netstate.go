package main

import (
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// networkManager follows the network Android reports, so connections and
// certificate requests do not wait on the one the phone has left.
type networkManager struct {
	mu           sync.Mutex
	online       bool
	ifaces       string
	defaultIface string
	certWake     chan struct{}
	changed      func() // another network, or none; not for a new IPv6 address on this one
}

func newNetworkManager(ifaces, defaultIface string) *networkManager {
	// Online until Android says otherwise.
	return &networkManager{online: true, ifaces: ifaces, defaultIface: strings.TrimSpace(defaultIface), certWake: make(chan struct{}, 1)}
}

// certWakeCh returns a channel signaled whenever the host network comes back
// online or its interfaces/DNS change, so ACME retries do not sit in backoff.
func (m *networkManager) certWakeCh() <-chan struct{} {
	return m.certWake
}

func (m *networkManager) signalCertWake() {
	select {
	case m.certWake <- struct{}{}:
	default:
	}
}

// ipv4Of picks the IPv4 addresses out of "wlan0=192.168.0.7/24;wlan0=2001:db8::7/64".
func ipv4Of(ifaces string) []string {
	var out []string
	for _, one := range strings.Split(ifaces, ";") {
		if _, addr, ok := strings.Cut(one, "="); ok && !strings.Contains(addr, ":") {
			out = append(out, one)
		}
	}
	slices.Sort(out)
	return out
}

// applyUpdate records Android's network snapshot. On a change, idle
// connections of the old network are closed and a waiting certificate request
// is woken.
func (m *networkManager) applyUpdate(ifaces, defaultIface, dns string, online bool, reason string) {
	defaultIface = strings.TrimSpace(defaultIface)
	m.mu.Lock()
	wasOnline := m.online
	ifacesChanged := m.ifaces != ifaces || m.defaultIface != defaultIface
	moved := wasOnline != online || m.defaultIface != defaultIface || !slices.Equal(ipv4Of(m.ifaces), ipv4Of(ifaces))
	m.online, m.ifaces, m.defaultIface = online, ifaces, defaultIface
	m.mu.Unlock()

	resetDNS := ifacesChanged || wasOnline != online
	dnsChanged := androidDNS.update(dns, resetDNS)
	if moved && m.changed != nil {
		m.changed()
	}
	if resetDNS || dnsChanged {
		androidDNS.closeIdleConnections()
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
	if reason == "" {
		reason = "android_network_change"
	}
	if !online {
		if wasOnline {
			log.Printf("[Network] Host network offline (%s)", reason)
		}
		return
	}
	if !wasOnline {
		log.Printf("[Network] Host network back online (%s, default=%s)", reason, defaultIface)
	}
	if !wasOnline || ifacesChanged || dnsChanged {
		m.signalCertWake()
	}
}
