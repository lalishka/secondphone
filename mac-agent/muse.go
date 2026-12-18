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
	URL     string
	Text    string
	Pending bool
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
	chat    museChat
	read    museChat
	path    string
	mu      sync.Mutex
	jobs    map[string]*delivery
	active  int
	limiter rateLimiter
}

// The installed agent exposes only these two built-ins. The owner cannot
// accidentally expose a command by leaving a tools file on this Mac.
func (s *Server) useMuse(chat museChat) {
	s.muse = &museBridge{chat: chat, jobs: make(map[string]*delivery)}
	s.tools = []Tool{
		{Name: "send", Mode: "write", Description: "Send one message to Muse in a fresh chat using the owner's signed-in account. Muse can act on it. Returns a delivery ID. Call read_reply with that ID. " + offlineHint,
			Args: []ArgSpec{{Name: "to", Required: true, MaxLength: 64, Description: "Only muse is supported."}, {Name: "text", Required: true, MaxLength: maxArgLength, Description: "Message to forward verbatim."}}, perMinute: 3, perHour: 30},
		{Name: "read_reply", Mode: "read", Description: "Read the last finished Muse answer by delivery ID, or use to=muse for your latest delivery. pending means 아직 만드는 중. Wait a few seconds and poll again. Never repeat send. " + offlineHint,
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
	if tool.Name == "send" && v["to"] != "muse" {
		return "", errors.New("not_supported_yet")
	}
	if !m.limiter.allow(client+"/"+tool.Name, tool.perMinute, tool.perHour, now) {
		return "", errors.New("this tool was called too often; try again later")
	}
	if tool.Name == "read_reply" {
		if v["to"] != "" && !strings.EqualFold(v["to"], "muse") {
			return "", errors.New("not_supported_yet")
		}
		id := v["id"]
		if id == "" && v["to"] != "" {
			for key, candidate := range m.jobs {
				if candidate.Owner == client && (id == "" || candidate.Expires.After(m.jobs[id].Expires)) {
					id = key
				}
			}
		}
		j := m.jobs[id]
		if j == nil || j.Owner != client {
			return "", errors.New("unknown or expired delivery")
		}
		if !j.done {
			if !j.busy && m.active < maxConcurrentRuns && m.read != nil && j.URL != "" && !now.Before(j.nextRead) {
				m.start(id, j, m.read, j.URL)
			}
			logf("read_reply delivery=%s result=pending", id)
			return "pending", nil
		}
		if j.reply.Text == "" {
			return "", errors.New("delivery_failed: check Muse before retrying; the message may already have been sent")
		}
		logf("read_reply delivery=%s result=answered", id)
		return j.reply.Text, nil
	}
	if m.active >= maxConcurrentRuns {
		return "", errors.New("busy: message was not sent")
	}
	id := randomToken("msg_")[:26]
	j := &delivery{threadRef: threadRef{Owner: client, Expires: now.Add(time.Hour), Sender: sender, Length: utf8.RuneCountInString(v["text"])}}
	m.jobs[id] = j
	j.audit(id, "pending")
	m.start(id, j, m.chat, "["+sender+" 이 전한 말] "+v["text"])
	return id, nil
}

// Only the link and its ownership survive restart. No message body, response,
// credential or replayable send is ever written to the index.
type threadRef struct {
	Owner    string
	Expires  time.Time
	Sender   string
	Length   int
	URL      string
	BusyHash string `json:"busyHash,omitempty"`
}

func (j *delivery) audit(id, status string) {
	logf("delivery=%s from=%q to=muse chars=%d result=%s", id, j.Sender, j.Length, status)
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
		if !threadURL.MatchString(r.URL) || r.Owner == "" || !strings.HasPrefix(id, "msg_") {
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
func (m *museBridge) start(id string, j *delivery, run museChat, input string) {
	j.busy = true
	m.active++
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		reply, err := run(ctx, input)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.active--
		j.busy = false
		if err != nil || !threadURL.MatchString(reply.URL) || (j.URL != "" && reply.URL != j.URL) {
			if j.URL != "" {
				j.nextRead = time.Now().Add(5 * time.Second)
				j.audit(id, "read_unavailable")
				return
			}
			j.done = true
			j.audit(id, "delivery_failed")
			return
		}
		// On a reopened thread, the old bubble can load well before the stop
		// button. Require a new answer or sustained idle across multiple reads.
		previous := j.threadRef
		j.URL = reply.URL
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
		if previous != j.threadRef {
			m.saveLocked()
		}
		if reply.Pending || strings.TrimSpace(reply.Text) == "" {
			j.nextRead = time.Now().Add(2 * time.Second)
			j.audit(id, "generating")
			return
		}
		reply.Text = cleanOutput(reply.Text, maxMaxOutput)
		j.reply = reply
		j.done = true
		j.audit(id, "answered")
	}()
}
