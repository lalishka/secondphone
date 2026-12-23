package main

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"strings"
)

// A phone behind this hub moves to another relay (relay_trial.go). An AI that
// reaches it only through the hub cannot call the new address, so the hub makes
// the call that proves it: it asks the phone, over the address it knows, for
// the new one, sends relay_confirm there, and from then on uses that one. The
// new address must be of the same phone: its first label comes from the phone's
// key, whatever the relay. Anyone can put that label before a domain of their
// own, so before the hub notes the address, whatever answers there has to sign
// a one-time request with that key.

// relayHosts reads the phone's address and the one being tried from an answer
// to phone_settings get.
func relayHosts(out map[string]any) (own, trial string) {
	var st struct {
		Relay struct {
			URL   string `json:"mcp_url"`
			Trial struct {
				URL string `json:"mcp_url"`
			} `json:"trial"`
		} `json:"relay"`
	}
	raw, _ := json.Marshal(remoteStatusFields(out))
	_ = json.Unmarshal(raw, &st)
	host := func(s string) string {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Port() != "" || !validDNSName(u.Hostname()) {
			return ""
		}
		return u.Hostname()
	}
	return host(st.Relay.URL), host(st.Relay.Trial.URL)
}

func samePhoneHost(a, b string) bool {
	x, _, _ := strings.Cut(a, ".")
	y, _, _ := strings.Cut(b, ".")
	return x != "" && x == y
}

// proveRemoteAt checks that the phone r is what answers at host.
func (a *App) proveRemoteAt(ctx context.Context, r hubRemote, host string) *phoneError {
	a.mu.Lock()
	self := a.hubSelfNameLocked()
	a.mu.Unlock()
	pe := a.askPhone(ctx, "here", r.Name, self, host)
	switch {
	case pe == nil:
		return nil
	case pe.Code == "device_unreachable":
		return &phoneError{outcomeNotSent, pe.Code, r.Name + " did not answer at its new address."}
	case pe.Code == "device_error" || pe.Code == "hub_unavailable":
		return pe
	}
	return &phoneError{outcomeNotSent, "device_error", "What answers at the new address did not prove to be " + r.Name + ", so this hub does not use it."}
}

func (a *App) confirmRemoteRelay(ctx context.Context, args map[string]any, caller rpcCaller, r hubRemote) (map[string]any, *phoneError) {
	get := map[string]any{"action": "get"}
	next := r.NextHost
	out, pe := a.callRemote(ctx, "phone_settings", get, caller, r, false)
	switch {
	case pe == nil:
		_, trial := relayHosts(out)
		if trial == "" {
			// Its own refusal says why: no trial, or no permission.
			return a.callRemote(ctx, "phone_settings", args, caller, r, true)
		}
		if !samePhoneHost(r.Host, trial) {
			return nil, &phoneError{outcomeNotSent, "device_error", r.Name + " gave an address that is not its own."}
		}
		next = trial
	case next == "":
		return nil, pe
	}
	if no := a.proveRemoteAt(ctx, r, next); no != nil {
		return nil, no
	}
	if pe == nil {
		// Before the call: if its answer is lost, this is how it is found again.
		if err := a.setRemoteHost(r, func(h *hubRemote) { h.NextHost = next }); err != nil {
			return nil, &phoneError{outcomeNotSent, "setting_not_saved", "this phone could not write down the new address of " + r.Name}
		}
	}
	there := r
	there.Host, there.NextHost = next, ""
	if pe != nil {
		// Gone from the old address: it may have moved without the answer getting here.
		out, pe := a.callRemote(ctx, "phone_settings", get, caller, there, false)
		if pe != nil {
			return nil, pe
		}
		if own, _ := relayHosts(out); own != next {
			return nil, &phoneError{outcomeUnknown, "relay_not_ready", r.Name + " has not finished moving."}
		}
		if err := a.adoptRemoteHost(r, next); err != nil {
			return nil, &phoneError{outcomeUnknown, "setting_not_saved", "this phone could not write down the new address of " + r.Name}
		}
		return textResult(nil, marshalResult(map[string]any{"moved": true, "outcome": outcomeSent}), false), nil
	}
	out, pe = a.callRemote(ctx, "phone_settings", args, caller, there, true)
	if pe != nil {
		return nil, pe
	}
	if moved, _ := remoteStatusFields(out)["moved"].(bool); moved {
		if err := a.adoptRemoteHost(r, next); err != nil {
			// NextHost is on disk: relay_confirm again adopts it.
			return nil, &phoneError{outcomeUnknown, "setting_not_saved", r.Name + " has moved, but this phone could not write that down. Call relay_confirm again."}
		}
	}
	return out, nil
}

// setRemoteHost changes the entry of r, if it is still there.
func (a *App) setRemoteHost(r hubRemote, change func(*hubRemote)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Hub == nil {
		return nil
	}
	for i := range a.state.Hub.Remotes {
		h := &a.state.Hub.Remotes[i]
		if h.Name != r.Name || h.Host != r.Host {
			continue
		}
		before := *h
		change(h)
		err := a.saveStateLocked()
		if err != nil {
			*h = before
		}
		return err
	}
	return nil
}

// adoptRemoteHost uses host for r from now on, also for the scripts AIs saved
// there (hub_scripts.go).
func (a *App) adoptRemoteHost(r hubRemote, host string) error {
	if err := a.setRemoteHost(r, func(h *hubRemote) { h.Host, h.NextHost = host, "" }); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id := range a.state.HubScripts {
		for i := range a.state.HubScripts[id] {
			if s := &a.state.HubScripts[id][i]; s.Host == r.Host {
				s.Host = host
			}
		}
	}
	for i := range a.state.HubScriptDrops {
		if d := &a.state.HubScriptDrops[i]; d.Host == r.Host {
			d.Host = host
		}
	}
	log.Printf("[Settings] a phone behind this hub moved to another relay")
	return a.saveStateLocked()
}
