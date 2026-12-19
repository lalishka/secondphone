package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	h.s.muse.read = func(ctx context.Context, address string, _ seenCounts) (museReply, error) {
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
	raw, err = os.ReadFile(filepath.Join(h.dir, "tasks.json"))
	if err != nil || strings.Contains(string(raw), "private message") || !strings.Contains(string(raw), fakeThread) {
		t.Fatal("missing or unsafe task index")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("public index")
	}
	h.s.useMuse(func(context.Context, string) (museReply, error) { panic("must never resend on read") })
	started := make(chan string, 2)
	finish := make(chan struct{})
	reader := func(ctx context.Context, address string, _ seenCounts) (museReply, error) {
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
		m.startRead("msg_status", j, func(context.Context, string) (museReply, error) { return reply, nil })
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

const otherThread = "https://muse.ai/thread/60cc29ee-1234-4321-8888-abcdefabcdef"

// fakeMuse stands in for Aside: it counts new chats and records what was
// typed into which saved thread.
type fakeMuse struct {
	created   []string
	continued [][2]string
	contErr   error
}

func (f *fakeMuse) install(h *harness) {
	h.s.useMuse(func(_ context.Context, text string) (museReply, error) {
		f.created = append(f.created, text)
		if len(f.created) > 1 {
			return museReply{URL: otherThread, Pending: true}, nil
		}
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	h.s.muse.cont = func(_ context.Context, thread, text string) (museReply, error) {
		if f.contErr != nil {
			return museReply{}, f.contErr
		}
		f.continued = append(f.continued, [2]string{thread, text})
		return museReply{URL: thread, Pending: true, Text: "릴스를 올렸어요 token=abcdefgh12345678", Answers: 3, Media: 1}, nil
	}
}

func sendMuse(t *testing.T, h *harness, token string, args map[string]any) (sendResult, string, string) {
	t.Helper()
	args["to"] = "muse"
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "send", "arguments": args}})
	rec := h.rpc(token, string(req))
	res := decode(t, rec)["result"].(map[string]any)
	content := res["content"].([]any)
	first := content[0].(map[string]any)["text"].(string)
	if res["isError"].(bool) {
		return sendResult{}, "", first
	}
	var out sendResult
	if len(content) != 3 || json.Unmarshal([]byte(content[2].(map[string]any)["text"].(string)), &out) != nil || out.Delivery != first {
		t.Fatalf("unexpected send result: %s", rec.Body.String())
	}
	return out, content[1].(map[string]any)["text"].(string), ""
}

func TestSendContinuesTheLatestTaskUnlessNewIsRequested(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, _ := h.login(nil)
	other, _ := h.login(nil)
	if err := h.s.muse.resume(filepath.Join(h.dir, "threads.json"), nil, h.now); err != nil {
		t.Fatal(err)
	}
	// The first send of a client has nothing to continue.
	a, status, fail := sendMuse(t, h, token, map[string]any{"text": "릴스 예약해 줘"})
	if fail != "" || a.Thread != "new" || !strings.HasPrefix(a.Task, "task_") || status != "전달됨" || a.Excerpt != "" || len(f.created) != 1 {
		t.Fatal(a, status, fail)
	}
	h.now = h.now.Add(time.Minute)
	b, status, fail := sendMuse(t, h, token, map[string]any{"text": "응 진행해"})
	if fail != "" || b.Thread != "continued" || b.Task != a.Task || b.Delivery == a.Delivery || status != "전달됨" || len(f.created) != 1 {
		t.Fatal(b, status, fail)
	}
	if len(f.continued) != 1 || f.continued[0][0] != fakeThread || !strings.HasSuffix(f.continued[0][1], " 이 전한 말] 응 진행해") {
		t.Fatal("did not type into the saved thread", f.continued)
	}
	if !strings.HasPrefix(b.Excerpt, "릴스를 올렸어요") || strings.Contains(b.Excerpt, "abcdefgh") {
		t.Fatal("missing or unmasked excerpt", b.Excerpt)
	}
	if got := h.s.muse.jobs[b.Delivery].Seen; got != (seenCounts{Answers: 3, Media: 1}) {
		t.Fatal("read would return the earlier answer", got)
	}
	// Same text inside ten minutes is not typed again.
	h.now = h.now.Add(9 * time.Minute)
	d, status, fail := sendMuse(t, h, token, map[string]any{"text": "응 진행해", "task_id": a.Task})
	if fail != "" || !d.Duplicate || d.Delivery != b.Delivery || d.Task != a.Task || !strings.HasPrefix(status, "중복") || len(f.continued) != 1 || d.Excerpt == "" {
		t.Fatal(d, status, fail)
	}
	h.now = h.now.Add(2 * time.Minute)
	if d, _, fail := sendMuse(t, h, token, map[string]any{"text": "응 진행해"}); fail != "" || d.Duplicate || len(f.continued) != 2 {
		t.Fatal("a repeat after ten minutes must be sent", d, fail)
	}
	// Another client can neither continue nor probe the task.
	if _, _, fail := sendMuse(t, h, other, map[string]any{"text": "hi", "task_id": a.Task}); !strings.Contains(fail, "not_owner") {
		t.Fatal(fail)
	}
	if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "hi", "task_id": "task_missing"}); !strings.Contains(fail, "unknown_task") {
		t.Fatal(fail)
	}
	for _, bad := range []map[string]any{{"text": "hi", "thread": "fresh"}, {"text": "hi", "thread": "new", "task_id": a.Task}} {
		if _, _, fail := sendMuse(t, h, token, bad); fail == "" {
			t.Fatal("bad thread arguments accepted")
		}
	}
	if len(f.created) != 1 || len(f.continued) != 2 {
		t.Fatal("a refused send reached Muse")
	}
	// Only an explicit new starts another conversation, and it becomes the latest task.
	h.now = h.now.Add(time.Minute)
	n, _, fail := sendMuse(t, h, token, map[string]any{"text": "다른 일", "thread": "new"})
	if fail != "" || n.Thread != "new" || n.Task == a.Task || len(f.created) != 2 {
		t.Fatal(n, fail)
	}
	h.now = h.now.Add(time.Minute)
	if c, _, fail := sendMuse(t, h, token, map[string]any{"text": "이어서", "thread": "continue"}); fail != "" || c.Task != n.Task || f.continued[2][0] != otherThread {
		t.Fatal(c, fail)
	}
	h.now = h.now.Add(time.Minute)
	if c, _, fail := sendMuse(t, h, token, map[string]any{"text": "처음 일 이어서", "task_id": a.Task}); fail != "" || c.Task != a.Task || f.continued[3][0] != fakeThread {
		t.Fatal(c, fail)
	}
	raw, err := os.ReadFile(filepath.Join(h.dir, "tasks.json"))
	if err != nil || strings.Contains(string(raw), "이어서") || strings.Contains(string(raw), "릴스") || !strings.Contains(string(raw), `"last_delivery"`) {
		t.Fatal("missing or unsafe task index", string(raw))
	}
}

