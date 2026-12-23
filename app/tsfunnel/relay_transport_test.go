package main

import (
	"os"
	"path/filepath"
	"testing"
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
