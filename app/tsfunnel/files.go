package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Files to and from the phone (phone_file, files_tool.go). The bytes do not
// pass through MCP: the phone makes an address that is good for one file, once,
// and the AI's computer puts the file there, or takes it, with curl. The rules,
// and why each is there, are in docs/security.md ("Files"):
//
//   - An address is a random 256-bit secret kept in memory only. A wrong, used
//     or ended one is answered like any page that does not exist.
//   - It is good for the file it was made for: the size and SHA-256 are fixed
//     before the first byte, and a file that differs is not saved.
//   - Pause, Revoke and Revoke All end every transfer they concern at once.
//   - Nothing leaves the phone before the owner's notice is up.
//   - Transfers have limits of their own. Full or broken, they take nothing
//     from /mcp, approvals, the hub or updates.

// The limits of phone_file, all in one place.
const (
	fileMaxSize   int64 = 1 << 30 // one file
	fileMaxDay    int64 = 2 << 30 // through the relay in 24 hours, both ways together
	fileMaxMoving       = 2       // at once
	fileMaxCall         = 10      // files in one call
	fileMaxOpen         = 20      // addresses open at once
	fileMaxKept         = 100     // that are over, for their status
	fileSpare     int64 = 500 << 20

	// This many wrong addresses in a minute are answered at once, further
	// ones later and later. fileMaxSlow is how many may wait for that.
	fileFreeTries = 10
	fileSlowStep  = 500 * time.Millisecond
	fileMaxSlow   = 8
	// fileYieldAt is with how many open connections through the relay files give
	// theirs up. The relay lets one address hold 48 and all together 64
	// (relay/server), and refuses or closes others beyond that.
	fileYieldAt = 32
	// fileRefusedFor is how long a refused upload may go on sending.
	fileRefusedFor = 2 * time.Second
	// wifiDoorConns is how many connections the door on the Wi-Fi takes.
	wifiDoorConns = 8
)

type fileLimits struct {
	start time.Duration // to begin, or to go on after a cut
	life  time.Duration // of one transfer
	idle  time.Duration // without a byte
}

// The states of a transfer. The last four are its end.
const (
	filePicking     = "picking"     // out: the picker is open on the phone
	fileReady       = "ready"       // out: may be taken
	fileWaiting     = "waiting"     // in: nothing arrived yet
	fileMoving      = "moving"      // bytes are on their way
	fileInterrupted = "interrupted" // goes on where it stopped
	fileSaving      = "saving"      // in: all of it is here
	fileArrived     = "arrived"     // in, Android 8 and 9: a person or the AI chooses where to save
	fileSaved       = "saved"
	fileTaken       = "taken"
	fileFailed      = "failed"
	fileCancelled   = "cancelled"
)

// How Recent activity tells it.
const (
	fileStarted = "started"
	fileDone    = "done"
	fileStopped = "stopped"
)

type transfer struct {
	id, owner string // owner is the client
	run       string // what Revoke ends it by (runID)
	caller    rpcCaller
	out       bool // from the phone
	name      string
	size      int64
	max       int64 // out: how big a file may be chosen
	sha       string
	base      string // the phone's address through the relay
	key       string // of the index: the hash of secret
	secret    string
	sdk       int
	metered   bool
	wifiIP    string
	// wifiOnly is why this file may not pass the relay (an error code), or "".
	wifiOnly string

	// turn is the AI's turn at the screen that the file window belongs to, 0
	// when there is no window to close (endTurns).
	turn int64

	state     string
	over      bool
	code, msg string // why it failed
	folder    string
	done      int64 // bytes here, or sent
	noticed   bool  // the owner's notice is up
	deadline  time.Time
	lifeEnd   time.Time
	conn      *fileConn
}

// fileConn is the one connection that moves a transfer's bytes.
type fileConn struct {
	cut   func()
	drop  func() // closes it at once
	cutBy bool
	// own: the bytes are through and this connection only has its answer to
	// write, which the end of the transfer does not cut.
	own   bool
	relay bool
	left  int64
	gone  chan struct{}
}

type relaySaid struct {
	off bool
	at  time.Time
}

