package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const museActiveInterval = 15 * time.Minute
const museActiveOwner = "mac-agent"

var errMuseThreadBusy = errors.New("busy: 다른 창구가 이 대화를 쓰는 중")

type museActiveEntry struct {
	URL        string    `json:"url"`
	Owner      string    `json:"owner"`
	TaskID     string    `json:"task_id"`
	DeliveryID string    `json:"delivery_id"`
	Since      time.Time `json:"since"`
	Until      time.Time `json:"until"`
}

type museLockHeldKey struct{}

// The shared browser lock also serializes all registry reads and writes.
func (m *museBridge) beginMuseOperation(ctx context.Context, id, address string) (context.Context, []museActiveEntry, func(), error) {
	if m.activePath == "" {
		return ctx, nil, func() {}, nil
	}
	release, err := acquireMuseLock(ctx, filepath.Join(filepath.Dir(m.activePath), "muse.lock"), id)
	if err != nil {
		return ctx, nil, nil, err
	}
	entries := []museActiveEntry{}
	raw, err := os.ReadFile(m.activePath)
	if errors.Is(err, os.ErrNotExist) {
		err = m.saveActive(entries)
	} else if err == nil {
		err = json.Unmarshal(raw, &entries)
	}
	if err != nil {
		release()
		logf("could not read Muse active registry: %v", err)
		return ctx, nil, nil, errors.New("busy: Muse active registry unavailable")
	}
	for _, e := range entries {
		if e.URL == address && e.Owner != museActiveOwner {
			release()
			return ctx, nil, nil, errMuseThreadBusy
		}
	}
	finish := func() {
		if ctx.Err() != nil {
			logf("Muse operation interrupted; leaving shared lock for manual recovery")
			return
		}
		release()
	}
	return context.WithValue(ctx, museLockHeldKey{}, true), entries, finish, nil
}

func (m *museBridge) saveActive(entries []museActiveEntry) error {
	if m.activePath == "" {
		return nil
	}
	if entries == nil {
		entries = []museActiveEntry{}
	}
	raw, err := json.Marshal(entries)
	if err == nil {
		err = writePrivate(m.activePath, raw)
	}
	if err != nil {
		logf("could not write Muse active registry: %v", err)
	}
	return err
}

// A new delivery replaces the previous active delivery for the same URL.
// A busy observation preserves the existing entry, including its check time.
func (m *museBridge) markActive(entries []museActiveEntry, address, taskID, deliveryID string, observedBusy bool) error {
	now := time.Now().UTC()
	for i, e := range entries {
		if e.Owner == museActiveOwner && e.URL == address {
			if observedBusy {
				return nil
			}
			entries = append(entries[:i], entries[i+1:]...)
			break
		}
	}
	return m.saveActive(append(entries, museActiveEntry{
		URL: address, Owner: museActiveOwner, TaskID: taskID, DeliveryID: deliveryID,
		Since: now, Until: now.Add(museActiveInterval),
	}))
}

func (m *museBridge) clearActive(entries []museActiveEntry, address, deliveryID string) {
	for i, e := range entries {
		if e.Owner == museActiveOwner && e.URL == address && e.DeliveryID == deliveryID {
			_ = m.saveActive(append(entries[:i], entries[i+1:]...))
			return
		}
	}
}

// Check at most one overdue thread per operation, leaving foreign entries
// intact. The regular read adapter requires a stable answer and no stop button.
func (m *museBridge) checkExpiredMuse(now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ctx, entries, release, err := m.beginMuseOperation(ctx, "active-check", "")
	if err != nil {
		return
	}
	defer release()
	for i, e := range entries {
		if e.Owner != museActiveOwner || now.Before(e.Until) {
			continue
		}
		// A different owner may have reserved this URL while our own entry
		// was present. Leave its conversation alone.
		foreign := false
		for _, other := range entries {
			if other.URL == e.URL && other.Owner != museActiveOwner {
				foreign = true
				break
			}
		}
		m.mu.Lock()
		var seen seenCounts
		if j := m.jobs[e.DeliveryID]; j != nil {
			seen = j.Seen
		}
		m.mu.Unlock()
		read := m.inspect
		if read == nil {
			read = m.read
		}
		var reply museReply
		var readErr error
		if !foreign && read != nil {
			reply, readErr = read(ctx, e.URL, seen)
		}
		if readErr == nil && reply.URL == e.URL && !reply.Pending && strings.TrimSpace(reply.Text) != "" {
			m.clearActive(entries, e.URL, e.DeliveryID)
		} else {
			entries[i].Until = now.Add(museActiveInterval)
			_ = m.saveActive(entries)
		}
		return
	}
}

func (m *museBridge) monitorActiveMuse() {
	m.checkExpiredMuse(time.Now().UTC())
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for now := range ticker.C {
		m.checkExpiredMuse(now.UTC())
	}
}
