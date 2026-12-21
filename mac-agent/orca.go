package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func (s *Server) enableOruna(send, read museChat) {
	s.muse.orunaSend, s.muse.orunaRead = send, read
	s.tools[0].Description = "Send once to muse or 오루나 (Orca bot, can perform coding tasks on the owner's Mac). For muse: " + threadHint + " 오루나 ignores thread and task_id. If Orca is closed the Mac keeps the message and delivers it once Orca is back. Check with read_reply. " + offlineHint
	s.tools[0].Args[0].Description = "muse or 오루나"
	s.tools[1].Description = "Check a delivery by ID or latest delivery to a bot. Use read_reply(to=\"오루나\") for Orca. Default is Muse. If pending, poll again in a few seconds. Include media links verbatim. Never repeat send. " + offlineHint
	s.tools[1].Args[1].Description = "muse (default) or 오루나"
}

type orcaMessage struct {
	ID       string `json:"id"`
	From     string `json:"from_handle"`
	To       string `json:"to_handle"`
	Thread   string `json:"thread_id"`
	Body     string `json:"body"`
	Sequence int64  `json:"sequence"`
}

// A delivery is "sender/bot session/message". The sender is the agent's own
// Run mailbox (or, for older deliveries, the terminal pane that used to relay them).
// A message still waiting in the outbox is "queued:<id>" until Orca takes it.
var (
	orcaRef     = regexp.MustCompile("^((term_[0-9a-f-]{36}|run:run_[0-9a-f]{12})/orca_session_id:[0-9a-f-]{36}/msg_[0-9a-f]{12,64}|queued:q_[0-9a-f]{24})$")
	mailboxID   = regexp.MustCompile("^run_[0-9a-f]{12}$")
	terminalRef = regexp.MustCompile("^term_[0-9a-f-]{36}$")
)

func (m orcaMessage) reference() string {
	ref := m.From + "/" + m.To + "/" + m.ID
	if orcaRef.MatchString(ref) && !strings.HasPrefix(ref, "queued:") {
		return ref
	}
	return ""
}

// The CLI can return updates to an earlier answer. Match the exact pair of
// sender and recipient handles as well as the question, then take the latest.
func orcaAnswer(ref string, messages []orcaMessage) museReply {
	var latest orcaMessage
	for _, mail := range messages {
		if mail.To+"/"+mail.From+"/"+mail.Thread == ref && mail.Sequence > latest.Sequence && strings.TrimSpace(mail.Body) != "" {
			latest = mail
		}
	}
	return museReply{URL: ref, Pending: latest.Body == "", Text: latest.Body}
}

const orunaSubject = "오루나에게 전달한 요청입니다. 이 메일에 결과를 답해 주세요."

// orcaBridge hands messages to the Orca bot from the LaunchAgent itself. Orca
// accepts mail from a durable Run mailbox without a live terminal, and keeps
// replies there after any pane is gone. Only creating that mailbox needs a
// terminal, once. Messages wait in a private outbox until Orca takes them;
// each carries its own request ID, so a retry replays instead of resending.
type orcaBridge struct {
	cli, state, workspace string
	minWait, maxWait      time.Duration
	wake                  chan struct{}

	mu          sync.Mutex
	outbox      []outboxEntry
	mailbox     string
	lastMailbox time.Time
	status      orunaStatus
}

type outboxEntry struct {
	ID       string    `json:"id"`
	Request  string    `json:"request"`
	Text     string    `json:"text,omitempty"` // dropped once delivered
	Created  time.Time `json:"created"`
	Ref      string    `json:"ref,omitempty"`
	Sent     time.Time `json:"sent,omitzero"`
	Attempts int       `json:"attempts,omitempty"`
}

type orunaStatus struct {
	Connected     bool      `json:"connected"`
	Mailbox       bool      `json:"mailbox"`
	CheckedAt     time.Time `json:"checked_at"`
	LastDelivered time.Time `json:"last_delivered,omitzero"`
	Queued        int       `json:"queued"`
	Error         string    `json:"error,omitempty"`
}

const (
	outboxKeep     = 2 * time.Hour
	outboxMax      = 50
	healthInterval = time.Minute
)

func newOrcaBridge(cli, state, workspace string) *orcaBridge {
	return &orcaBridge{cli: cli, state: state, workspace: workspace, minWait: 2 * time.Second, maxWait: time.Minute, wake: make(chan struct{}, 1)}
}