type fileStore struct {
	app    *App
	dir    string
	limits fileLimits

	mu       sync.Mutex
	byID     map[string]*transfer
	bySecret map[string]*transfer
	moving   int
	sweeping bool
	conns    int // open through the relay, whatever they are for
	// updateAsked is when files first kept an update waiting; filesHeld stops
	// new transfers for a while once that is long ago.
	updateAsked, filesHeld time.Time
	day                    map[int64]int64 // relay bytes by ten minutes since 1970
	dayPath                string
	// counted is what passed since the start; saved is up to where the file at
	// dayPath accounts for it. No byte moves unless saved is ahead.
	counted, saved int64
	saving         sync.Mutex // one writer of dayPath at a time; taken before mu

	tries     int
	triesFrom time.Time
	slow      int

	host string
	tls  *tls.Config
	door *wifiDoor

	// free is the phone's free storage; tests replace it.
	free func() int64
	// askRelay reads a page of the relay; tests replace it.
	askRelay  func(ctx context.Context, addr, page string) (*http.Response, error)
	relaySays map[string]relaySaid // by the relay's address
}

func newFileStore(a *App, stateDir string) *fileStore {
	f := &fileStore{app: a, dir: filepath.Join(stateDir, "transfers"), dayPath: filepath.Join(stateDir, "files-day.json"),
		limits: fileLimits{start: 10 * time.Minute, life: time.Hour, idle: 30 * time.Second},
		byID:   map[string]*transfer{}, bySecret: map[string]*transfer{}, day: map[int64]int64{}, relaySays: map[string]relaySaid{}}
	f.askRelay = f.getFromRelay
	f.free = func() int64 {
		var st unix.Statfs_t
		if err := unix.Statfs(f.dir, &st); err != nil {
			log.Printf("[Files] free storage is not known: %v", err)
			return 0
		}
		return int64(st.Bavail) * int64(st.Bsize)
	}
	// Whatever a transfer left when the process ended belongs to nobody now.
	_ = os.RemoveAll(f.dir)
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		log.Printf("[Files] no room for transfers: %v", err)
	}
	if raw, err := os.ReadFile(f.dayPath); err == nil {
		_ = json.Unmarshal(raw, &f.day)
	}
	if f.day == nil {
		f.day = map[int64]int64{}
	}
	return f
}

func fileKey(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (f *fileStore) path(t *transfer) string { return filepath.Join(f.dir, t.id) }

// ---- how much passed the relay --------------------------------------------

const (
	fileDaySlot = 600 // seconds
	// fileDayAhead is written down before it is used, so that a process that
	// ends in the middle has counted too much rather than too little.
	fileDayAhead int64 = 64 << 20
	fileDayLow   int64 = 4 << 20
)

func (f *fileStore) spend(n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spendLocked(n)
}

func (f *fileStore) spendLocked(n int64) {
	f.day[f.app.now().Unix()/fileDaySlot] += n
	f.counted += n
}

func (f *fileStore) usedToday() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usedLocked()
}

// usedLocked is the amount of the last 24 hours, never of less: a slot counts
// until its last second is a day old.
func (f *fileStore) usedLocked() int64 {
	now := f.app.now().Unix()
	var used int64
	for slot, n := range f.day {
		switch {
		case (slot+1)*fileDaySlot <= now-24*3600:
			delete(f.day, slot)
			continue
		case slot > now/fileDaySlot: // the clock was set back: its day starts now
			delete(f.day, slot)
			defer func() { f.day[now/fileDaySlot] += n }()
		}
		used += n
	}
	return used
}

// saveDay writes the count down, with what the open connections may use next.
func (f *fileStore) saveDay() {
	f.saving.Lock()
	defer f.saving.Unlock()
	f.mu.Lock()
	day, upTo := maps.Clone(f.day), f.counted
	for _, t := range f.byID {
		if t.conn != nil && t.conn.relay {
			day[f.app.now().Unix()/fileDaySlot] += fileDayAhead
			upTo += fileDayAhead
			break
		}
	}
	f.mu.Unlock()
	raw, _ := json.Marshal(day)
	if err := writeFileAtomic(f.dayPath, raw); err != nil {
		log.Printf("[Files] the day's amount could not be written: %v", err)
		return
	}
	f.mu.Lock()
	f.saved = upTo
	f.mu.Unlock()
}

// dayAhead sees to it that the next bytes through the relay are written down
// before they move.
func (f *fileStore) dayAhead(c *fileConn) {
	if !c.relay {
		return
	}
	f.mu.Lock()
	low := f.saved-f.counted < fileDayLow
	f.mu.Unlock()
	if low {
		f.saveDay()
	}
}

