package client

import (
	"testing"
	"time"
)

func TestRetryDelay(t *testing.T) {
	for _, c := range []struct {
		backoff, lived, wait, next time.Duration
	}{
		{time.Second, 2 * time.Hour, 0, time.Second},        // a long session: reconnect at once
		{16 * time.Second, 2 * time.Minute, 0, time.Second}, // whatever the backoff was
		{time.Second, 3 * time.Second, time.Second, 2 * time.Second},
		{8 * time.Second, time.Second, 8 * time.Second, 16 * time.Second},
		{32 * time.Second, time.Second, 32 * time.Second, 32 * time.Second}, // capped
	} {
		wait, next := retryDelay(c.backoff, c.lived)
		if wait != c.wait || next != c.next {
			t.Errorf("retryDelay(%v, %v) = %v, %v; want %v, %v", c.backoff, c.lived, wait, next, c.wait, c.next)
		}
	}
}