func (b *orcaBridge) path(name string) string { return filepath.Join(b.state, name) }

type mailResult struct {
	OK     bool `json:"ok"`
	Result struct {
		Message  orcaMessage   `json:"message"`
		Messages []orcaMessage `json:"messages"`
		RunID    string        `json:"runId"`
		Runtime  struct {
			Reachable bool `json:"reachable"`
		} `json:"runtime"`
		Terminal struct {
			Handle string `json:"handle"`
		} `json:"terminal"`
	} `json:"result"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (b *orcaBridge) command(ctx context.Context, input string, args ...string) (mailResult, error) {
	var res mailResult
	cmd := exec.CommandContext(ctx, b.cli, args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	out := cappedBuffer{limit: 8 << 20}
	cmd.Stdout = &out
	runErr := cmd.Run()
	if json.Unmarshal(out.buf, &res) != nil || runErr != nil || !res.OK {
		if res.Error.Code != "" {
			return res, errors.New("Orca: " + res.Error.Code)
		}
		return res, errors.New("Orca unavailable")
	}
	return res, nil
}

func (b *orcaBridge) load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if raw, err := os.ReadFile(b.path("oruna-mailbox")); err == nil && mailboxID.MatchString(strings.TrimSpace(string(raw))) {
		b.mailbox = strings.TrimSpace(string(raw))
	}
	raw, err := os.ReadFile(b.path("oruna-outbox.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &b.outbox)
}

// Called with b.mu held.
func (b *orcaBridge) saveLocked(now time.Time) error {
	kept := b.outbox[:0]
	for _, e := range b.outbox {
		if e.Ref == "" || now.Sub(e.Sent) < outboxKeep {
			kept = append(kept, e)
		}
	}
	b.outbox = kept
	raw, err := json.Marshal(b.outbox)
	if err != nil {
		return err
	}
	return writePrivate(b.path("oruna-outbox.json"), raw)
}

// Called with b.mu held.
func (b *orcaBridge) writeStatusLocked(now time.Time) {
	b.status.CheckedAt, b.status.Mailbox, b.status.Queued = now, b.mailbox != "", 0
	for _, e := range b.outbox {
		if e.Ref == "" {
			b.status.Queued++
		}
	}
	raw, _ := json.Marshal(b.status)
	if err := writePrivate(b.path("oruna-status.json"), raw); err != nil {
		logf("oruna status unavailable: %v", err)
	}
}

func (b *orcaBridge) kick() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// send only queues the message: the delivery reads as pending until the
// queue hands it to Orca, which can be later if Orca is closed.
func (b *orcaBridge) send(_ context.Context, text string) (museReply, error) {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > maxArgLength+80 {
		return museReply{}, errors.New("invalid Orca message")
	}
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return museReply{}, err
	}
	e := outboxEntry{ID: "q_" + hex.EncodeToString(id), Request: newRequest(), Text: text, Created: time.Now()}
	b.mu.Lock()
	pending := 0
	for _, o := range b.outbox {
		if o.Ref == "" {
			pending++
		}
	}
	if pending >= outboxMax {
		b.mu.Unlock()
		return museReply{}, errors.New("Orca queue full")
	}
	b.outbox = append(b.outbox, e)
	err := b.saveLocked(time.Now())
	if err != nil {
		b.outbox = b.outbox[:len(b.outbox)-1]
	} else {
		b.writeStatusLocked(time.Now())
	}
	b.mu.Unlock()
	if err != nil {
		return museReply{}, err
	}
	logf("oruna queued %s", e.ID)
	b.kick()
	return museReply{URL: "queued:" + e.ID, Pending: true}, nil
}

// newRequest returns a random UUID for --retry-request.
func newRequest() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	r := hex.EncodeToString(b)
	return r[:8] + "-" + r[8:12] + "-4" + r[13:16] + "-a" + r[17:20] + "-" + r[20:]
}

// refOf turns a queued delivery into Orca's reference once it is sent.
func (b *orcaBridge) refOf(ref string) string {
	id, queued := strings.CutPrefix(ref, "queued:")
	if !queued {
		return ref
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.outbox {
		if e.ID == id {
			return e.Ref
		}
	}
	return ""
}

func (b *orcaBridge) read(ctx context.Context, ref string) (museReply, error) {
	if !orcaRef.MatchString(ref) {
		return museReply{}, errors.New("invalid Orca delivery")
	}
	actual := b.refOf(ref)
	if actual == "" {
		return museReply{URL: ref, Pending: true}, nil
	}
	sender, _, _ := strings.Cut(actual, "/")
	res, err := b.command(ctx, "", "orchestration", "inbox", "--terminal", sender, "--limit", "200", "--full", "--json")
	if err != nil {
		return museReply{}, err
	}
	reply := orcaAnswer(actual, res.Result.Messages)
	reply.URL = ref
	return reply, nil
}

// run delivers the outbox for as long as the agent lives. It waits for the
// Orca runtime with backoff and logs only changes of state.
func (b *orcaBridge) run(ctx context.Context) {
	wait := b.minWait
	for {
		delay := healthInterval
		if err := b.step(ctx); err != nil {
			delay, wait = wait, min(wait*2, b.maxWait)
		} else {
			wait = b.minWait
			if b.hasQueued() {
				delay = 0
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		case <-time.After(delay):
		}
	}
}

func (b *orcaBridge) hasQueued() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.outbox {
		if e.Ref == "" {
			return true
		}
	}
	return false
}

func (b *orcaBridge) setConnected(ok bool, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ok != b.status.Connected || (!ok && reason != b.status.Error) {
		if ok {
			logf("oruna Orca connected")
		} else {
			logf("oruna Orca disconnected: %s", reason)
		}
	}
	b.status.Connected = ok
	b.status.Error = reason
	if ok {
		b.status.Error = ""
	}
	b.writeStatusLocked(time.Now())
}

// step checks the runtime, makes sure the mailbox exists, and sends the
// oldest queued message. An error means: wait longer before the next step.
func (b *orcaBridge) step(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := b.command(cctx, "", "status", "--json")
	if err != nil || !res.Result.Runtime.Reachable {
		b.setConnected(false, "runtime not running")
		return errors.New("runtime")
	}
	b.mu.Lock()
	mailbox := b.mailbox
	b.mu.Unlock()
	if mailbox != "" {
		if _, err := b.command(cctx, "", "orchestration", "run-show", "--id", mailbox, "--json"); err != nil && err.Error() == "Orca: run_not_found" {
			b.dropMailbox(mailbox)
			mailbox = ""
		}
	}
	if mailbox == "" {
		if err := b.createMailbox(cctx); err != nil {
			b.setConnected(false, "mailbox: "+err.Error())
			return err
		}
	}
	b.setConnected(true, "")
	b.mu.Lock()
	var next *outboxEntry
	for i := range b.outbox {
		if b.outbox[i].Ref == "" {
			next = &b.outbox[i]
			break
		}
	}
	if next == nil {
		b.mu.Unlock()
		return nil
	}
	e := *next
	next.Attempts++
	b.saveLocked(time.Now())
	mailbox = b.mailbox
	b.mu.Unlock()
	res, err = b.command(cctx, e.Text, "orchestration", "send", "--from", "run:"+mailbox, "--to", "bot:오루나", "--type", "handoff", "--subject", orunaSubject, "--retry-request", e.Request, "--body-file", "-", "--json", "--full")
	ref := res.Result.Message.reference()
	if err != nil || res.Result.Message.From != "run:"+mailbox || ref == "" {
		if err == nil {
			err = errors.New("could not verify delivery")
		}
		logf("oruna send %s attempt=%d failed: %v", e.ID, e.Attempts+1, err)
		return err
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.outbox {
		if b.outbox[i].ID == e.ID {
			b.outbox[i].Ref, b.outbox[i].Sent, b.outbox[i].Text = ref, now, ""
		}
	}
	b.status.LastDelivered = now
	if err := b.saveLocked(now); err != nil {
		logf("oruna outbox unsaved: %v", err)
	}
	b.writeStatusLocked(now)
	logf("oruna delivered %s attempt=%d", e.ID, e.Attempts+1)
	return nil
}

// dropMailbox forgets a Run that Orca no longer has. Orca accepts mail from
// a missing Run and lists its mailbox as empty, so only run-show tells. The
// queue stays. Messages already tried from the old mailbox get a new request
// ID, so Orca cannot replay a send whose replies would land nowhere.
func (b *orcaBridge) dropMailbox(lost string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mailbox != lost {
		return
	}
	if err := os.Remove(b.path("oruna-mailbox")); err != nil && !errors.Is(err, os.ErrNotExist) {
		logf("oruna mailbox not removed: %v", err)
	}
	b.mailbox, b.lastMailbox = "", time.Time{}
	queued, renewed := 0, 0
	for i := range b.outbox {
		if b.outbox[i].Ref == "" {
			queued++
		}
		if b.outbox[i].Ref == "" && b.outbox[i].Attempts > 0 {
			b.outbox[i].Request, b.outbox[i].Attempts = newRequest(), 0
			renewed++
		}
	}
	if err := b.saveLocked(time.Now()); err != nil {
		logf("oruna outbox unsaved: %v", err)
	}
	logf("oruna mailbox lost (Orca: run not found); making a new one, %d queued kept, %d retried with a new request", queued, renewed)
}

// createMailbox opens a short-lived Orca terminal that runs this program
// with -orca-mailbox, waits for the Run ID it saves, then closes the pane.
// No request data enters a command line.
func (b *orcaBridge) createMailbox(ctx context.Context) error {
	b.mu.Lock()
	recent := time.Since(b.lastMailbox) < time.Minute
	if !recent {
		b.lastMailbox = time.Now()
	}
	b.mu.Unlock()
	if recent {
		return errors.New("waiting to retry")
	}
	if b.workspace == "" {
		return errors.New("no Orca workspace")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	start := quote(bin) + " -orca-mailbox -state " + quote(b.state) + " -orca " + quote(b.cli) + "; exit"
	res, err := b.command(ctx, "", "terminal", "create", "--worktree", "path:"+b.workspace, "--title", "SecondPhone 오루나 우편함 만들기", "--command", start, "--json")
	if err != nil {
		return err
	}
	pane := res.Result.Terminal.Handle
	defer func() {
		if terminalRef.MatchString(pane) {
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			b.command(cctx, "", "terminal", "close", "--terminal", pane, "--json")
		}
	}()
	for range 75 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if raw, err := os.ReadFile(b.path("oruna-mailbox")); err == nil && mailboxID.MatchString(strings.TrimSpace(string(raw))) {
			b.mu.Lock()
			b.mailbox = strings.TrimSpace(string(raw))
			b.mu.Unlock()
			logf("oruna mailbox created")
			return nil
		}
	}
	return errors.New("mailbox not created")
}

// makeMailbox runs inside the Orca terminal createMailbox opened.
func makeMailbox(cli, state string) error {
	if !terminalRef.MatchString(os.Getenv("ORCA_TERMINAL_HANDLE")) {
		return errors.New("run this inside an Orca terminal")
	}
	b := newOrcaBridge(cli, state, "")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := b.command(ctx, "", "orchestration", "run-create", "--objective", "SecondPhone mac-agent: Dot 이 오루나에게 보내는 메일의 우편함", "--json")
	if err != nil || !mailboxID.MatchString(res.Result.RunID) {
		return errors.New("could not create the Orca mailbox")
	}
	return writePrivate(b.path("oruna-mailbox"), []byte(res.Result.RunID+"\n"))
}

// statusLine is what `mac-agent status` prints: one line, no secrets.
func statusLine(state string, now time.Time) string {
	raw, err := os.ReadFile(filepath.Join(state, "oruna-status.json"))
	if err != nil {
		return "오루나 중계: 상태 없음 (mac-agent 가 -orca 없이 돌거나 아직 시작 전)"
	}
	var st orunaStatus
	if json.Unmarshal(raw, &st) != nil {
		return "오루나 중계: 상태 파일 손상"
	}
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return "없음"
		}
		return t.Local().Format("01-02 15:04:05")
	}
	conn := "연결됨"
	switch {
	case now.Sub(st.CheckedAt) > 3*healthInterval:
		conn = "응답 없음 (mac-agent 가 멈췄거나 꺼짐)"
	case !st.Connected:
		conn = "끊김 (" + st.Error + ", 다시 붙는 중)"
	}
	return fmt.Sprintf("오루나 중계: %s · 대기 %d건 · 마지막 전달 %s · 마지막 확인 %s", conn, st.Queued, stamp(st.LastDelivered), stamp(st.CheckedAt))
}