// relayTakesFiles asks the relay whether it carries files now: whoever runs it
// can stop new ones when the month's traffic runs out. Only a clear "off"
// counts. An older relay, another page or no answer means yes, and nothing but
// phone_file ever asks.
func (f *fileStore) relayTakesFiles(ctx context.Context) bool {
	addr := f.app.relayOf(ctx)
	f.mu.Lock()
	said, known := f.relaySays[addr]
	f.mu.Unlock()
	if known && time.Since(said.at) < time.Minute {
		return !said.off
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	off := false
	if resp, err := f.askRelay(ctx, addr, "/files"); err == nil {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 16))
		resp.Body.Close()
		off = err == nil && resp.StatusCode == http.StatusOK && strings.TrimSpace(string(raw)) == "off"
	}
	f.mu.Lock()
	f.relaySays[addr] = relaySaid{off, time.Now()}
	f.mu.Unlock()
	return !off
}

// relayOf is the relay a call came by, the one its file will go by.
func (a *App) relayOf(ctx context.Context) string {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	if t := a.relay.trial; t.live() && servedBase(ctx) == "https://"+t.host {
		return t.addr
	}
	return a.relay.addr
}

func (f *fileStore) getFromRelay(ctx context.Context, addr, page string) (*http.Response, error) {
	if addr == "" {
		return nil, errors.New("no relay yet")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+addr+page, nil)
	if err != nil {
		return nil, err
	}
	return f.app.hubClient.Do(req) // it follows no redirect
}

// ---- the life of a transfer -----------------------------------------------

// needs is the storage t was promised and has not taken yet. A file on its way
// in is there twice while it is saved.
func (t *transfer) needs() int64 {
	switch {
	case t.over, t.state == fileReady:
		return 0
	case t.out && t.size == 0:
		return t.max
	case t.out:
		return 0
	}
	return 2*t.size - t.done
}

// checkRoom fails once something else has used up the storage that was free
// when the file was promised its place.
func (f *fileStore) checkRoom() error {
	if f.free() < fileSpare/2 {
		return unix.ENOSPC
	}
	return nil
}

// fileCheckEvery is how many bytes come in between two looks at the storage.
const fileCheckEvery = 8 << 20

// add opens the transfers, all or none. It returns the refusal.
func (f *fileStore) add(ts []*transfer) *phoneError {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.app.lease.updateWait() > 0 || f.app.now().Before(f.filesHeld) {
		return &phoneError{outcomeNotSent, "updating", "An update of SecondPhone goes first, so no new file starts now. Try again after retry_after_ms."}
	}
	open := 0
	for _, t := range f.byID {
		if !t.over {
			open++
		}
	}
	if open+len(ts) > fileMaxOpen {
		return &phoneError{outcomeNotSent, "too_many_transfers", "Too many files are open at once."}
	}
	left := f.free() - fileSpare
	for _, t := range f.byID {
		left -= t.needs()
	}
	for _, t := range ts {
		if t.out {
			t.max = min(fileMaxSize, left)
		}
		if left -= t.needs(); left < 0 || t.out && t.max <= 0 {
			return &phoneError{outcomeNotSent, "storage_full", "The phone has too little free storage for this."}
		}
	}
	f.forgetLocked()
	now := f.app.now()
	for _, t := range ts {
		t.id = "f" + hex.EncodeToString(randomBytes(8))
		t.secret = randomB64(32)
		t.key = fileKey(t.secret)
		t.deadline, t.lifeEnd = now.Add(f.limits.start), now.Add(f.limits.life)
		f.byID[t.id], f.bySecret[t.key] = t, t
	}
	if !f.sweeping {
		f.sweeping = true
		go f.sweep()
	}
	return nil
}

// sweep ends what ran out of time and forgets what is long over. It runs only
// while there is something to look after.
func (f *fileStore) sweep() {
	for {
		time.Sleep(2 * time.Second)
		f.endTurns()
		f.mu.Lock()
		now := f.app.now()
		for id, t := range f.byID {
			if t.over && now.After(t.lifeEnd) {
				delete(f.byID, id)
			}
			f.expireLocked(t)
		}
		f.closeDoorLocked()
		if len(f.byID) == 0 {
			f.sweeping = false
			f.mu.Unlock()
			return
		}
		f.mu.Unlock()
	}
}

// expireLocked ends t once its time is over. It is asked wherever t is about to
// be used, so an address does not live on until the next sweep.
func (f *fileStore) expireLocked(t *transfer) {
	now := f.app.now()
	if !t.over && (now.After(t.lifeEnd) || t.conn == nil && now.After(t.deadline)) {
		f.endLocked(t, fileFailed, "transfer_expired", "The address ran out of time.")
	}
}

