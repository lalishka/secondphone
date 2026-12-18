package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

func (s *Server) enableOruna(send, read museChat) {
	s.muse.orunaSend, s.muse.orunaRead = send, read
	s.tools[0].Description = "Send once to muse or 오루나 (Orca bot, can perform coding tasks on the owner's Mac). For muse: " + threadHint + " 오루나 ignores thread and task_id. Check with read_reply. " + offlineHint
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

var orcaRef = regexp.MustCompile("^term_[0-9a-f-]{36}/orca_session_id:[0-9a-f-]{36}/msg_[0-9a-f]{12,64}$")

func (m orcaMessage) reference() string {
	ref := m.From + "/" + m.To + "/" + m.ID
	if orcaRef.MatchString(ref) {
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

// Only the fixed send command needs to run inside an active Orca terminal.
// The agent can read replies directly, including after the pane is closed.
type orcaBridge struct {
	cli, state, workspace string
	mu                    sync.Mutex
	lastStart             time.Time
}

type mailResult struct {
	OK     bool `json:"ok"`
	Result struct {
		Message  orcaMessage   `json:"message"`
		Messages []orcaMessage `json:"messages"`
	} `json:"result"`
}

func (b *orcaBridge) command(ctx context.Context, input string, args ...string) (mailResult, error) {
	var res mailResult
	cmd := exec.CommandContext(ctx, b.cli, args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	out := cappedBuffer{limit: 8 << 20}
	cmd.Stdout = &out
	if cmd.Run() != nil || json.Unmarshal(out.buf, &res) != nil || !res.OK {
		return res, errors.New("Orca unavailable")
	}
	return res, nil
}

var paneID = regexp.MustCompile("^term_[0-9a-f-]{36}$")

func (b *orcaBridge) post(ctx context.Context, pane, text string) (string, error) {
	if !paneID.MatchString(pane) || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > maxArgLength+80 {
		return "", errors.New("invalid Orca message")
	}
	res, err := b.command(ctx, text, "orchestration", "send", "--to", "bot:오루나", "--type", "handoff", "--subject", "오루나에게 전달한 요청입니다. 이 메일에 결과를 답해 주세요.", "--body-file", "-", "--json", "--full")
	msg := res.Result.Message
	if err != nil || msg.From != pane || msg.reference() == "" {
		return "", errors.New("could not verify delivery")
	}
	return msg.reference(), nil
}

func (b *orcaBridge) read(ctx context.Context, ref string) (museReply, error) {
	if !orcaRef.MatchString(ref) {
		return museReply{}, errors.New("invalid Orca delivery")
	}
	pane, _, _ := strings.Cut(ref, "/")
	res, err := b.command(ctx, "", "orchestration", "inbox", "--terminal", pane, "--limit", "200", "--full", "--json")
	if err != nil {
		return museReply{}, err
	}
	return orcaAnswer(ref, res.Result.Messages), nil
}

func (b *orcaBridge) socket() string { return filepath.Join(b.state, "oruna.sock") }

// The startup command is entirely local configuration. No request data enters
// a command line. Only start a pane when a send actually needs it.
func (b *orcaBridge) connect(ctx context.Context) (net.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	dial := func() (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", b.socket())
	}
	if c, err := dial(); err == nil {
		return c, nil
	}
	if time.Since(b.lastStart) < time.Minute {
		return nil, errors.New("Orca pane unavailable")
	}
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	start := quote(bin) + " -orca-bridge -state " + quote(b.state) + " -orca " + quote(b.cli)
	cmd := exec.CommandContext(ctx, b.cli, "terminal", "create", "--keep-open", "--worktree", "path:"+b.workspace, "--title", "Dot · 오루나", "--command", start, "--json")
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	b.lastStart = time.Now()
	for range 60 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if c, err := dial(); err == nil {
			return c, nil
		}
	}
	return nil, errors.New("Orca pane not ready")
}

func (b *orcaBridge) send(ctx context.Context, text string) (museReply, error) {
	c, err := b.connect(ctx)
	if err != nil {
		return museReply{}, err
	}
	defer c.Close()
	if deadline, ok := ctx.Deadline(); ok {
		c.SetDeadline(deadline)
	}
	if err := json.NewEncoder(c).Encode(text); err != nil {
		return museReply{}, err
	}
	var ref string
	if json.NewDecoder(io.LimitReader(c, 512)).Decode(&ref) != nil || !orcaRef.MatchString(ref) {
		return museReply{}, errors.New("no Orca receipt")
	}
	return museReply{URL: ref, Pending: true}, nil
}

func (b *orcaBridge) serveConn(c net.Conn, post func(context.Context, string) (string, error)) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	var text string
	if json.NewDecoder(io.LimitReader(c, 32<<10)).Decode(&text) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ref, err := post(ctx, text)
	if err == nil {
		json.NewEncoder(c).Encode(ref)
	}
}

func (b *orcaBridge) serve() error {
	pane := os.Getenv("ORCA_TERMINAL_HANDLE")
	if !paneID.MatchString(pane) {
		return errors.New("start the bridge in an Orca terminal")
	}
	lock, err := os.OpenFile(filepath.Join(b.state, "oruna.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("Orca bridge already active")
	}
	if info, err := os.Lstat(b.socket()); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(b.socket()); err != nil {
			return err
		}
	}
	ln, err := net.Listen("unix", b.socket())
	if err != nil {
		return err
	}
	defer ln.Close()
	logf("Dot · 오루나 중계 중")
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go b.serveConn(c, func(ctx context.Context, body string) (string, error) { return b.post(ctx, pane, body) })
	}
}
