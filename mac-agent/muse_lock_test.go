package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMuseLockKeepsForeignOwnerEvenWhenOld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "muse.lock")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	owner := "phone-desk at=" + time.Now().Add(-10*time.Minute).Format(time.RFC3339)
	if err := os.WriteFile(filepath.Join(path, "owner"), []byte(owner), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := acquireMuseLock(ctx, path, "msg_test"); !errors.Is(err, errMuseLockBusy) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(path, "owner")); err != nil || string(got) != owner {
		t.Fatal("foreign lock changed", err)
	}
}

func TestMuseLockReleasePreservesReplacementOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "muse.lock")
	release, err := acquireMuseLock(context.Background(), path, "msg_test")
	if err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(path, "owner")
	if err := os.WriteFile(owner, []byte("phone-desk"), 0600); err != nil {
		t.Fatal(err)
	}
	release()
	if got, err := os.ReadFile(owner); err != nil || string(got) != "phone-desk" {
		t.Fatal("replacement lock removed", err)
	}
}