// forgetLocked keeps only the latest of the transfers that are over.
func (f *fileStore) forgetLocked() {
	var over []*transfer
	for _, t := range f.byID {
		if t.over {
			over = append(over, t)
		}
	}
	slices.SortFunc(over, func(a, b *transfer) int { return a.lifeEnd.Compare(b.lifeEnd) })
	for _, t := range over[:max(0, len(over)-fileMaxKept)] {
		delete(f.byID, t.id)
	}
}

// endTurns closes the file windows of AIs that no longer have the screen: they
// gave it up, ran out of time or lost it. A file that was chosen before goes on.
func (f *fileStore) endTurns() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.byID {
		if t.over || t.turn == 0 || f.app.lease.turnOf(t.owner) == t.turn {
			continue
		}
		t.turn = 0
		go f.closeWindow(t)
	}
}

func (f *fileStore) closeWindow(t *transfer) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, pe := f.app.askFiles(ctx, "file_drop", map[string]any{"file": t.id, "picking": true}, t.caller); pe != nil && t.out {
		f.end(t, fileFailed, "pick_cancelled", "The file window was closed.")
		return
	}
	f.app.lookAtPick(ctx, t)
}

// endLocked is the only end of a transfer: its address stops, its connection
// is cut and what is left of the file goes.
func (f *fileStore) endLocked(t *transfer, state, code, msg string) {
	if t.over {
		return
	}
	picking := t.state == filePicking || t.state == fileArrived
	t.over, t.state, t.code, t.msg = true, state, code, msg
	t.secret = ""
	delete(f.bySecret, t.key)
	if t.conn != nil && !t.conn.own {
		t.conn.cut()
	}
	_ = os.Remove(f.path(t))
	if t.done > 0 { // not from here: the log is a file, and f.mu is held
		how := fileStopped
		if state == fileSaved || state == fileTaken {
			how = fileDone
		}
		go f.note(t, how, t.done)
	}
	if picking {
		id, caller := t.id, t.caller
		go func() { // the app closes its window; under Pause it does so by itself
			_, _ = f.app.callPhoneRPCWithMeta(context.Background(), "file_drop", map[string]any{"file": id}, caller, 0)
		}()
	}
	f.closeDoorLocked()
}

// closeDoorLocked closes the door on the Wi-Fi when no transfer needs it.
func (f *fileStore) closeDoorLocked() {
	for _, t := range f.byID {
		if !t.over {
			return
		}
	}
	if f.door != nil {
		go f.door.close()
		f.door = nil
	}
}

func (f *fileStore) own(c *fileConn) {
	f.mu.Lock()
	c.own = true
	f.mu.Unlock()
}

func (f *fileStore) end(t *transfer, state, code, msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endLocked(t, state, code, msg)
}

// endRun ends the transfers of one client (runID), or all for "". It takes no
// other lock: Revoke may hold App.mu.
func (f *fileStore) endRun(run, code, msg string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.byID {
		if run == "" || t.run == run {
			f.endLocked(t, fileFailed, code, msg)
		}
	}
}

// find is the caller's own transfer.
func (f *fileStore) find(id string, caller rpcCaller) *transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.byID[id]; t != nil && t.owner == caller.ClientID && t.run == caller.runID() {
		f.expireLocked(t)
		return t
	}
	return nil
}

const (
	// After this long files stop keeping an update waiting: no new ones start
	// for fileHoldFor, in which the open ones end by themselves.
	fileHoldAfter = 24 * time.Hour
	fileHoldFor   = 75 * time.Minute
)

// forUpdate begins an update under the lock that every file starts under, or
// says that one is on its way: the restart would lose it.
func (f *fileStore) forUpdate(begin func() string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.moving > 0 {
		now := f.app.now()
		if f.updateAsked.IsZero() {
			f.updateAsked = now
		} else if now.Sub(f.updateAsked) > fileHoldAfter && !now.Before(f.filesHeld) {
			f.filesHeld = now.Add(fileHoldFor)
		}
		return "file"
	}
	reason := begin()
	if reason == "" {
		f.updateAsked, f.filesHeld = time.Time{}, time.Time{}
	}
	return reason
}

// relayConn counts the connections through the relay. When there are many, the
// files on their way stop where they are, so that the relay has room for the
// connections that work the phone; the command from status goes on later.
func (f *fileStore) relayConn(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conns += n
	if f.conns < fileYieldAt {
		return
	}
	for _, t := range f.byID {
		switch {
		case t.conn == nil || !t.conn.relay:
		case !t.conn.own:
			t.conn.cut()
			go t.conn.drop()
		case t.state == fileSaving:
			// All of it is here and is saved without the connection. Only the
			// command does not hear of it; status does.
			go t.conn.drop()
		}
	}
}

// ---- the address ----------------------------------------------------------

