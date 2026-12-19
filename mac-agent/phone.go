package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The owner's phones accept a policy signed with this Mac's device key, once
// the owner pinned the key on the phone with a pairing code from its screen.
// The phone then applies the policy by itself, whether or not the Mac is on.
const (
	phonePolicyContext = "secondphone/owner-policy/v1\n"
	phonePolicyMaxDays = 400
)

var (
	phoneHost            = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*\.)+[a-z]{2,}$`)
	phoneBase            = func(host string) string { return "https://" + host }
	ownerStdin io.Reader = os.Stdin
)

// phonePolicy is the part of the owner's policy a phone understands, bound to
// one pinning on one phone.
type phonePolicy struct {
	Pin         string      `json:"pin"`
	Serial      int64       `json:"serial"`
	Expires     int64       `json:"expires"`
	AutoApprove bool        `json:"autoApprove"`
	Reconnect   bool        `json:"reconnect,omitempty"`
	LinkHash    string      `json:"linkHash,omitempty"`
	Allow       []allowRule `json:"allow,omitempty"`
}

// phoneEnvelope signs the owner's policy for the phone that issued pin. The
// time is the serial number, so a later policy always replaces an earlier one.
func phoneEnvelope(key ed25519.PrivateKey, pin string, p ownerPolicy, now time.Time, days int) (policy, signature string) {
	raw, _ := json.Marshal(phonePolicy{Pin: pin, Serial: now.Unix(), Expires: now.Add(time.Duration(days) * 24 * time.Hour).Unix(),
		AutoApprove: p.AutoApprove, Reconnect: p.Reconnect, LinkHash: p.LinkHash, Allow: p.Allow})
	policy = base64.RawURLEncoding.EncodeToString(raw)
	return policy, base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(phonePolicyContext+policy)))
}

func phonePost(host, path string, body any, into any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 30 * time.Second}
	res, err := c.Post(phoneBase(host)+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		return errors.New("the phone could not be reached")
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != 200 {
		var refusal struct {
			Error string `json:"error"`
		}
		json.Unmarshal(answer, &refusal)
		if !regexp.MustCompile(`^[a-z_]{1,40}$`).MatchString(refusal.Error) {
			refusal.Error = "refused"
		}
		return fmt.Errorf("the phone answered %d %s", res.StatusCode, refusal.Error)
	}
	if into != nil {
		return json.Unmarshal(answer, into)
	}
	return nil
}

func loadPhonePins(dir string) (map[string]string, error) {
	pins := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dir, "phones.json"))
	if errors.Is(err, os.ErrNotExist) {
		return pins, nil
	}
	if err != nil {
		return nil, err
	}
	return pins, json.Unmarshal(raw, &pins)
}

// pinPhone sends this Mac's public key to the phone with the pairing code the
// owner reads from the phone screen, and keeps the pin the phone answers with.
// It returns the start of that pin, which the phone shows in its settings.
func pinPhone(dir, host string) (string, error) {
	key, err := existingDeviceKey(dir)
	if err != nil {
		return "", err
	}
	line, _ := bufio.NewReader(io.LimitReader(ownerStdin, 64)).ReadString('\n')
	code := strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(line))
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		return "", errors.New("give the six digits from the phone on standard input")
	}
	var answer struct {
		Pin string `json:"pin"`
	}
	if err := phonePost(host, "/owner/key", map[string]string{
		"key": base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), "pairing_code": code}, &answer); err != nil {
		return "", err
	}
	if answer.Pin == "" {
		return "", errors.New("the phone gave no pin")
	}
	pins, err := loadPhonePins(dir)
	if err != nil {
		return "", err
	}
	pins[host] = answer.Pin
	raw, _ := json.MarshalIndent(pins, "", " ")
	return answer.Pin[:min(len(answer.Pin), 8)], writePrivate(filepath.Join(dir, "phones.json"), append(raw, '\n'))
}

// pushPhonePolicy signs the owner's policy and sends it to a pinned phone.
func pushPhonePolicy(dir, host string, days int) error {
	if days < 1 || days > phonePolicyMaxDays {
		return fmt.Errorf("-days must be 1 to %d", phonePolicyMaxDays)
	}
	key, err := existingDeviceKey(dir)
	if err != nil {
		return err
	}
	pins, err := loadPhonePins(dir)
	if err != nil {
		return err
	}
	if pins[host] == "" {
		return errors.New("this phone has not pinned the Mac's key; run owner phone-key first")
	}
	p, err := loadPolicy(filepath.Join(dir, "owner.json"))
	if err != nil {
		return err
	}
	policy, signature := phoneEnvelope(key, pins[host], p, time.Now(), days)
	return phonePost(host, "/owner/policy", map[string]string{"policy": policy, "signature": signature}, nil)
}
