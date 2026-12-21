package server

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

// Registrations are charged once per (IP, authenticated key) in a rolling
// hour, even if the tunnel disconnects. Server.mu serializes admissions.
type registrations struct {
	byIP  map[netip.Addr]map[string]struct{}
	queue []registration
}

type registration struct {
	ip      netip.Addr
	id      string
	expires time.Time
}

func (r *registrations) allow(ip netip.Addr, id string, limit int, now time.Time) bool {
	for len(r.queue) > 0 && !r.queue[0].expires.After(now) {
		old := r.queue[0]
		r.queue[0] = registration{}
		r.queue = r.queue[1:]
		delete(r.byIP[old.ip], old.id)
		if len(r.byIP[old.ip]) == 0 {
			delete(r.byIP, old.ip)
		}
	}
	if _, known := r.byIP[ip][id]; known {
		return true
	}
	if len(r.byIP[ip]) >= limit {
		return false
	}
	if r.byIP == nil {
		r.byIP = make(map[netip.Addr]map[string]struct{})
	}
	if r.byIP[ip] == nil {
		r.byIP[ip] = make(map[string]struct{})
	}
	r.byIP[ip][id] = struct{}{}
	r.queue = append(r.queue, registration{ip, id, now.Add(time.Hour)})
	return true
}

// Reserve capacity before Welcome. Never hold the shared lock during network I/O.
// A newer authenticated tunnel for the same key can replace a pending one.
func (s *Server) reserve(ip netip.Addr, id string) (*phone, error) {
	s.mu.Lock()
	if _, denied := s.denied[id]; denied {
		s.mu.Unlock()
		return nil, errors.New("device blocked by relay operator")
	}
	old := s.phones[id]
	if old == nil && len(s.phones) >= s.cfg.MaxPhones {
		s.mu.Unlock()
		return nil, errors.New("phone limit reached")
	}
	if !s.registrations.allow(ip, id, s.cfg.RegistrationsPerIPHour, time.Now()) {
		s.mu.Unlock()
		return nil, errors.New("registration rate limit reached")
	}
	p := &phone{}
	s.phones[id] = p
	s.mu.Unlock()
	if old != nil && old.sess != nil {
		old.sess.Close()
	}
	return p, nil
}

func (s *Server) unregister(id string, p *phone) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phones[id] == p {
		delete(s.phones, id)
		now := time.Now()
		s.offline[id] = now
		if len(s.offline) > s.cfg.MaxPhones {
			for k, t := range s.offline {
				if now.Sub(t) >= s.cfg.StartGrace {
					delete(s.offline, k)
				}
			}
		}
	}
}

const maxDenyFile = 64 << 10

// LoadDenyFile replaces the list of blocked device IDs with the IDs in path
// (one per line, "#" comments). Denied phones are disconnected at once and
// refused until removed. On any error the previous list stays in force.
func (s *Server) LoadDenyFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDenyFile+1))
	if err != nil {
		return err
	}
	if len(data) > maxDenyFile {
		return errors.New("deny file too large")
	}
	next := map[string]struct{}{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !validDeviceID(line) {
			return fmt.Errorf("deny file line %d: not a device id", i+1)
		}
		next[line] = struct{}{}
	}
	var drop []*yamux.Session
	s.mu.Lock()
	s.denied = next
	for id, p := range s.phones {
		if _, ok := next[id]; ok {
			delete(s.phones, id)
			if p.sess != nil {
				drop = append(drop, p.sess)
			}
		}
	}
	s.mu.Unlock()
	for _, sess := range drop {
		sess.Close()
	}
	return nil
}

func validDeviceID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}