const filePrefix = "/file/"

// serve answers /file/<secret>. It reports false, having written nothing, for
// whatever must look like a page that does not exist.
func (f *fileStore) serve(w http.ResponseWriter, r *http.Request, relay bool) bool {
	if r.ContentLength != 0 {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(fileRefusedFor)) // moved gives more
	}
	secret := strings.TrimPrefix(r.URL.Path, filePrefix)
	f.mu.Lock()
	t := f.bySecret[fileKey(secret)]
	if t != nil {
		f.expireLocked(t)
	}
	if t != nil && (t.over || t.out && (r.Method != http.MethodGet || t.state == filePicking) || !t.out && r.Method != http.MethodPut) {
		t = nil
	}
	f.mu.Unlock()
	if t == nil {
		f.slowDown(r.Context())
		return false
	}
	h := w.Header()
	h.Set("Connection", "close")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if t.out {
		return f.give(w, r, t, relay)
	}
	return f.take(w, r, t, relay)
}

// writeNotFound answers for a page that does not exist. It repeats the path,
// but not what follows /file/: that may be a secret.
func writeNotFound(w http.ResponseWriter, path string) {
	if strings.HasPrefix(path, filePrefix) {
		path = filePrefix
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "path": path})
}

// slowDown holds back the answer to wrong addresses that keep coming. Only a
// few wait at a time, so that they never fill the phone's connections.
func (f *fileStore) slowDown(ctx context.Context) {
	f.mu.Lock()
	now := time.Now()
	if now.Sub(f.triesFrom) > time.Minute {
		f.tries, f.triesFrom = 0, now
	}
	f.tries++
	late := min(f.tries-fileFreeTries, 6)
	if late <= 0 || f.slow >= fileMaxSlow || f.conns >= fileYieldAt {
		f.mu.Unlock()
		return
	}
	f.slow++
	f.mu.Unlock()
	select {
	case <-time.After(time.Duration(late) * fileSlowStep):
	case <-ctx.Done():
	}
	f.mu.Lock()
	f.slow--
	f.mu.Unlock()
}

type fileRefusal struct {
	status int
	code   string
	more   map[string]any
}

func (r *fileRefusal) write(w http.ResponseWriter) {
	if r.status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "10")
	}
	out := map[string]any{"error": r.code}
	for k, v := range r.more {
		out[k] = v
	}
	fileJSON(w, r.status, out)
}

// fileJSON is writeJSON without the CORS headers: no web page reads this.
func fileJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// begin makes this connection the one that moves t. A newer one takes over
// from one that hangs: after a cut the phone may not know yet that it is dead.
func (f *fileStore) begin(ctx context.Context, w http.ResponseWriter, t *transfer, relay bool, left int64) (*fileConn, *fileRefusal) {
	rc := http.NewResponseController(w)
	c := &fileConn{relay: relay, left: left, gone: make(chan struct{}), drop: func() { dropConn(ctx) }}
	c.cut = func() {
		c.cutBy = true
		past := time.Unix(1, 0)
		_ = rc.SetReadDeadline(past)
		_ = rc.SetWriteDeadline(past)
	}
	for {
		f.mu.Lock()
		if t.over {
			f.mu.Unlock()
			return nil, nil
		}
		if t.state == fileSaving || t.state == fileArrived {
			f.mu.Unlock()
			return nil, &fileRefusal{status: http.StatusConflict, code: "already_here"}
		}
		if old := t.conn; old != nil {
			old.cut()
			f.mu.Unlock()
			select {
			case <-old.gone:
				continue
			case <-ctx.Done():
				return nil, nil
			}
		}
		if relay && f.conns >= fileYieldAt {
			f.mu.Unlock()
			return nil, &fileRefusal{status: http.StatusServiceUnavailable, code: "relay_busy"}
		}
		if relay && t.wifiOnly != "" {
			f.mu.Unlock()
			return nil, &fileRefusal{status: http.StatusServiceUnavailable, code: t.wifiOnly}
		}
		if relay {
			coming := left
			for _, o := range f.byID {
				if o.conn != nil && o.conn.relay {
					coming += o.conn.left
				}
			}
			if f.usedLocked()+coming > fileMaxDay {
				f.mu.Unlock()
				return nil, &fileRefusal{status: http.StatusServiceUnavailable, code: "transfer_day_full"}
			}
		}
		if f.app.lease.updateWait() > 0 {
			f.mu.Unlock()
			return nil, &fileRefusal{status: http.StatusServiceUnavailable, code: "updating"}
		}
		if f.moving >= fileMaxMoving {
			f.mu.Unlock()
			return nil, &fileRefusal{status: http.StatusServiceUnavailable, code: "too_many_transfers"}
		}
		f.moving++
		t.conn, t.state = c, fileMoving
		f.mu.Unlock()
		f.dayAhead(c)
		go f.keepAwake(c, t.caller)
		return c, nil
	}
}

