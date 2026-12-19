package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The phone's own test accepts exactly the envelope in this file.
func TestPhonePolicyContract(t *testing.T) {
	raw, err := os.ReadFile("../app/contract/owner-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Seed     string      `json:"seed"`
		Pin      string      `json:"pin"`
		Now      int64       `json:"now"`
		Days     int         `json:"days"`
		Owner    ownerPolicy `json:"owner"`
		Envelope struct {
			Policy    string `json:"policy"`
			Signature string `json:"signature"`
		} `json:"envelope"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	seed, _ := base64.RawURLEncoding.DecodeString(c.Seed)
	policy, sig := phoneEnvelope(ed25519.NewKeyFromSeed(seed), c.Pin, c.Owner, time.Unix(c.Now, 0), c.Days)
	if os.Getenv("OWNER_POLICY_CONTRACT_UPDATE") == "1" {
		t.Logf("\n\"policy\": %q,\n\"signature\": %q", policy, sig)
	}
	if policy != c.Envelope.Policy || sig != c.Envelope.Signature {
		t.Fatal("the envelope differs from the contract the phone accepts")
	}
}

func TestOwnerCLIPinsAndPushesToPhone(t *testing.T) {
	dir := t.TempDir()
	key, err := deviceKey(filepath.Join(dir, "device.key"))
	if err != nil {
		t.Fatal(err)
	}
	var keyReq, policyReq map[string]string
	phone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/owner/key":
			json.Unmarshal(raw, &keyReq)
			if keyReq["pairing_code"] != "123456" {
				writeJSON(w, 401, map[string]string{"error": "pairing_mismatch"})
				return
			}
			writeJSON(w, 200, map[string]string{"pin": "pin-from-the-phone-0001"})
		case "/owner/policy":
			json.Unmarshal(raw, &policyReq)
			writeJSON(w, 200, map[string]bool{"ok": true})
		default:
			w.WriteHeader(404)
		}
	}))
	defer phone.Close()
	oldBase, oldIn := phoneBase, ownerStdin
	defer func() { phoneBase, ownerStdin = oldBase, oldIn }()
	phoneBase = func(string) string { return phone.URL }
	host := "phone.sp.example.org"

	var out bytes.Buffer
	if err := ownerCLI([]string{"owner", "phone-policy", "-state", dir, "-phone", host}, &out); err == nil {
		t.Fatal("a policy was pushed to a phone that was never pinned")
	}
	ownerStdin = strings.NewReader("000000\n")
	if err := ownerCLI([]string{"owner", "phone-key", "-state", dir, "-phone", host}, &out); err == nil || strings.Contains(err.Error(), "000000") {
		t.Fatalf("wrong code: %v", err)
	}
	ownerStdin = strings.NewReader("123 456\n")
	if err := ownerCLI([]string{"owner", "phone-key", "-state", dir, "-phone", host}, &out); err != nil {
		t.Fatal(err)
	}
	if keyReq["key"] != base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) {
		t.Fatal("the phone was not sent this Mac's public key")
	}
	// The start of the pin is printed so the owner can compare it with the phone's screen.
	if !strings.Contains(out.String(), "pin-from") || strings.Contains(out.String(), "pin-from-") {
		t.Fatalf("output %q", out.String())
	}
	saved, _ := os.ReadFile(filepath.Join(dir, "phones.json"))
	info, _ := os.Stat(filepath.Join(dir, "phones.json"))
	if !strings.Contains(string(saved), "pin-from-the-phone-0001") || info.Mode().Perm() != 0o600 || strings.Contains(string(saved)+out.String(), "123456") {
		t.Fatalf("phones.json %q mode %v", saved, info.Mode())
	}

	if err := os.WriteFile(filepath.Join(dir, "owner.json"), []byte(`{"autoApprove":true,"reconnect":true,"local":true,"linkHash":"`+hashOf("k")+`","allow":[{"name":"ChatGPT","redirectHosts":["chatgpt.com"]}],"refreshDays":365}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ownerCLI([]string{"owner", "phone-policy", "-state", dir, "-phone", host, "-days", "30"}, &out); err != nil {
		t.Fatal(err)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(policyReq["signature"])
	if !ed25519.Verify(key.Public().(ed25519.PublicKey), []byte(phonePolicyContext+policyReq["policy"]), sig) {
		t.Fatal("the policy is not signed with the device key")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(policyReq["policy"])
	var p map[string]any
	json.Unmarshal(raw, &p)
	life := int64(p["expires"].(float64)) - time.Now().Unix()
	if p["pin"] != "pin-from-the-phone-0001" || p["autoApprove"] != true || p["reconnect"] != true || p["linkHash"] != hashOf("k") ||
		p["local"] != nil || p["refreshDays"] != nil || life < 29*86400 || life > 30*86400 || p["serial"].(float64) <= 0 {
		t.Fatalf("policy sent to the phone: %v", p)
	}
	for _, args := range [][]string{
		{"owner", "phone-policy", "-state", dir, "-phone", "bad host/x"},
		{"owner", "phone-policy", "-state", dir, "-phone", host, "-days", "500"},
		{"owner", "phone-policy", "-state", dir},
	} {
		if err := ownerCLI(args, &out); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
