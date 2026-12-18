package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func activeEntries(t *testing.T, path string) []museActiveEntry {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []museActiveEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestMuseActiveLifecycle(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	m := h.s.muse
	m.activePath = filepath.Join(h.dir, "muse-active.json")
	lock := filepath.Join(h.dir, "muse.lock")
	m.chat = func(context.Context, string) (museReply, error) {
		if _, err := os.Stat(lock); err != nil {
			t.Fatal("send outside shared lock", err)
		}
		return museReply{URL: fakeThread, Pending: true}, nil
	}
	m.read = func(context.Context, string, seenCounts) (museReply, error) {
		if _, err := os.Stat(lock); err != nil {
			return museReply{}, err
		}
		return museReply{URL: fakeThread, Text: "answer"}, nil
	}
	token, _ := h.login(nil)
	result, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "secret body"})
	if failed {
		t.Fatal(result)
	}
	entries := activeEntries(t, m.activePath)
	if len(entries) != 1 || entries[0].URL != fakeThread || entries[0].Owner != "mac-agent" ||
		entries[0].TaskID == "" || entries[0].DeliveryID != result || entries[0].Until.Sub(entries[0].Since) != 15*time.Minute {
		t.Fatalf("bad entry: %+v", entries)
	}
	if raw, _ := os.ReadFile(m.activePath); strings.Contains(string(raw), "secret body") {
		t.Fatal("message leaked")
	}
	for range 100 {
		out, failed := callMCP(t, h, token, "read_reply", map[string]any{"id": result})
		if failed {
			t.Fatal(out)
		}
		if out == "answer" {
			if entries := activeEntries(t, m.activePath); len(entries) != 0 {
				t.Fatal("answered entry remained", entries)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("answer not observed")
}

func TestMuseActiveForeignAndContinuedBusy(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	m := h.s.muse
	m.activePath = filepath.Join(h.dir, "muse-active.json")
	token, _ := h.login(nil)
	if result, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "first"}); failed {
		t.Fatal(result)
	}
	original := activeEntries(t, m.activePath)[0]
	foreign := original
	foreign.Owner = "phone-desk"
	foreign.Until = h.now.Add(-time.Minute)
	raw, _ := json.Marshal([]museActiveEntry{foreign})
	if err := writePrivate(m.activePath, raw); err != nil {
		t.Fatal(err)
	}
	m.cont = func(context.Context, string, string) (museReply, error) {
		t.Fatal("foreign thread opened")
		return museReply{}, nil
	}
	if out, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "second"}); !failed || !strings.Contains(out, "busy") || !strings.Contains(out, "다른 창구가 이 대화를 쓰는 중") {
		t.Fatal(out)
	}
	if entries := activeEntries(t, m.activePath); len(entries) != 1 || !sameActive(entries[0], foreign) {
		t.Fatal("foreign entry changed", entries)
	}
	if err := writePrivate(m.activePath, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	m.cont = func(context.Context, string, string) (museReply, error) {
		return museReply{}, refusal("busy")
	}
	if out, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "third"}); !failed || !strings.Contains(out, "busy") {
		t.Fatal(out)
	}
	if entries := activeEntries(t, m.activePath); len(entries) != 1 || entries[0].TaskID != original.TaskID || entries[0].DeliveryID != original.DeliveryID {
		t.Fatal("continued busy thread missing", entries)
	}
}