func TestContinueStopsInsteadOfOpeningAnotherConversation(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, _ := h.login(nil)
	a, _, fail := sendMuse(t, h, token, map[string]any{"text": "first"})
	if fail != "" {
		t.Fatal(fail)
	}
	h.now = h.now.Add(2 * time.Minute)
	for _, code := range []string{"thread_unavailable", "thread_mismatch", "busy"} {
		f.contErr = refusal(code)
		if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "second " + code}); !strings.Contains(fail, code) || !strings.Contains(fail, "not sent") || strings.Contains(fail, "delivery_failed") {
			t.Fatal(fail)
		}
		h.now = h.now.Add(2 * time.Minute)
	}
	// An uncertain failure is not a refusal and must not look retryable.
	f.contErr = errors.New("aside crashed")
	if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "third"}); !strings.Contains(fail, "delivery_failed") {
		t.Fatal(fail)
	}
	f.contErr = nil
	if len(f.created) != 1 || len(h.s.muse.tasks) != 1 || h.s.muse.tasks[a.Task].LastDelivery != a.Delivery {
		t.Fatal("a refused continue changed the task or opened a chat")
	}
	// Muse was seen generating the previous answer: refuse before the browser.
	h.s.muse.jobs[a.Delivery].sawBusy = h.now
	if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "fourth"}); !strings.HasPrefix(fail, "Error: busy") || len(f.continued) != 0 {
		t.Fatal(fail)
	}
	h.now = h.now.Add(time.Minute)
	if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "fourth"}); fail != "" || len(f.continued) != 1 {
		t.Fatal("a stale sighting must leave the decision to the browser", fail)
	}
}

