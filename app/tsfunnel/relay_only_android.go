//go:build android && !legacy

package main

import "log"

// A stale setting must never silently expose a previously private server.
func serveLegacy(_ *App, _, _, _ string) {
	log.Fatal("Legacy transport is unavailable")
}