func TestMuseActiveExpiryRequiresVerification(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(nil)
	m := h.s.muse
	m.activePath = filepath.Join(h.dir, "muse-active.json")
	now := time.Now().UTC()
	entry := museActiveEntry{URL: fakeThread, Owner: "mac-agent", TaskID: "task_old", DeliveryID: "msg_old", Since: now.Add(-time.Hour), Until: now.Add(-time.Minute)}
	foreign := entry
	foreign.Owner = "phone-desk"
	foreign.URL = "https://muse.ai/thread/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	for _, tc := range []struct {
		name    string
		reply   museReply
		err     error
		removed bool
	}{
		{"pending", museReply{URL: fakeThread, Pending: true}, nil, false},
		{"unavailable", museReply{}, errors.New("offline"), false},
		{"answered", museReply{URL: fakeThread, Text: "done"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal([]museActiveEntry{entry, foreign})
			if err := writePrivate(m.activePath, raw); err != nil {
				t.Fatal(err)
			}
			m.read = func(_ context.Context, address string, _ seenCounts) (museReply, error) {
				if address != fakeThread {
					t.Fatal("foreign entry checked")
				}
				if _, err := os.Stat(filepath.Join(h.dir, "muse.lock")); err != nil {
					t.Fatal("expiry check outside lock", err)
				}
				return tc.reply, tc.err
			}
			m.checkExpiredMuse(now)
			entries := activeEntries(t, m.activePath)
			if tc.removed {
				if len(entries) != 1 || !sameActive(entries[0], foreign) {
					t.Fatal("answered expiry not removed", entries)
				}
			} else if len(entries) != 2 || !entries[0].Until.Equal(now.Add(15*time.Minute)) || !entries[0].Since.Equal(entry.Since) || !sameActive(entries[1], foreign) {
				t.Fatal("uncertain expiry not postponed", entries)
			}
		})
	}
}

func TestMuseActivePendingReadRepublishesSavedTask(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(nil)
	m := h.s.muse
	m.activePath = filepath.Join(h.dir, "muse-active.json")
	j := &delivery{threadRef: threadRef{Owner: "client", URL: fakeThread, Expires: time.Now().Add(time.Hour)}}
	m.jobs["msg_old"] = j
	m.tasks["task_old"] = &task{Thread: fakeThread, Owner: "client", LastDelivery: "msg_old"}
	m.mu.Lock()
	m.startRead("msg_old", j, func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	m.mu.Unlock()
	for range 100 {
		m.mu.Lock()
		busy := j.busy
		m.mu.Unlock()
		if !busy {
			entries := activeEntries(t, m.activePath)
			if len(entries) != 1 || entries[0].TaskID != "task_old" || entries[0].DeliveryID != "msg_old" {
				t.Fatal("pending persisted task not published", entries)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("read never finished")
}

func TestMuseActiveRegistryReadWaitsForSharedLock(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	m := h.s.muse
	m.activePath = filepath.Join(h.dir, "muse-active.json")
	token, _ := h.login(nil)
	if out, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "first"}); failed {
		t.Fatal(out)
	}
	m.cont = func(context.Context, string, string) (museReply, error) {
		return museReply{}, errors.New("should not open the foreign thread")
	}
	release, err := acquireMuseLock(context.Background(), filepath.Join(h.dir, "muse.lock"), "test")
	if err != nil {
		t.Fatal(err)
	}
	entry := activeEntries(t, m.activePath)[0]
	done := make(chan error, 1)
	go func() {
		out, err := m.call(h.s.tools[0], h.client, "Dot", map[string]any{"to": "muse", "text": "next"}, h.now)
		if err == nil {
			err = errors.New(out)
		}
		done <- err
	}()
	select {
	case err := <-done:
		release()
		t.Fatal("send bypassed shared lock", err)
	case <-time.After(100 * time.Millisecond):
	}
	entry.Owner = "phone-desk"
	raw, _ := json.Marshal([]museActiveEntry{entry})
	if err := writePrivate(m.activePath, raw); err != nil {
		release()
		t.Fatal(err)
	}
	release()
	select {
	case err := <-done:
		if !errors.Is(err, errMuseThreadBusy) {
			t.Fatal("registry was checked before lock acquisition", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("send did not acquire released lock")
	}
}

// sameActive compares entries by value. time.Time values must be compared with
// Equal: after a JSON round trip the zone pointer differs by TZ, so == fails
// under TZ=UTC even when the instant is the same.
func sameActive(a, b museActiveEntry) bool {
	return a.URL == b.URL && a.Owner == b.Owner && a.TaskID == b.TaskID && a.DeliveryID == b.DeliveryID && a.Since.Equal(b.Since) && a.Until.Equal(b.Until)
}
