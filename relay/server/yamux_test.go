package server

import (
	"testing"

	"github.com/hashicorp/yamux"
)

func TestYamuxLimits(t *testing.T) {
	cfg := tunnelConfig()
	if err := yamux.VerifyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.AcceptBacklog > 4 || cfg.MaxStreamWindowSize > 256*1024 {
		t.Fatalf("unbounded incoming streams: backlog %d, window %d", cfg.AcceptBacklog, cfg.MaxStreamWindowSize)
	}
}
