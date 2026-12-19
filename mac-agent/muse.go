package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const offlineHint = "If the Mac connection is unavailable, report 기기 오프라인. No offline queue. Do not automatically resend."

type museReply struct {
	URL        string
	Text       string
	Pending    bool
	Files      [][]byte
	MediaError bool
	// Set by a send into an existing thread: what it held before the message.
	Answers, Media int
	Error          string
}
type museChat func(context.Context, string) (museReply, error)

// What a continued thread already held when a delivery was typed into it. A
// read skips that much, so an earlier answer is never returned as the reply.
type seenCounts struct {
	Answers, Media int
	// Bounded caps a delivery that a later message in the same conversation
	// followed: answers from Until on belong to that later message.
	Until, MediaUntil int  `json:",omitzero"`
	Bounded           bool `json:",omitzero"`
}
type museRead func(ctx context.Context, thread string, seen seenCounts) (museReply, error)
type museContinue func(ctx context.Context, thread, message string) (museReply, error)

// refusal means the message was certainly not sent.
type refusal string

func (r refusal) Error() string {
	return string(r) + map[refusal]string{
		"busy":               ": message was not sent; Muse is still answering in this conversation. Check read_reply and try later",
		"thread_unavailable": ": message was not sent; the saved Muse conversation could not be opened. Tell the user. Use thread=new only if the user asks for a new conversation",
		"thread_mismatch":    ": message was not sent; Muse opened a different conversation. Tell the user. Use thread=new only if the user asks for a new conversation",
		"not_owner":          ": message was not sent; this task belongs to another client",
		"unknown_task":       ": message was not sent; no such task. Omit task_id to continue your latest task",
	}[r]
}

const (
	taskLifetime    = 7 * 24 * time.Hour
	duplicateWindow = 10 * time.Minute
)

// A task is one Muse conversation that later sends continue. Only the link,
// its ownership and a salted digest of the last message are written to disk.
type task struct {
	Thread       string    `json:"thread"`
	Owner        string    `json:"owner"`
	Created      time.Time `json:"created"`
	LastSentHash string    `json:"last_sent_hash"`
	LastSent     time.Time `json:"last_sent"`
	LastDelivery string    `json:"last_delivery"`
	sending      bool
	excerpt      string
}

type sendResult struct {
	Delivery  string `json:"delivery_id"`
	Task      string `json:"task_id"`
	Thread    string `json:"thread"`
	Duplicate bool   `json:"duplicate,omitempty"`
	Excerpt   string `json:"last_reply_excerpt,omitempty"`
}

// The delivery ID stays on the first line for existing clients.
func (r sendResult) String() string {
	raw, _ := json.Marshal(r)
	return r.Delivery + "\n" + string(raw)
}

type delivery struct {
	threadRef
	busy      bool
	readBusy  bool
	nextRead  time.Time
	idleSince time.Time
	sawBusy   time.Time // last read that found Muse still generating
	reply     museReply
	done      bool
	// state and checked describe a pending delivery to read_reply.
	state   string
	checked time.Time
	waiting time.Time // first read that found no finished answer
}

// expiredGrace keeps an unanswered delivery after it expires, so read_reply
// says it expired instead of forgetting it.
const expiredGrace = time.Hour

type pendingStatus struct {
	State         string `json:"state"`
	DeliveredAt   string `json:"delivered_at,omitempty"`
	WaitingSince  string `json:"waiting_since,omitempty"`
	LastCheckedAt string `json:"last_checked_at,omitempty"`
	ExpiresAt     string `json:"expires_at"`
}

// pendingText keeps "pending" on the first line for existing clients.
func (j *delivery) pendingText() string {
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339)
	}
	state := j.state
	switch {
	case j.URL == "":
		state = "sending"
	case state == "":
		state = "waiting_for_first_check"
	}
	raw, _ := json.Marshal(pendingStatus{State: state, DeliveredAt: stamp(j.Delivered), WaitingSince: stamp(j.waiting), LastCheckedAt: stamp(j.checked), ExpiresAt: stamp(j.Expires)})
	return "pending\n" + string(raw)
}

type museBridge struct {
	chat                 museChat
	cont                 museContinue
	read                 museRead
	tasks                map[string]*task
	orunaSend, orunaRead museChat
	path                 string
	activePath           string
	inspect              museRead
	media                *mediaStore
	mu                   sync.Mutex
	jobs                 map[string]*delivery
	active               int
	limiter              rateLimiter
}

