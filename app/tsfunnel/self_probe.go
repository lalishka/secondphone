package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net/http"
	"time"
)

const (
	selfProbeEvery = 2 * time.Minute
	selfProbeLimit = 3
)

// watchSelf calls probe every interval while ready says the relay has the phone
// online with a certificate. After limit failures in a row it returns an error:
// the relay holds the tunnel but nothing comes back through it (a "half-dead"
// tunnel, seen on sp1 on 2026-12-21), so the caller builds the tunnel again.
// It returns nil when ctx ends.
func watchSelf(ctx context.Context, probe func(context.Context) error, ready func() bool, interval time.Duration, limit int) error {
	failures := 0
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		if !ready() {
			failures = 0
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := probe(pctx)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			failures = 0
			continue
		}
		failures++
		log.Printf("[relay] self-check %d/%d failed: %v", failures, limit, err)
		if failures >= limit {
			return fmt.Errorf("relay shows the phone online but %d self-checks through it failed", limit)
		}
	}
}

// probeOwnHealth asks this phone's own public address for /health, through the
// relay, as any client would. Any HTTP answer counts: it went in and came back.
func probeOwnHealth(host string) func(context.Context) error {
	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/health", nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		return res.Body.Close()
	}
}
