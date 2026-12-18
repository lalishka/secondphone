package relay_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDenyFileDisconnectsAndBlocksUntilRemoved(t *testing.T) {
	h := startRelay(t)
	key := newKey(t)
	host, l := h.startPhone(t, key, "ok")
	other, _ := h.startPhone(t, newKey(t), "other")
	id := strings.TrimSuffix(host, "."+domain)
	active, err := h.dialTLS(host)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	path := filepath.Join(t.TempDir(), "deny")
	load := func(contents string) error {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return h.srv.LoadDenyFile(path)
	}
	if err := load("# abuse report\n\n" + id + "\n"); err != nil {
		t.Fatal(err)
	}
	if h.srv.Online(id) {
		t.Fatal("denied tunnel is still registered")
	}
	expectClosed(t, active, 2*time.Second)
	l.Close()
	if _, _, err := h.get(host); err == nil {
		t.Fatal("forwarded to denied phone")
	}
	if got, _, err := h.get(other); err != nil || got != "other" {
		t.Fatalf("unrelated phone affected: %q, %v", got, err)
	}
	for _, bad := range []string{"invalid\n", strings.Repeat("1", 26), strings.Repeat("a", 70000)} {
		if err := load(bad); err == nil {
			t.Fatal("invalid deny file accepted")
		}
	}
	if err := h.srv.LoadDenyFile(path + ".missing"); err == nil {
		t.Fatal("missing file accepted")
	}
	if _, w := h.register(t, key); w.Error == "" || w.Host != "" {
		t.Fatalf("failed reload lost existing deny list: %+v", w)
	}
	if err := load(""); err != nil {
		t.Fatal(err)
	}
	if _, w := h.register(t, key); w.Error != "" {
		t.Fatalf("removed ID still denied: %s", w.Error)
	}
}
