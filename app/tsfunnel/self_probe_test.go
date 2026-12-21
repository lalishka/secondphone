package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The phone is online at the relay but does not answer through it: after a
// few failed rounds the watcher gives up, so the tunnel is built again.
func TestSelfProbeGivesUpAfterConsecutiveFailures(t *testing.T) {
	calls := 0
	probe := func(context.Context) error { calls++; return errors.New("timeout") }
	err := watchSelf(context.Background(), probe, func() bool { return true }, time.Millisecond, 3)
	if err == nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestSelfProbeCountsOnlyWhileReadyAndResetsOnSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	results := []error{errors.New("x"), errors.New("x"), nil, errors.New("x"), errors.New("x")}
	calls := 0
	probe := func(context.Context) error {
		r := results[calls]
		calls++
		if calls == len(results) {
			cancel()
		}
		return r
	}
	ready := true
	if err := watchSelf(ctx, probe, func() bool { return ready }, time.Millisecond, 3); err != nil {
		t.Fatalf("a success between failures resets the count: %v", err)
	}
	ready = false
	calls = 0
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	if err := watchSelf(ctx2, probe, func() bool { return ready }, time.Millisecond, 1); err != nil || calls != 0 {
		t.Fatalf("not online or no certificate yet: no probe (err=%v calls=%d)", err, calls)
	}
}
