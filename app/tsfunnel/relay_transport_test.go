package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

func TestRelayIdentityPersistsAndRejectsCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.key")
	first, err := loadRelayKey(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadRelayKey(path)
	if err != nil || !first.Equal(second) {
		t.Fatal("identity changed after reload")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("identity file is not private")
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRelayKey(path); err == nil {
		t.Fatal("a corrupt identity must not be replaced")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "corrupt" {
		t.Fatal("corrupt identity was modified")
	}
}

func TestRelayAddressAndHostValidation(t *testing.T) {
	for _, v := range []string{"relay.sp.log8.kr:443", "relay.example.net:8443"} {
		if _, err := normalizeRelayAddr(v); err != nil {
			t.Errorf("valid address rejected: %v", err)
		}
	}
	for _, v := range []string{"https://relay.sp.log8.kr", "relay.sp.log8.kr:0", "user@relay.sp.log8.kr:443", "relay.sp.log8.kr:443/path", "localhost:443"} {
		if _, err := normalizeRelayAddr(v); err == nil {
			t.Errorf("invalid address accepted: %s", v)
		}
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	host := client.Host(pub, "sp.log8.kr")
	if !validRelayHost(pub, host) {
		t.Fatal("derived host refused")
	}
	if validRelayHost(pub, host+"/mcp") || validRelayHost(pub, "wrong.sp.log8.kr") {
		t.Fatal("invalid host accepted")
	}
}

func TestRelayDefaultAndCertificateCacheIsolation(t *testing.T) {
	if mode, err := parseMode(""); err != nil || mode != modeRelay {
		t.Fatalf("default = %s, %v", mode, err)
	}
	if relayCertDirectory("state", "") == relayCertDirectory("state", stagingACMEURL) {
		t.Fatal("staging and production cache must differ")
	}
}

func TestRelayIdentityConcurrentCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.key")
	var wg sync.WaitGroup
	keys := make([]ed25519.PrivateKey, 16)
	errs := make([]error, len(keys))
	for i := range keys {
		wg.Add(1)
		go func(i int) { defer wg.Done(); keys[i], errs[i] = loadRelayKey(path) }(i)
	}
	wg.Wait()
	for i := range keys {
		if errs[i] != nil || !keys[0].Equal(keys[i]) {
			t.Fatalf("concurrent identity mismatch at %d: %v", i, errs[i])
		}
	}
}