// finish takes the connection off t; a transfer that is not over waits for
// the next one.
func (f *fileStore) finish(t *transfer, c *fileConn) {
	f.mu.Lock()
	t.conn = nil
	f.moving--
	t.deadline = f.app.now().Add(f.limits.start)
	if t.state == fileMoving {
		switch {
		case t.out:
			t.state = fileReady
		case t.done > 0:
			t.state = fileInterrupted
		default:
			t.state = fileWaiting
		}
	}
	close(c.gone)
	f.mu.Unlock()
	if c.relay {
		f.saveDay()
	}
}

// keepAwake asks the app to keep the processor on while c moves bytes with
// the screen off. Each request lasts longer than the pause between two.
func (f *fileStore) keepAwake(c *fileConn, caller rpcCaller) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = f.app.callPhoneRPCWithMeta(ctx, "file_awake", nil, caller, 0)
		cancel()
		select {
		case <-c.gone:
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// moved notes n more bytes and gives the connection time for the next ones.
// It reports false once the connection was cut.
func (f *fileStore) moved(t *transfer, c *fileConn, set func(time.Time) error, at, n int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.relay && n > 0 {
		f.spendLocked(n)
	}
	c.left -= n
	if c.cutBy {
		return false
	}
	t.done = at
	_ = set(time.Now().Add(f.limits.idle))
	return true
}

// take receives a file, or the rest of one, and has the app save it.
func (f *fileStore) take(w http.ResponseWriter, r *http.Request, t *transfer, relay bool) bool {
	from := int64(0)
	if raw := r.Header.Get("Content-Range"); raw != "" {
		var ok bool
		if from, ok = contentRangeStart(raw, t.size); !ok {
			(&fileRefusal{status: http.StatusBadRequest, code: "bad_range"}).write(w)
			return true
		}
	}
	if r.ContentLength != t.size-from {
		(&fileRefusal{status: http.StatusBadRequest, code: "wrong_size"}).write(w)
		return true
	}
	c, no := f.begin(r.Context(), w, t, relay, t.size-from)
	if no != nil {
		no.write(w)
		return true
	}
	if c == nil {
		return false
	}
	defer f.finish(t, c)
	if done := f.doneOf(t); from > done {
		(&fileRefusal{status: http.StatusConflict, code: "bad_range", more: map[string]any{"received": done}}).write(w)
		return true
	}
	err := f.receive(w, r, t, c, from)
	f.mu.Lock()
	if t.over {
		f.mu.Unlock()
		return false
	}
	c.own = true
	if err != nil {
		if errors.Is(err, unix.ENOSPC) {
			f.endLocked(t, fileFailed, "storage_full", "The phone ran out of storage.")
		}
		f.mu.Unlock()
		(&fileRefusal{status: http.StatusRequestTimeout, code: "interrupted"}).write(w)
		return true
	}
	t.state = fileSaving
	f.mu.Unlock()
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})

	if sum, err := hashFile(f.path(t)); err != nil || sum != t.sha {
		f.end(t, fileFailed, "sha256_mismatch", "The bytes that arrived are not the file that was announced. Nothing was saved.")
		(&fileRefusal{status: http.StatusUnprocessableEntity, code: "sha256_mismatch"}).write(w)
		return true
	}
	if t.sdk > 0 && t.sdk < 29 {
		f.mu.Lock()
		if t.over {
			f.mu.Unlock()
			return false
		}
		t.state = fileArrived
		f.mu.Unlock()
		fileJSON(w, http.StatusOK, map[string]any{"state": fileArrived, "name": t.name, "next": fileSaveNext})
		return true
	}
	if pe := f.save(t); pe != nil {
		f.end(t, fileFailed, pe.Code, pe.Msg)
		(&fileRefusal{status: http.StatusInternalServerError, code: pe.Code}).write(w)
		return true
	}
	fileJSON(w, http.StatusOK, map[string]any{"state": fileSaved, "name": t.name, "folder": t.folder})
	return true
}

func (f *fileStore) doneOf(t *transfer) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return t.done
}

