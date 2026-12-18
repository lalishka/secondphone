package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const offlineHint = "If the Mac connection is unavailable, report 기기 오프라인. No offline queue. Do not automatically resend."

type museReply struct {
	URL  string
	Text string
}
type museChat func(context.Context, string) (museReply, error)

type delivery struct {
	owner   string
	expires time.Time
	reply   museReply
	done    bool
}

type museBridge struct {
	chat    museChat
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
		{Name: "read_reply", Mode: "read", Description: "Read the finished Muse answer for a delivery ID. If pending, wait two seconds and read again. Do not call send again. " + offlineHint,
			Args: []ArgSpec{{Name: "id", Required: true, MaxLength: 64, Description: "Delivery ID returned by send."}}, perMinute: 90, perHour: 1800},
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
		if !now.Before(j.expires) {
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
		j := m.jobs[v["id"]]
		if j == nil || j.owner != client {
			return "", errors.New("unknown or expired delivery")
		}
		if !j.done {
			return "pending", nil
		}
		if j.reply.Text == "" {
			return "", errors.New("delivery_failed: check Muse before retrying; the message may already have been sent")
		}
		return j.reply.Text, nil
	}
	if m.active >= maxConcurrentRuns {
		return "", errors.New("busy: message was not sent")
	}
	id := randomToken("msg_")[:26]
	j := &delivery{owner: client, expires: now.Add(time.Hour)}
	m.jobs[id] = j
	m.active++
	text := v["text"]
	audit := func(status string) {
		logf("delivery=%s from=%q to=muse chars=%d result=%s", id, sender, utf8.RuneCountInString(text), status)
	}
	audit("pending")
	// The HTTP request ends as soon as we issue the ID. Keep the same tab
	// through completion, even if the caller disconnects or never polls.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 115*time.Second)
		defer cancel()
		reply, err := m.chat(ctx, "["+sender+" 이 전한 말] "+text)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.active--
		j.done = true
		if err != nil || strings.TrimSpace(reply.Text) == "" {
			audit("delivery_failed")
			return
		}
		reply.Text = cleanOutput(reply.Text, maxMaxOutput)
		j.reply = reply
		audit("answered")
	}()
	return id, nil
}
