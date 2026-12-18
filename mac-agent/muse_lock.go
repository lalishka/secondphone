package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	museLockWait  = 20 * time.Second
	museLockRetry = 500 * time.Millisecond
)

var errMuseLockBusy = errors.New("busy: 다른 창구가 Muse 사용 중")

type museDeliveryKey struct{}

func acquireSharedMuseLock(ctx context.Context) (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	id, _ := ctx.Value(museDeliveryKey{}).(string)
	if id == "" {
		id = "unknown"
	}
	return acquireMuseLock(ctx, filepath.Join(home, ".local", "state", "orca-tools", "phone-desk", "muse.lock"), id)
}

// Only the successful mkdir owner may remove the shared lock. Recovery of
// abandoned locks is manual, after confirming browser activity has stopped.
func acquireMuseLock(ctx context.Context, path, deliveryID string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, museLockWait)
	defer cancel()
	for {
		if wait.Err() != nil {
			return nil, errMuseLockBusy
		}
		err := os.Mkdir(path, 0700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		timer := time.NewTimer(museLockRetry)
		select {
		case <-wait.Done():
			timer.Stop()
			return nil, errMuseLockBusy
		case <-timer.C:
		}
	}
	owner := fmt.Sprintf("mac-agent pid=%d delivery=%s at=%s\n", os.Getpid(), deliveryID, time.Now().UTC().Format(time.RFC3339Nano))
	ownerPath := filepath.Join(path, "owner")
	if err := os.WriteFile(ownerPath, []byte(owner), 0600); err != nil {
		// Leave an incomplete lock for manual recovery if owner creation failed.
		logf("Muse lock owner creation failed: %v", err)
		return nil, err
	}
	return func() {
		actual, err := os.ReadFile(ownerPath)
		if err != nil || string(actual) != owner {
			logf("Muse lock ownership changed; leaving lock untouched")
			return
		}
		if err := os.Remove(ownerPath); err != nil {
			logf("Muse lock owner removal failed: %v", err)
			return
		}
		if err := os.Remove(path); err != nil {
			logf("Muse lock removal failed: %v", err)
		}
	}, nil
}