func (f *fileStore) receive(w http.ResponseWriter, r *http.Request, t *transfer, c *fileConn, from int64) error {
	file, err := os.OpenFile(f.path(t), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Truncate(from); err != nil {
		return err
	}
	if _, err := file.Seek(from, io.SeekStart); err != nil {
		return err
	}
	// Pause may have come after begin: endLocked has removed the file by then,
	// or does so later.
	set := http.NewResponseController(w).SetReadDeadline
	if !f.moved(t, c, set, from, 0) {
		_ = os.Remove(file.Name())
		return net.ErrClosed
	}
	buf := make([]byte, 256<<10)
	looked := from
	for at := from; at < t.size; {
		f.dayAhead(c)
		n, err := r.Body.Read(buf)
		if n > 0 {
			if at-looked >= fileCheckEvery {
				looked = at
				if err := f.checkRoom(); err != nil {
					return err
				}
			}
			if _, werr := file.Write(buf[:n]); werr != nil {
				return werr
			}
			at += int64(n)
			if !f.moved(t, c, set, at, int64(n)) {
				return net.ErrClosed
			}
		}
		if err != nil && at < t.size {
			return err
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	return f.checkRoom() // the gallery's copy comes next
}

// contentRangeStart reads "bytes 4-9/10", what curl -C sends: the rest of the
// file, up to its end.
func contentRangeStart(raw string, size int64) (int64, bool) {
	span, total, ok := strings.Cut(strings.TrimPrefix(raw, "bytes "), "/")
	first, last, ok2 := strings.Cut(span, "-")
	a, err := strconv.ParseInt(first, 10, 64)
	b, err2 := strconv.ParseInt(last, 10, 64)
	return a, ok && ok2 && err == nil && err2 == nil && total == strconv.FormatInt(size, 10) && a >= 0 && a <= b && b == size-1
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, file, make([]byte, 256<<10)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// save has the app put the file where the gallery and Files show it. A large
// one is copied for longer than one call lasts, so the app is asked again
// until it says how it went.
func (f *fileStore) save(t *transfer) *phoneError {
	kind, mime := fileKind(f.path(t), t.name)
	ctx, untrack := f.app.trackRun(context.Background(), t.run)
	defer untrack()
	params := map[string]any{"file": t.id, "name": t.name, "kind": kind, "mime": mime}
	for end := time.Now().Add(5 * time.Minute); time.Now().Before(end); {
		out, pe := f.app.askFiles(ctx, "file_save", params, t.caller)
		if pe != nil {
			return pe
		}
		if out["saved"] == true {
			f.mu.Lock()
			t.name, t.folder = optString(out, "name"), optString(out, "folder")
			f.endLocked(t, fileSaved, "", "")
			f.mu.Unlock()
			return nil
		}
		f.mu.Lock()
		over := t.over
		f.mu.Unlock()
		if over {
			return &phoneError{outcomeNotSent, "transfer_ended", "The transfer was ended."}
		}
	}
	return &phoneError{outcomeUnknown, "save_failed", "The phone did not finish saving the file."}
}

// note puts t in Recent activity: that it began to leave the phone, and how it
// ended, with the bytes that really moved.
func (f *fileStore) note(t *transfer, detail string, bytes int64) {
	kind := activityFileIn
	if t.out {
		kind = activityFileOut
	}
	f.app.activity.add(activityEntry{Kind: kind, Detail: detail, ClientID: t.caller.ClientID, ClientName: t.caller.ClientName, Bytes: bytes})
}

// askFiles calls the app; what it refuses comes back as the error.
func (a *App) askFiles(ctx context.Context, action string, params map[string]any, caller rpcCaller) (map[string]any, *phoneError) {
	raw, err := a.callPhoneRPCWithMeta(ctx, action, params, caller, 0)
	if err != nil {
		var pe *phoneError
		if !errors.As(err, &pe) {
			pe = &phoneError{outcomeUnknown, "bridge_error", err.Error()}
		}
		return nil, pe
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return nil, &phoneError{outcomeUnknown, "bridge_bad_response", "phone bridge sent an unreadable answer"}
	}
	if code := optString(out, "error_code"); code != "" && out["state"] == nil {
		return nil, &phoneError{outcomeNotSent, code, optString(out, "error")}
	}
	return out, nil
}

// give sends a file, or the part of one that is asked for. The first byte
// waits for the owner's notice, and the last one ends the address.
func (f *fileStore) give(w http.ResponseWriter, r *http.Request, t *transfer, relay bool) bool {
	from, to, ok := int64(0), t.size-1, true
	partial := r.Header.Get("Range")
	if partial != "" {
		if from, to, ok = rangeOf(partial, t.size); !ok {
			w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(t.size, 10))
			(&fileRefusal{status: http.StatusRequestedRangeNotSatisfiable, code: "bad_range"}).write(w)
			return true
		}
	}
	c, no := f.begin(r.Context(), w, t, relay, to-from+1)
	if no != nil {
		no.write(w)
		return true
	}
	if c == nil {
		return false
	}
	defer f.finish(t, c)
	file, err := os.Open(f.path(t))
	if err != nil {
		f.own(c)
		f.end(t, fileFailed, "transfer_ended", "The file is no longer there.")
		return false
	}
	defer file.Close()
	if _, err := file.Seek(from, io.SeekStart); err != nil {
		return false
	}
	if !t.noticed { // only the one connection of t reads or writes this
		out, pe := f.app.askFiles(r.Context(), "file_notice", map[string]any{"name": t.name, "by": t.caller.displayName()}, t.caller)
		if pe != nil || out["ok"] != true {
			(&fileRefusal{status: http.StatusServiceUnavailable, code: "no_notice"}).write(w)
			return true
		}
		t.noticed = true
		f.note(t, fileStarted, t.size)
	}
	set := http.NewResponseController(w).SetWriteDeadline
	if !f.moved(t, c, set, from, 0) {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(t.name))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.FormatInt(to-from+1, 10))
	status := http.StatusOK
	if partial != "" {
		h.Set("Content-Range", "bytes "+strconv.FormatInt(from, 10)+"-"+strconv.FormatInt(to, 10)+"/"+strconv.FormatInt(t.size, 10))
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	buf := make([]byte, 256<<10)
	for at := from; at <= to; {
		f.dayAhead(c)
		n, err := file.Read(buf[:min(int64(len(buf)), to-at+1)])
		if n == 0 || err != nil && err != io.EOF {
			return true
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return true
		}
		at += int64(n)
		if !f.moved(t, c, set, at, int64(n)) {
			return true
		}
	}
	if http.NewResponseController(w).Flush() == nil && to == t.size-1 {
		f.own(c)
		f.end(t, fileTaken, "", "")
	}
	return true
}

// rangeOf reads one range, "bytes=4-" or "bytes=4-9".
func rangeOf(raw string, size int64) (from, to int64, ok bool) {
	first, last, dash := strings.Cut(strings.TrimPrefix(raw, "bytes="), "-")
	from, err := strconv.ParseInt(first, 10, 64)
	if !dash || err != nil || from < 0 || from >= size {
		return 0, 0, false
	}
	to = size - 1
	if last != "" {
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < from {
			return 0, 0, false
		}
		to = min(to, n)
	}
	return from, to, true
}

// ---- the door on the Wi-Fi -------------------------------------------------

// wifiDoor lets a computer on the same Wi-Fi bring or take a file without the
// relay. It is open only while there is a transfer, answers only to the
// phone's own name with the phone's own certificate, and knows only /file/.
type wifiDoor struct {
	ip, port string
	srv      *http.Server
}

func (d *wifiDoor) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if d.srv.Shutdown(ctx) != nil {
		_ = d.srv.Close()
	}
}

// setTLS gives the door the phone's name and certificate, once it has them.
func (f *fileStore) setTLS(host string, cfg *tls.Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.host, f.tls = host, cfg
}

// networkChanged closes the door: it stood on the address of the old network.
// The next command looks for a new one.
func (f *fileStore) networkChanged() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.door != nil {
		go f.door.close()
		f.door = nil
	}
}

// openDoor returns the port of the door at ip, or "" when there is none: then
// files go through the relay only.
func (f *fileStore) openDoor(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !(addr.IsPrivate() || addr.IsLoopback()) {
		return "" // a public address would open the door to the internet
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tls == nil {
		return ""
	}
	if f.door != nil {
		if f.door.ip == ip {
			return f.door.port
		}
		go f.door.close()
		f.door = nil
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		log.Print("[Files] no door on the Wi-Fi; files go through the relay")
		return ""
	}
	host, cfg := f.host, f.tls.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	inner := cfg.Clone()
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if !strings.EqualFold(hello.ServerName, host) {
			return nil, errors.New("not this phone's name")
		}
		return inner, nil
	}
	srv := newPublicServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, filePrefix) || !f.serve(w, r, false) {
			writeNotFound(w, r.URL.Path)
		}
	}))
	srv.ErrorLog = log.New(io.Discard, "", 0)
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	f.door = &wifiDoor{ip: ip, port: port, srv: srv}
	go func() { _ = srv.Serve(limitListener(tls.NewListener(ln, cfg), wifiDoorConns)) }()
	return port
}
