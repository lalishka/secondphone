package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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
}
type museChat func(context.Context, string) (museReply, error)

type delivery struct {
	threadRef
	busy      bool
	nextRead  time.Time
	idleSince time.Time
	reply     museReply
	done      bool
}

type museBridge struct {
	chat                 museChat
	read                 museChat
	orunaSend, orunaRead museChat
	path                 string
	media                *mediaStore
	mu                   sync.Mutex
	jobs                 map[string]*delivery
	active               int
	limiter              rateLimiter
}

// The installed agent exposes only these two built-ins. The owner cannot
// accidentally expose a command by leaving a tools file on this Mac.
func (s *Server) useMuse(chat museChat) {
	s.muse = &museBridge{chat: chat, media: s.media, jobs: make(map[string]*delivery)}
	s.tools = []Tool{
		{Name: "send", Mode: "write", Description: "Send one message to Muse in a fresh chat using the owner's signed-in account. Muse can act on it. Returns 전달됨 and a delivery ID once a thread is created. Use read_reply for the answer. " + offlineHint,
			Args: []ArgSpec{{Name: "to", Required: true, MaxLength: 64, Description: "Only muse is supported."}, {Name: "text", Required: true, MaxLength: maxArgLength, Description: "Message to forward verbatim."}}, perMinute: 3, perHour: 30},
		{Name: "read_reply", Mode: "read", Description: "Call read_reply() with no arguments to check your latest Muse delivery. Optionally specify a delivery ID. pending means 아직 만드는 중. Wait a few seconds and poll again. Include any returned media links verbatim so the user can open them. Never repeat send. " + offlineHint,
			Args: []ArgSpec{{Name: "id", MaxLength: 64, Description: "Delivery ID returned by send."}, {Name: "to", MaxLength: 64, Description: "muse for your latest thread if no ID."}}, perMinute: 90, perHour: 1800},
	}
}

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
		if !now.Before(j.Expires) {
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
		read := m.read
		if j.destination() == "오루나" {
			read = m.orunaRead
			if read == nil {
				return "", errors.New("not_supported_yet")
			}
		}
		if (!j.done || j.destination() == "오루나") && !j.busy && m.active < maxConcurrentRuns && read != nil && j.URL != "" && !now.Before(j.nextRead) {
			m.startRead(id, j, read)
		}
		if !j.done {
			logf("read_reply delivery=%s result=pending", id)
			return "pending", nil
		}
		logf("read_reply delivery=%s result=answered", id)
		return j.reply.Text, nil
	}
	if m.active >= maxConcurrentRuns {
		return "", errors.New("busy: message was not sent")
	}
	id := randomToken("msg_")[:26]
	send := m.chat
	if to == "오루나" {
		send = m.orunaSend
	}
	if send == nil {
		return "", errors.New("not_supported_yet")
	}
	j := &delivery{threadRef: threadRef{To: to, Owner: client, Expires: now.Add(time.Hour), Sender: sender, Length: utf8.RuneCountInString(v["text"])}}
	j.audit(id, "pending")
	// Wait only for the new thread URL. Release the lock so other requests
	// can still return pending while Aside opens the tab.
	m.active++
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	receipt, err := send(ctx, "["+sender+" 이 전한 말] "+v["text"])
	cancel()
	m.mu.Lock()
	m.active--
	j.URL = receipt.URL
	if err != nil || !j.validRef() {
		j.audit(id, "delivery_failed")
		return "", errors.New("delivery_failed: check " + to + " before retrying; the message may already have been sent")
	}
	m.jobs[id] = j
	m.saveLocked()
	j.audit(id, "delivered")
	return id, nil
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
	BusyHash string `json:"busyHash,omitempty"`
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

func (m *museBridge) resume(path string, read museChat, now time.Time) error {
	m.path, m.read = path, read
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

func (m *museBridge) saveLocked() {
	if m.path == "" {
		return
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
		reply, err := read(ctx, j.URL)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.active--
		j.busy = false
		if err != nil || reply.URL != j.URL {
			j.nextRead = time.Now().Add(5 * time.Second)
			j.audit(id, "read_unavailable")
			return
		}
		// On a reopened thread, the old bubble can load well before the stop
		// button. Require a new answer or sustained idle across multiple reads.
		previous := j.BusyHash
		hash := hashOf(reply.Text)
		if reply.Pending {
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
		j.nextRead = time.Now().Add(3 * time.Second)
		j.audit(id, "answered")
	}()
}
