package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeThread = "https://muse.ai/thread/50bb29ee-1234-4321-8888-abcdefabcdef"

func callMCP(t *testing.T, h *harness, access, tool string, args map[string]any) (string, bool) {
	t.Helper()
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if err != nil {
		t.Fatal(err)
	}
	return toolText(t, h.rpc(access, string(req)))
}

func TestSendAndReadSameMuseThread(t *testing.T) {
	h := newHarness(t)
	sent := make(chan string, 1)
	finish := make(chan struct{})
	h.s.useMuse(func(ctx context.Context, text string) (museReply, error) {
		sent <- text
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	h.s.muse.read = func(ctx context.Context, address string) (museReply, error) {
		if address != fakeThread {
			panic("wrong thread")
		}
		select {
		case <-finish:
			return museReply{URL: fakeThread, Text: "받았음"}, nil
		case <-ctx.Done():
			return museReply{}, ctx.Err()
		}
	}
	token, refresh := h.login(nil)
	h.s.st.Clients[h.client].Name = "ChatGPT"
	other, _ := h.login(nil)
	list := h.rpc(token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if len(decode(t, list)["result"].(map[string]any)["tools"].([]any)) != 2 || !strings.Contains(list.Body.String(), "기기 오프라인") {
		t.Fatal("unexpected catalog")
	}
	msg := "테스트입니다. 받았음 이라고만 답해 주세요\n`$() ' \""
	id, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": msg})
	if failed || id == "" {
		t.Fatal(id)
	}
	select {
	case text := <-sent:
		if text != "[Dot 이 전한 말] "+msg {
			t.Fatal("wrong header or body")
		}
	case <-time.After(time.Second):
		t.Fatal("no send")
	}
	args := map[string]any{"id": id}
	if out, failed := callMCP(t, h, other, "read_reply", args); !failed || !strings.Contains(out, "unknown") {
		t.Fatal("different client read the thread")
	}
	if out, failed := callMCP(t, h, token, "read_reply", args); failed || out != "pending" {
		t.Fatal(out)
	}
	close(finish)
	for range 100 {
		out, failed := callMCP(t, h, token, "read_reply", args)
		if failed {
			t.Fatal(out)
		}
		if out == "받았음" {
			if h.s.muse.jobs[id].reply.URL != fakeThread {
				t.Fatal("lost thread")
			}
			h.now = h.now.Add(time.Hour)
			tok := h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
			token = decode(t, tok)["access_token"].(string)
			if _, failed := callMCP(t, h, token, "read_reply", args); !failed {
				t.Fatal("expired reply visible")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no answer")
}

func TestMuseBoundaries(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) { return museReply{}, errors.New("unexpected send") })
	token, _ := h.login(nil)
	ro, _ := h.login(url.Values{"read_only": {"1"}})
	if out, failed := callMCP(t, h, token, "send", map[string]any{"to": "other", "text": "hi"}); !failed || !strings.Contains(out, "not_supported_yet") {
		t.Fatal(out)
	}
	if _, failed := callMCP(t, h, ro, "send", map[string]any{"to": "muse", "text": "hi"}); !failed {
		t.Fatal("sent on read-only grant")
	}
	for _, args := range []map[string]any{{}, {"to": "muse", "text": 42}, {"to": "muse", "text": " "}, {"to": "muse", "text": "hi", "url": fakeThread}, {"to": "muse", "text": strings.Repeat("가", 4001)}} {
		if _, failed := callMCP(t, h, token, "send", args); !failed {
			t.Fatal("bad args accepted")
		}
	}
}

func TestMuseLimitsPerClientAndRedactsErrors(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) { return museReply{}, errors.New("private message") })
	first, _ := h.login(nil)
	second, _ := h.login(nil)
	args := map[string]any{"to": "muse", "text": "hi"}
	for i := range 5 {
		token := first
		if i == 4 {
			token = second
		}
		id, failed := callMCP(t, h, token, "send", args)
		if i == 3 {
			if !failed || !strings.Contains(id, "too often") {
				t.Fatal("minute limit missing")
			}
			continue
		}
		if !failed || !strings.Contains(id, "delivery_failed") || strings.Contains(id, "private") {
			t.Fatal("must not acknowledge failed delivery", id)
		}
	}
}

func TestPendingThreadSurvivesRestartWithoutResending(t *testing.T) {
	h := newHarness(t)
	token, _ := h.login(nil)
	other, _ := h.login(nil)
	path := filepath.Join(h.dir, "threads.json")
	saved := make(chan struct{})
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		close(saved)
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	if err := h.s.muse.resume(path, nil, h.now); err != nil {
		t.Fatal(err)
	}
	id, failed := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "private message"})
	if failed {
		t.Fatal(id)
	}
	<-saved
	for range 100 {
		if _, err := os.Stat(path); err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "private message") || !strings.Contains(string(raw), fakeThread) {
		t.Fatal("missing or unsafe thread index")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("public index")
	}
	h.s.useMuse(func(context.Context, string) (museReply, error) { panic("must never resend on read") })
	started := make(chan string, 2)
	finish := make(chan struct{})
	reader := func(ctx context.Context, address string) (museReply, error) {
		started <- address
		select {
		case <-finish:
			return museReply{URL: address, Text: "영상이 준비됐어요"}, nil
		case <-ctx.Done():
			return museReply{}, ctx.Err()
		}
	}
	if err := h.s.muse.resume(path, reader, h.now); err != nil {
		t.Fatal(err)
	}
	latest := map[string]any{"to": "Muse"}
	if _, failed := callMCP(t, h, other, "read_reply", latest); !failed {
		t.Fatal("different client read latest")
	}
	start := time.Now()
	for _, args := range []map[string]any{nil, {}, latest, {"id": id}} {
		if text, failed := callMCP(t, h, token, "read_reply", args); failed || text != "pending" {
			t.Fatal(text)
		}
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("poll blocked on the browser")
	}
	select {
	case address := <-started:
		if address != fakeThread {
			t.Fatal("wrong thread")
		}
	case <-time.After(time.Second):
		t.Fatal("no re-open")
	}
	close(finish)
	for range 50 {
		if text, failed := callMCP(t, h, token, "read_reply", latest); failed {
			t.Fatal(text)
		} else if text == "영상이 준비됐어요" {
			if len(started) > 0 {
				t.Fatal("duplicate read")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no completed answer")
}

func TestResumeDoesNotReturnTheLastBusyBubble(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(nil)
	m := h.s.muse
	j := &delivery{threadRef: threadRef{Owner: "client", URL: fakeThread, Expires: h.now.Add(time.Hour)}}
	m.jobs["msg_status"] = j
	read := func(reply museReply) {
		t.Helper()
		m.mu.Lock()
		m.read = func(context.Context, string) (museReply, error) { return reply, nil }
		m.startRead("msg_status", j, m.read)
		m.mu.Unlock()
		for range 100 {
			m.mu.Lock()
			busy := j.busy
			m.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("still busy")
	}
	read(museReply{URL: fakeThread, Text: "만들게요", Pending: true})
	// The previous status loads before Muse restores the stop button.
	read(museReply{URL: fakeThread, Text: "만들게요"})
	if j.done {
		t.Fatal("returned a progress message as the final reply")
	}
	read(museReply{URL: fakeThread, Text: "완성했어요"})
	if !j.done || j.reply.Text != "완성했어요" {
		t.Fatal("did not return the completed answer")
	}
}

func TestNoArgumentReadUsesLatestOwnedDelivery(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	token, _ := h.login(nil)
	owner := h.client
	other, _ := h.login(nil)
	for key, v := range map[string]struct {
		owner string
		delay time.Duration
	}{"old": {owner, time.Minute}, "recent": {owner, 2 * time.Minute}, "foreign": {h.client, 3 * time.Minute}} {
		h.s.muse.jobs[key] = &delivery{threadRef: threadRef{Owner: v.owner, Expires: h.now.Add(v.delay)}, done: true, reply: museReply{Text: key}}
	}
	for tok, want := range map[string]string{token: "recent", other: "foreign"} {
		if got, failed := toolText(t, h.rpc(tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply"}}`)); failed || got != want {
			t.Errorf("got %q, want %s", got, want)
		}
	}
	rec := h.rpc(token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send","arguments":{"to":"muse","text":"hi"}}}`)
	id, failed := toolText(t, rec)
	if failed || !strings.HasPrefix(id, "msg_") || !strings.Contains(rec.Body.String(), "전달됨") {
		t.Fatal("no delivery acknowledgment")
	}
	if h.s.muse.jobs[id].URL != fakeThread {
		t.Fatal("acknowledged before thread was bound")
	}
}