func TestTasksSurviveRestartAndExpireAfterSevenDays(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, refresh := h.login(nil)
	path := filepath.Join(h.dir, "threads.json")
	if err := h.s.muse.resume(path, nil, h.now); err != nil {
		t.Fatal(err)
	}
	a, _, fail := sendMuse(t, h, token, map[string]any{"text": "first"})
	if fail != "" {
		t.Fatal(fail)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "tasks.json")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("public task index")
	}
	restart := func() {
		t.Helper()
		f.install(h)
		if err := h.s.muse.resume(path, nil, h.now); err != nil {
			t.Fatal(err)
		}
	}
	h.now = h.now.Add(taskLifetime - time.Hour)
	restart()
	renew := func() string {
		t.Helper()
		m := decode(t, h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}))
		refresh = m["refresh_token"].(string)
		return m["access_token"].(string)
	}
	if b, _, fail := sendMuse(t, h, renew(), map[string]any{"text": "second"}); fail != "" || b.Task != a.Task || b.Thread != "continued" {
		t.Fatal(b, fail)
	}
	h.now = h.now.Add(2 * time.Hour)
	restart()
	if _, _, fail := sendMuse(t, h, renew(), map[string]any{"text": "late", "task_id": a.Task}); !strings.Contains(fail, "unknown_task") {
		t.Fatal(fail)
	}
	if c, _, fail := sendMuse(t, h, renew(), map[string]any{"text": "late"}); fail != "" || c.Thread != "new" || c.Task == a.Task {
		t.Fatal(c, fail)
	}
	if err := os.WriteFile(filepath.Join(h.dir, "tasks.json"), []byte(`{"task_x":{"thread":"https://muse.ai/","owner":"c"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if h.s.muse.resume(path, nil, h.now) == nil {
		t.Fatal("accepted a task that is not a Muse thread")
	}
}

func TestSharedMuseBusyIsDefiniteRefusalForNewAndContinuedSend(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, _ := h.login(nil)
	if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "first", "thread": "new"}); fail != "" {
		t.Fatal(fail)
	}
	h.s.muse.chat = func(context.Context, string) (museReply, error) { return museReply{}, errMuseLockBusy }
	for _, mode := range []string{"new", "continue"} {
		f.contErr = errMuseLockBusy
		h.now = h.now.Add(time.Minute)
		if _, _, fail := sendMuse(t, h, token, map[string]any{"text": "second", "thread": mode}); !strings.Contains(fail, "busy") || !strings.Contains(fail, "다른 창구가 Muse 사용 중") || strings.Contains(fail, "delivery_failed") {
			t.Fatal(fail)
		}
	}
}

func TestReadReplyReportsSharedMuseBusyAndCanRetry(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	h.s.muse.read = func(context.Context, string, seenCounts) (museReply, error) { return museReply{}, errMuseLockBusy }
	token, _ := h.login(nil)
	r, _, fail := sendMuse(t, h, token, map[string]any{"text": "first", "thread": "new"})
	if fail != "" {
		t.Fatal(fail)
	}
	args := map[string]any{"id": r.Delivery}
	if got, failed := callMCP(t, h, token, "read_reply", args); failed || got != "pending" {
		t.Fatal(got)
	}
	for range 100 {
		if got, failed := callMCP(t, h, token, "read_reply", args); failed {
			if !strings.Contains(got, "busy") || !strings.Contains(got, "다른 창구가 Muse 사용 중") {
				t.Fatal(got)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no busy response")
}

// A read_reply without an ID while a continued message is still being typed
// must not hand back the previous delivery's answer as the latest one.
func TestNoArgumentReadDuringContinuedSendIsNotThePreviousAnswer(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, _ := h.login(nil)
	if err := h.s.muse.resume(filepath.Join(h.dir, "threads.json"), nil, h.now); err != nil {
		t.Fatal(err)
	}
	a, _, fail := sendMuse(t, h, token, map[string]any{"text": "첫 요청"})
	if fail != "" {
		t.Fatal(fail)
	}
	h.s.muse.mu.Lock()
	h.s.muse.jobs[a.Delivery].done = true
	h.s.muse.jobs[a.Delivery].reply = museReply{URL: fakeThread, Text: "이전 답"}
	h.s.muse.mu.Unlock()

	typing, release := make(chan struct{}), make(chan struct{})
	h.s.muse.cont = func(_ context.Context, thread, _ string) (museReply, error) {
		close(typing)
		<-release
		return museReply{URL: thread, Pending: true, Text: "이전 답", Answers: 1}, nil
	}
	h.now = h.now.Add(time.Minute)
	sent := make(chan sendResult, 1)
	go func() {
		b, _, _ := sendMuse(t, h, token, map[string]any{"text": "두 번째 요청"})
		sent <- b
	}()
	<-typing
	got, failed := toolText(t, h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply"}}`))
	close(release)
	b := <-sent
	if b.Thread != "continued" {
		t.Fatal("second send did not continue", b)
	}
	if !failed && strings.Contains(got, "이전 답") {
		t.Fatalf("read_reply returned the previous answer while the new message was being typed: %q", got)
	}
	if got, _ := toolText(t, h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply"}}`)); strings.Contains(got, "이전 답") {
		t.Fatalf("read_reply after delivery returned the previous answer: %q", got)
	}
}