// The installed agent exposes only these two built-ins. The owner cannot
// accidentally expose a command by leaving a tools file on this Mac.
func (s *Server) useMuse(chat museChat) {
	s.muse = &museBridge{chat: chat, media: s.media, jobs: make(map[string]*delivery), tasks: make(map[string]*task)}
	s.tools = []Tool{
		{Name: "send", Mode: "write", Description: "Send one message to Muse using the owner's signed-in account. Muse can act on it. " + threadHint + " Use read_reply for the answer. " + offlineHint,
			Args: []ArgSpec{{Name: "to", Required: true, MaxLength: 64, Description: "Only muse is supported."}, {Name: "text", Required: true, MaxLength: maxArgLength, Description: "Message to forward verbatim."},
				{Name: "thread", MaxLength: 16, Description: "continue (default) or new. Use new only when the user explicitly asks for a new conversation (새 대화). Muse only."},
				{Name: "task_id", MaxLength: 64, Description: "Task ID from an earlier send, to continue that conversation. Omit to continue your latest task. Muse only."}}, perMinute: 3, perHour: 30},
		{Name: "read_reply", Mode: "read", Description: "Call read_reply() with no arguments to check your latest Muse delivery. Optionally specify a delivery ID. pending means 아직 만드는 중; the JSON after it gives state (sending, answer_not_ready, read_unavailable, shared_muse_busy), delivered_at, last_checked_at and expires_at. Wait a few seconds and poll again. expired means no answer was collected within an hour: check Muse before sending again. Include any returned media links verbatim so the user can open them. Never repeat send. " + offlineHint,
			Args: []ArgSpec{{Name: "id", MaxLength: 64, Description: "Delivery ID returned by send."}, {Name: "to", MaxLength: 64, Description: "muse for your latest thread if no ID."}}, perMinute: 90, perHour: 1800},
	}
}

const threadHint = "By default (thread=continue) the message is added to the Muse conversation of your latest task, or of task_id, so follow-ups, confirmations and corrections stay in one conversation. Pass thread=new only when the user explicitly says 새 대화 (new conversation); never to retry. Returns the delivery ID, 전달됨, and JSON with delivery_id, task_id and thread (new or continued). duplicate:true means the same text already went to this task within 10 minutes, so nothing was sent again. Read last_reply_excerpt (Muse's previous answer in that conversation) before asking Muse to repeat an action it may have done. On busy, thread_unavailable, thread_mismatch or not_owner nothing was sent: tell the user and do not switch to thread=new by yourself."

var safeName = regexp.MustCompile(`^[\pL\pN ._-]{1,50}$`)

func senderName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || strings.EqualFold(name, "ChatGPT") || strings.EqualFold(name, "OpenAI") {
		return "Dot"
	}
	if !safeName.MatchString(name) {
		return "OAuth client"
	}
	return cleanOutput(name, 200)
}

