package main

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceKeyStableAndPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "device.key")
	first, err := deviceKey(p)
	if err != nil || len(first) != ed25519.PrivateKeySize {
		t.Fatal("key creation failed", err)
	}
	second, err := deviceKey(p)
	info, statErr := os.Stat(p)
	if err != nil || statErr != nil || !first.Equal(second) || info.Mode().Perm() != 0600 {
		t.Fatal("unstable or exposed device key")
	}
	invalid := bytes.Repeat([]byte{1}, ed25519.PrivateKeySize)
	for _, raw := range [][]byte{invalid, invalid[:10]} {
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := deviceKey(p); err == nil {
			t.Fatal("accepted corrupt key")
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, raw) {
			t.Fatal("overwrote corrupt key")
		}
	}
}

func TestMacAgentRejectsBadConfig(t *testing.T) {
	for _, args := range [][]string{nil, {"-domain", "example.com"}, {"-domain", "bad.example/path", "-account", "u0:personal", "-aside", "/bin/echo"}, {"-domain", "example.com", "-account", "u0:personal", "-aside", "relative"}, {"-domain", "example.com", "-account", "u0:personal", "-aside", "/does/not/exist"}} {
		if _, err := parseConfig(args); err == nil {
			t.Fatal("accepted bad options", args)
		}
	}
}

func TestLocalPairingDialog(t *testing.T) {
	script := dialogScript("123456")
	if !strings.Contains(script, "display dialog") || !strings.Contains(script, "123456") || strings.Contains(script, "notification") || strings.Contains(script, " log ") {
		t.Fatal("pairing must use a transient dialog")
	}
}