// A pending read says what it is waiting for and when it gives up, and an
// unanswered delivery ends as expired instead of pending forever.
func TestPendingReadShowsStateAndExpires(t *testing.T) {
	h := newHarness(t)
	f := &fakeMuse{}
	f.install(h)
	token, _ := h.login(nil)
	a, _, fail := sendMuse(t, h, token, map[string]any{"text": "요청"})
	if fail != "" {
		t.Fatal(fail)
	}
	rec := h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply"}}`)
	content := decode(t, rec)["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 || content[0].(map[string]any)["text"] != "pending" {
		t.Fatalf("unexpected pending result: %s", rec.Body.String())
	}
	var st pendingStatus
	if err := json.Unmarshal([]byte(content[1].(map[string]any)["text"].(string)), &st); err != nil || st.State == "" || st.DeliveredAt == "" || st.ExpiresAt == "" {
		t.Fatalf("pending status lacks state or times: %s", rec.Body.String())
	}
	// Move the delivery's hour into the past; access tokens stay valid.
	h.s.muse.mu.Lock()
	h.s.muse.jobs[a.Delivery].Expires = h.now.Add(-time.Minute)
	h.s.muse.mu.Unlock()
	got, failed := callMCP(t, h, token, "read_reply", map[string]any{"id": a.Delivery})
	if !failed || !strings.Contains(got, "expired") {
		t.Fatalf("an unanswered delivery past its hour must say expired, got %q", got)
	}
	h.s.muse.mu.Lock()
	h.s.muse.jobs[a.Delivery].Expires = h.now.Add(-expiredGrace)
	h.s.muse.mu.Unlock()
	if got, failed := callMCP(t, h, token, "read_reply", map[string]any{"id": a.Delivery}); !failed || !strings.Contains(got, "unknown or expired") {
		t.Fatalf("expired delivery should be forgotten after the grace period, got %q", got)
	}
}