func (m *museBridge) call(tool Tool, client, sender string, args map[string]any, now time.Time) (string, error) {
	v, err := tool.validate(args)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, j := range m.jobs {
		if !now.Before(j.Expires.Add(expiredGrace)) || (!now.Before(j.Expires) && j.done) {
			delete(m.jobs, id)
		}
	}
	to := strings.ToLower(v["to"])
	if to == "" && tool.Name == "read_reply" {
		to = "muse"
	}
	if to != "muse" && (to != "오루나" || m.orunaRead == nil) {
		return "", errors.New("not_supported_yet")
	}
	if !m.limiter.allow(client+"/"+tool.Name+"/"+to, tool.perMinute, tool.perHour, now) {
		return "", errors.New("this tool was called too often; try again later")
	}
	if tool.Name == "read_reply" {
		id := v["id"]
		if id == "" {
			for key, candidate := range m.jobs {
				if candidate.Owner == client && candidate.destination() == to && (id == "" || candidate.Expires.After(m.jobs[id].Expires)) {
					id = key
				}
			}
		}
		j := m.jobs[id]
		if j == nil || j.Owner != client || (v["to"] != "" && j.destination() != to) {
			return "", errors.New("unknown or expired delivery")
		}
		if !now.Before(j.Expires) {
			logf("read_reply delivery=%s result=expired", id)
			return "", errors.New("expired: no answer was collected within 1 hour of delivery; check " + j.destination() + " before sending again")
		}
		var read museChat
		if j.destination() == "오루나" {
			read = m.orunaRead
			if read == nil {
				return "", errors.New("not_supported_yet")
			}
		} else if m.read != nil {
			seen := j.Seen
			read = func(ctx context.Context, thread string) (museReply, error) { return m.read(ctx, thread, seen) }
		}
		if j.readBusy {
			j.readBusy = false
			return "", errMuseLockBusy
		}
		if (!j.done || j.destination() == "오루나") && !j.busy && m.active < maxConcurrentRuns && read != nil && j.URL != "" && !now.Before(j.nextRead) {
			m.startRead(id, j, read)
		}
		if !j.done {
			logf("read_reply delivery=%s result=pending", id)
			return j.pendingText(), nil
		}
		logf("read_reply delivery=%s result=answered", id)
		return j.reply.Text, nil
	}
	if m.active >= maxConcurrentRuns {
		return "", errors.New("busy: message was not sent")
	}
	id := randomToken("msg_")[:26]
	send := m.chat
	result := sendResult{Delivery: id, Thread: "new"}
	var t *task
	if to == "오루나" {
		send = m.orunaSend
	} else {
		var err error
		if t, result.Task, err = m.pickTask(client, v["thread"], v["task_id"], now); err != nil {
			return "", err
		}
	}
	var digest string
	var recentlyBusy bool
	if t != nil {
		digest = hashOf(result.Task + "\x00" + v["text"])
		last := m.jobs[t.LastDelivery]
		if last != nil && last.done {
			t.excerpt = excerptOf(last.reply.Text)
		}
		if t.LastSentHash == digest && now.Sub(t.LastSent) < duplicateWindow {
			logf("delivery=%s task=%s result=duplicate", t.LastDelivery, result.Task)
			return sendResult{Delivery: t.LastDelivery, Task: result.Task, Thread: "continued", Duplicate: true, Excerpt: t.excerpt}.String(), nil
		}
		// A recent poll saw Muse generating: answer without opening a tab. An
		// older sighting is not trusted; the browser checks the stop button.
		if t.sending {
			return "", refusal("busy")
		}
		recentlyBusy = last != nil && !last.done && now.Sub(last.sawBusy) < 30*time.Second
		if m.cont == nil {
			return "", errors.New("not_supported_yet")
		}
		thread := t.Thread
		send = func(ctx context.Context, message string) (museReply, error) { return m.cont(ctx, thread, message) }
		result.Thread = "continued"
	}
	if send == nil {
		return "", errors.New("not_supported_yet")
	}
	j := &delivery{threadRef: threadRef{To: to, Owner: client, Expires: now.Add(time.Hour), Sender: sender, Length: utf8.RuneCountInString(v["text"])}}
	j.audit(id, "pending")
	// Listed while it is typed, so read_reply without an ID reports this
	// delivery as sending instead of the previous answer.
	m.jobs[id] = j
	kept := false
	defer func() {
		if !kept {
			delete(m.jobs, id)
		}
	}()
	// Wait only for the thread URL. Release the lock so other requests
	// can still return pending while Aside opens the tab.
	m.active++
	if t != nil {
		t.sending = true
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	ctx = context.WithValue(ctx, museDeliveryKey{}, id)
	defer cancel()
	var entries []museActiveEntry
	var release func()
	var receipt museReply
	if to == "muse" {
		address := ""
		if t != nil {
			address = t.Thread
		}
		ctx, entries, release, err = m.beginMuseOperation(ctx, id, address)
		if err == nil {
			defer release()
		}
	}
	if err == nil && recentlyBusy {
		err = refusal("busy")
	}
	if err == nil {
		receipt, err = send(ctx, "["+sender+" 이 전한 말] "+v["text"])
	}
	m.mu.Lock()
	m.active--
	if t != nil {
		t.sending = false
	}
	if errors.Is(err, errMuseLockBusy) || errors.Is(err, errMuseThreadBusy) || (to == "muse" && release == nil) {
		j.audit(id, "busy")
		return "", err
	}
	var refused refusal
	if errors.As(err, &refused) && t != nil {
		if refused == refusal("busy") && to == "muse" {
			_ = m.markActive(entries, t.Thread, result.Task, t.LastDelivery, true)
		}
		j.audit(id, string(refused))
		return "", refused
	}
	j.URL = receipt.URL
	if err != nil || !j.validRef() || (t != nil && j.URL != t.Thread) {
		j.audit(id, "delivery_failed")
		return "", errors.New("delivery_failed: check " + to + " before retrying; the message may already have been sent")
	}
	if to == "muse" {
		if t == nil {
			result.Task = randomToken("task_")[:27]
			t = &task{Thread: j.URL, Owner: client, Created: now}
			m.tasks[result.Task] = t
			digest = hashOf(result.Task + "\x00" + v["text"])
		} else {
			j.Seen = seenCounts{Answers: receipt.Answers, Media: receipt.Media}
			// Earlier unanswered deliveries here end where this one starts.
			for key, other := range m.jobs {
				if key != id && other.URL == j.URL && !other.done && !other.Seen.Bounded {
					other.Seen.Until, other.Seen.MediaUntil, other.Seen.Bounded = receipt.Answers, receipt.Media, true
				}
			}
			t.excerpt = excerptOf(receipt.Text)
		}
		t.LastSentHash, t.LastSent, t.LastDelivery = digest, now, id
		result.Excerpt = t.excerpt
	}
	j.Delivered = now
	kept = true
	m.saveLocked()
	if to == "muse" {
		if err := m.markActive(entries, j.URL, result.Task, id, false); err != nil {
			j.audit(id, "registry_failed")
			return "", errors.New("delivery_failed: Muse received the message but the active registry could not be saved; check Muse before retrying")
		}
	}
	j.audit(id, "delivered")
	if to != "muse" {
		return id, nil
	}
	return result.String(), nil
}

func excerptOf(text string) string {
	text = cleanOutput(text, 2*maxMaxOutput)
	if r := []rune(text); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return text
}

// Called with m.mu held. A nil task means a new conversation.
func (m *museBridge) pickTask(client, mode, id string, now time.Time) (*task, string, error) {
	for key, t := range m.tasks {
		if now.Sub(t.Created) >= taskLifetime {
			delete(m.tasks, key)
		}
	}
	if mode != "" && mode != "continue" && mode != "new" {
		return nil, "", errors.New(`argument "thread" must be continue or new`)
	}
	if id != "" {
		if mode == "new" {
			return nil, "", errors.New("task_id cannot be combined with thread=new")
		}
		t := m.tasks[id]
		if t == nil {
			return nil, "", refusal("unknown_task")
		}
		if t.Owner != client {
			return nil, "", refusal("not_owner")
		}
		return t, id, nil
	}
	if mode == "new" {
		return nil, "", nil
	}
	var latest *task
	for key, t := range m.tasks {
		if t.Owner == client && (latest == nil || t.LastSent.After(latest.LastSent)) {
			latest, id = t, key
		}
	}
	if latest == nil {
		id = ""
	}
	return latest, id, nil
}

// Only the link and its ownership survive restart. No message body, response,
// credential or replayable send is ever written to the index.
type threadRef struct {
	To       string `json:"to,omitempty"`
	Owner    string
	Expires  time.Time
	Sender   string
	Length   int
	URL      string
	BusyHash string     `json:"busyHash,omitempty"`
	Seen     seenCounts `json:"seen,omitzero"`
	// Delivered is when the message reached the conversation.
	Delivered time.Time `json:"delivered,omitzero"`
}

func (r threadRef) destination() string {
	if r.To == "" {
		return "muse"
	} // pre-Orca index
	return r.To
}

func (r threadRef) validRef() bool {
	switch r.destination() {
	case "muse":
		return threadURL.MatchString(r.URL)
	case "오루나":
		return orcaRef.MatchString(r.URL)
	}
	return false
}

func (j *delivery) audit(id, status string) {
	logf("delivery=%s from=%q to=%s chars=%d result=%s", id, j.Sender, j.destination(), j.Length, status)
}

func (m *museBridge) resume(path string, read museRead, now time.Time) error {
	m.path, m.read = path, read
	if err := m.loadTasks(now); err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var refs map[string]threadRef
	if err := json.Unmarshal(raw, &refs); err != nil {
		return err
	}
	for id, r := range refs {
		if !r.validRef() || r.Owner == "" || !strings.HasPrefix(id, "msg_") {
			return errors.New("invalid Muse thread index")
		}
		if now.Before(r.Expires) {
			m.jobs[id] = &delivery{threadRef: r}
		}
	}
	return nil
}

func (m *museBridge) tasksPath() string { return filepath.Join(filepath.Dir(m.path), "tasks.json") }

func (m *museBridge) loadTasks(now time.Time) error {
	raw, err := os.ReadFile(m.tasksPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var tasks map[string]*task
	if err := json.Unmarshal(raw, &tasks); err != nil {
		return err
	}
	for id, t := range tasks {
		if t == nil || !threadURL.MatchString(t.Thread) || t.Owner == "" || !strings.HasPrefix(id, "task_") {
			return errors.New("invalid Muse task index")
		}
		if now.Sub(t.Created) < taskLifetime {
			m.tasks[id] = t
		}
	}
	return nil
}

func (m *museBridge) saveLocked() {
	if m.path == "" {
		return
	}
	if raw, err := json.Marshal(m.tasks); err != nil || writePrivate(m.tasksPath(), raw) != nil {
		logf("could not save Muse task index")
	}
	refs := map[string]threadRef{}
	for id, j := range m.jobs {
		if j.URL != "" {
			refs[id] = j.threadRef
		}
	}
	raw, err := json.Marshal(refs)
	if err != nil || writePrivate(m.path, raw) != nil {
		logf("could not save Muse thread index")
	}
}

// Called with m.mu held. Never block an MCP poll on the browser. A follow-up
// can only read the URL captured by the initial send, never submit text.
func (m *museBridge) startRead(id string, j *delivery, read museChat) {
	j.busy = true
	m.active++
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ctx = context.WithValue(ctx, museDeliveryKey{}, id)
		var entries []museActiveEntry
		var release func()
		var reply museReply
		var err error
		if j.destination() == "muse" {
			ctx, entries, release, err = m.beginMuseOperation(ctx, id, j.URL)
			if err == nil {
				defer release()
			}
		}
		if err == nil {
			reply, err = read(ctx, j.URL)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.active--
		j.busy = false
		j.checked = time.Now()
		if errors.Is(err, errMuseLockBusy) {
			j.state = "shared_muse_busy"
			j.readBusy = true
			j.audit(id, "busy")
			return
		}
		if err != nil || reply.URL != j.URL {
			j.nextRead = time.Now().Add(5 * time.Second)
			j.state = "read_unavailable"
			j.audit(id, "read_unavailable")
			return
		}
		// On a reopened thread, the old bubble can load well before the stop
		// button. Require a new answer or sustained idle across multiple reads.
		previous := j.BusyHash
		hash := hashOf(reply.Text)
		if reply.Pending {
			if j.destination() == "muse" {
				for taskID, t := range m.tasks {
					if t.Thread == j.URL && t.LastDelivery == id {
						_ = m.markActive(entries, j.URL, taskID, id, true)
						break
					}
				}
			}
			j.sawBusy = time.Now()
			j.idleSince = time.Time{}
			if reply.Text != "" {
				j.BusyHash = hash
			}
		} else if hash == j.BusyHash {
			if j.idleSince.IsZero() {
				j.idleSince = time.Now()
			}
			reply.Pending = time.Since(j.idleSince) < time.Minute
		}
		if !reply.Pending && reply.Text != "" {
			j.BusyHash = ""
		}
		if previous != j.BusyHash {
			m.saveLocked()
		}
		if reply.Pending || strings.TrimSpace(reply.Text) == "" {
			j.nextRead = time.Now().Add(2 * time.Second)
			// Muse is still generating, or no answer newer than this
			// delivery is on the page yet; the reader cannot tell which.
			j.state = "answer_not_ready"
			if j.waiting.IsZero() {
				j.waiting = j.checked
			}
			j.audit(id, "generating")
			return
		}
		reply.Text = cleanOutput(reply.Text, maxMaxOutput)
		for _, file := range reply.Files {
			if m.media == nil {
				reply.MediaError = true
				break
			}
			link, err := m.media.save(file, time.Now())
			if err != nil {
				reply.MediaError = true
				continue
			}
			reply.Text += "\n\n첨부 파일 보기 (24시간 유효)\n" + link
		}
		reply.Files = nil
		if reply.MediaError {
			reply.Text += "\n일부 첨부 파일을 받지 못했습니다. Muse에서 확인해 주세요."
		}
		j.reply = reply
		j.done = true
		if j.destination() == "muse" {
			m.clearActive(entries, j.URL, id)
		}
		j.nextRead = time.Now().Add(3 * time.Second)
		j.audit(id, "answered")
	}()
}