// pageReader reads a fake Muse page the way muse.js does: only answers after
// seen.Answers (and before seen.Until when bounded), the last one wins.
func pageReader(page *[]string, mu *sync.Mutex) museRead {
	return func(_ context.Context, thread string, seen seenCounts) (museReply, error) {
		mu.Lock()
		defer mu.Unlock()
		end := len(*page)
		if seen.Bounded && seen.Until < end {
			end = seen.Until
		}
		if seen.Answers >= end {
			return museReply{URL: thread, Pending: true}, nil
		}
		return museReply{URL: thread, Text: (*page)[end-1]}, nil
	}
}

// Explicit IDs in one continued conversation: each delivery gets only its own
// answer, neither the one before it nor one to a later request.
func TestExplicitReadsInOneConversationGetTheirOwnAnswer(t *testing.T) {
	h := newHarness(t)
	var mu sync.Mutex
	page := []string{"옛 답"}
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	h.s.muse.cont = func(_ context.Context, thread, _ string) (museReply, error) {
		mu.Lock()
		defer mu.Unlock()
		return museReply{URL: thread, Pending: true, Text: page[len(page)-1], Answers: len(page)}, nil
	}
	h.s.muse.read = pageReader(&page, &mu)
	token, _ := h.login(nil)
	if err := h.s.muse.resume(filepath.Join(h.dir, "threads.json"), pageReader(&page, &mu), h.now); err != nil {
		t.Fatal(err)
	}
	first, _, fail := sendMuse(t, h, token, map[string]any{"text": "처음"})
	if fail != "" {
		t.Fatal(fail)
	}
	h.s.muse.mu.Lock()
	h.s.muse.jobs[first.Delivery].done, h.s.muse.jobs[first.Delivery].reply = true, museReply{URL: fakeThread, Text: "옛 답"}
	h.s.muse.mu.Unlock()
	h.now = h.now.Add(time.Minute)
	a, _, fail := sendMuse(t, h, token, map[string]any{"text": "A 요청"})
	if fail != "" {
		t.Fatal(fail)
	}
	mu.Lock()
	page = append(page, "A 답")
	mu.Unlock()
	h.now = h.now.Add(time.Minute)
	b, _, fail := sendMuse(t, h, token, map[string]any{"text": "B 요청"})
	if fail != "" || b.Task != a.Task {
		t.Fatal(fail, b)
	}
	mu.Lock()
	page = append(page, "B 답")
	mu.Unlock()
	for id, want := range map[string]string{a.Delivery: "A 답", b.Delivery: "B 답"} {
		var got string
		for range 200 {
			out, failed := callMCP(t, h, token, "read_reply", map[string]any{"id": id})
			if failed {
				t.Fatal(out)
			}
			if out != "pending" {
				got = out
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if got != want {
			t.Errorf("read_reply %s = %q, want %q", id, got, want)
		}
	}
}

// A read that cannot reach Muse is reported as read_unavailable, not as an
// ordinary pending answer.
func TestReadFailureIsNotPlainPending(t *testing.T) {
	h := newHarness(t)
	h.s.useMuse(func(context.Context, string) (museReply, error) {
		return museReply{URL: fakeThread, Pending: true}, nil
	})
	h.s.muse.read = func(context.Context, string, seenCounts) (museReply, error) {
		return museReply{}, errors.New("aside failed")
	}
	token, _ := h.login(nil)
	r, _, fail := sendMuse(t, h, token, map[string]any{"text": "요청", "thread": "new"})
	if fail != "" {
		t.Fatal(fail)
	}
	for range 200 {
		rec := h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply","arguments":{"id":"`+r.Delivery+`"}}}`)
		if strings.Contains(rec.Body.String(), `read_unavailable`) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("read failure never surfaced as read_unavailable")
}
