package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPane = "term_12345678-1234-1234-1234-123456789abc"
const testBot = "orca_session_id:12345678-1234-1234-1234-123456789def"
const testMail = testPane + "/" + testBot + "/msg_abcdef123456"

func TestOrunaAndMuseUseSeparateRoutes(t *testing.T) {
	h := newHarness(t)
	token, _ := h.login(nil)
	h.s.st.Clients[h.client].Name = "ChatGPT"
	other, _ := h.login(nil)
	h.s.useMuse(func(context.Context, string) (museReply, error) { return museReply{URL: fakeThread}, nil })
	m := h.s.muse
	path := filepath.Join(h.dir, "threads.json")
	if err := m.resume(path, nil, h.now); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, bad := callMCP(t, h, token, "send", map[string]any{"to": "muse", "text": "hi"}); bad {
			t.Fatal("muse")
		}
	}
	if _, bad := callMCP(t, h, token, "send", map[string]any{"to": "오루나", "text": "hi"}); !bad {
		t.Fatal("not opted in")
	}
	var got string
	finish := make(chan struct{})
	read := func(ctx context.Context, ref string) (museReply, error) {
		if ref != testMail {
			panic("wrong route")
		}
		select {
		case <-finish:
			return museReply{URL: ref, Text: "받았음"}, nil
		case <-ctx.Done():
			return museReply{}, ctx.Err()
		}
	}
	h.s.enableOruna(func(_ context.Context, message string) (museReply, error) {
		got = message
		return museReply{URL: testMail}, nil
	}, read)
	if list := h.rpc(token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); !strings.Contains(list.Body.String(), "오루나") {
		t.Fatal("destination missing")
	}
	id, bad := callMCP(t, h, token, "send", map[string]any{"to": "오루나", "text": "테스트입니다. 받았음 이라고만 답해 주세요"})
	if bad || got != "[Dot 이 전한 말] 테스트입니다. 받았음 이라고만 답해 주세요" {
		t.Fatal("wrong forwarding", bad)
	}
	h.s.useMuse(nil)
	h.s.enableOruna(nil, read)
	if err := h.s.muse.resume(path, nil, h.now); err != nil {
		t.Fatal(err)
	}
	if _, bad := callMCP(t, h, other, "read_reply", map[string]any{"id": id}); !bad {
		t.Fatal("other client got reply")
	}
	if _, bad := callMCP(t, h, token, "read_reply", map[string]any{"to": "muse", "id": id}); !bad {
		t.Fatal("other bot got reply")
	}
	start := time.Now()
	if out, bad := callMCP(t, h, token, "read_reply", map[string]any{"to": "오루나"}); bad || out != "pending" || time.Since(start) > time.Second {
		t.Fatal("poll blocked", out)
	}
	close(finish)
	for range 100 {
		if out, bad := callMCP(t, h, token, "read_reply", map[string]any{"id": id}); !bad && out == "받았음" {
			if out, bad := callMCP(t, h, token, "read_reply", map[string]any{"to": "muse"}); bad || out != "pending" {
				t.Fatal("crossed replies")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no reply")
}

func TestOrunaCorrelatesOnlyActualBotAnswers(t *testing.T) {
	sent := orcaMessage{ID: "msg_abcdef123456", From: testPane, To: testBot}
	if sent.reference() != testMail {
		t.Fatal("invalid ref")
	}
	if (orcaMessage{ID: "msg_wrong/other", From: testPane, To: testBot}).reference() != "" {
		t.Fatal("malformed ref")
	}
	good := orcaMessage{Thread: sent.ID, From: sent.To, To: sent.From, Body: "받았음", Sequence: 4}
	for _, field := range []string{"from", "to", "thread"} {
		wrong := good
		switch field {
		case "from":
			wrong.From = "other"
		case "to":
			wrong.To = "other"
		case "thread":
			wrong.Thread = "wrong"
		}
		if reply := orcaAnswer(testMail, []orcaMessage{wrong}); !reply.Pending || reply.Text != "" {
			t.Fatal(field)
		}
	}
	old := good
	old.Sequence = 2
	old.Body = "작업 중"
	if reply := orcaAnswer(testMail, []orcaMessage{good, old}); reply.Pending || reply.Text != "받았음" || reply.URL != testMail {
		t.Fatal("missing latest answer")
	}
}

const testRun = "run_0123456789ab"
const testRunMail = "run:" + testRun + "/" + testBot + "/msg_abcdef123456"

// fakeOrca acts like the Orca CLI. The runtime is up only while $dir/up
// exists. A send with $dir/failonce present is taken by Orca but reports an
// error, as when the reply is lost; a retry with the same request replays.
func fakeOrca(t *testing.T) (dir, cli string) {
	dir = t.TempDir()
	cli = filepath.Join(dir, "orca")
	script := `#!/bin/sh
set -eu
d=$(dirname "$0")
case "$1 ${2-}" in
 "status --json")
   test -f "$d/up" || exit 1
   echo '{"ok":true,"result":{"runtime":{"reachable":true}}}'
   ;;
 "orchestration send")
   test -f "$d/up" || exit 1
   echo "$*" >> "$d/sends"
   cat > "$d/input"
   if test -f "$d/failonce"; then rm "$d/failonce"; exit 1; fi
   echo '{"ok":true,"result":{"message":{"id":"msg_abcdef123456","from_handle":"'"$4"'","to_handle":"` + testBot + `"}}}'
   ;;
 "orchestration run-show")
   test -f "$d/up" || exit 1
   if test -f "$d/lost" && grep -qx "$4" "$d/lost"; then
     echo '{"ok":false,"error":{"code":"run_not_found"}}'; exit 1
   fi
   echo '{"ok":true,"result":{"runId":"'"$4"'"}}'
   ;;
 "orchestration inbox")
   test "$*" = "orchestration inbox --terminal run:` + testRun + ` --limit 200 --full --json"
   echo '{"ok":true,"result":{"messages":[{"thread_id":"msg_abcdef123456","from_handle":"` + testBot + `","to_handle":"run:` + testRun + `","sequence":42,"body":"받았음"}]}}'
   ;;
 "terminal create")
   echo "$*" >> "$d/terminals"
   if test -f "$d/newrun"; then cat "$d/newrun" > "$FAKE_STATE/oruna-mailbox"; else printf '` + testRun + `\n' > "$FAKE_STATE/oruna-mailbox"; fi
   echo '{"ok":true,"result":{"terminal":{"handle":"` + testPane + `"}}}'
   ;;
 "terminal close")
   echo "$*" >> "$d/closed"
   echo '{"ok":true,"result":{}}'
   ;;
 *) exit 1;;
esac`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return dir, cli
}

func startBridge(t *testing.T, cli, state string) (*orcaBridge, context.CancelFunc) {
	b := newOrcaBridge(cli, state, state)
	b.minWait, b.maxWait = 10*time.Millisecond, 40*time.Millisecond
	if err := b.load(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return b, cancel
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestOrunaWaitsForOrcaThenDelivers(t *testing.T) {
	dir, cli := fakeOrca(t)
	state := t.TempDir()
	os.WriteFile(filepath.Join(state, "oruna-mailbox"), []byte(testRun+"\n"), 0600)
	b, _ := startBridge(t, cli, state)
	ctx := context.Background()
	text := "[Dot 이 전한 말] hello $() --to bot:other\n' *"
	receipt, err := b.send(ctx, text)
	if err != nil || !receipt.Pending || !orcaRef.MatchString(receipt.URL) || !strings.HasPrefix(receipt.URL, "queued:") {
		t.Fatal("not queued", receipt, err)
	}
	eventually(t, "status not written", func() bool {
		return strings.Contains(statusLine(state, time.Now()), "끊김") && strings.Contains(statusLine(state, time.Now()), "대기 1건")
	})
	if reply, err := b.read(ctx, receipt.URL); err != nil || !reply.Pending || reply.URL != receipt.URL {
		t.Fatal("queued read", reply, err)
	}
	os.WriteFile(filepath.Join(dir, "up"), nil, 0600)
	b.kick()
	eventually(t, "not delivered after Orca came back", func() bool {
		reply, err := b.read(ctx, receipt.URL)
		return err == nil && reply.Text == "받았음" && reply.URL == receipt.URL
	})
	sends, _ := os.ReadFile(filepath.Join(dir, "sends"))
	if strings.Count(string(sends), "\n") != 1 || !strings.HasPrefix(string(sends), "orchestration send --from run:"+testRun+" --to bot:오루나 --type handoff --subject "+orunaSubject+" --retry-request ") {
		t.Fatal("wrong command", string(sends))
	}
	if input, _ := os.ReadFile(filepath.Join(dir, "input")); string(input) != text {
		t.Fatal("lost stdin")
	}
	if line := statusLine(state, time.Now()); !strings.Contains(line, "연결됨") || !strings.Contains(line, "대기 0건") || strings.Contains(line, "마지막 전달 없음") {
		t.Fatal(line)
	}
	if raw, _ := os.ReadFile(filepath.Join(state, "oruna-outbox.json")); strings.Contains(string(raw), "hello") {
		t.Fatal("delivered text kept on disk")
	}
	if _, err := b.read(ctx, "--terminal other"); err == nil {
		t.Fatal("unsafe ref")
	}
	if _, err := b.send(ctx, " "); err == nil {
		t.Fatal("empty message")
	}
}

func TestOrunaQueueSurvivesRestartAndRetriesWithSameRequest(t *testing.T) {
	dir, cli := fakeOrca(t)
	state := t.TempDir()
	os.WriteFile(filepath.Join(state, "oruna-mailbox"), []byte(testRun+"\n"), 0600)
	first := newOrcaBridge(cli, state, state)
	receipt, err := first.send(context.Background(), "[Dot 이 전한 말] 재시작 시험")
	if err != nil {
		t.Fatal(err)
	}
	// The agent stops before delivering. Orca then takes the first attempt
	// but the answer is lost, so the queue must retry with the same request.
	os.WriteFile(filepath.Join(dir, "up"), nil, 0600)
	os.WriteFile(filepath.Join(dir, "failonce"), nil, 0600)
	b, _ := startBridge(t, cli, state)
	eventually(t, "not delivered after restart", func() bool {
		reply, err := b.read(context.Background(), receipt.URL)
		return err == nil && reply.Text == "받았음"
	})
	sends, _ := os.ReadFile(filepath.Join(dir, "sends"))
	lines := strings.Split(strings.TrimSpace(string(sends)), "\n")
	if len(lines) != 2 || lines[0] != lines[1] {
		t.Fatal("retry must repeat the same request", lines)
	}
	time.Sleep(100 * time.Millisecond)
	if sends2, _ := os.ReadFile(filepath.Join(dir, "sends")); string(sends2) != string(sends) {
		t.Fatal("sent again after delivery")
	}
}

func TestOrunaCreatesMailboxOnceAndClosesItsPane(t *testing.T) {
	dir, cli := fakeOrca(t)
	state := t.TempDir()
	t.Setenv("FAKE_STATE", state)
	os.WriteFile(filepath.Join(dir, "up"), nil, 0600)
	b, _ := startBridge(t, cli, state)
	receipt, _ := b.send(context.Background(), "[Dot 이 전한 말] 우편함")
	eventually(t, "no delivery", func() bool { return b.refOf(receipt.URL) == testRunMail })
	terminals, _ := os.ReadFile(filepath.Join(dir, "terminals"))
	closed, _ := os.ReadFile(filepath.Join(dir, "closed"))
	if strings.Count(string(terminals), "\n") != 1 || !strings.Contains(string(terminals), "-orca-mailbox -state") || strings.Contains(string(terminals), "우편함\n") {
		t.Fatal("mailbox pane", string(terminals))
	}
	if string(closed) != "terminal close --terminal "+testPane+" --json\n" {
		t.Fatal("pane left open", string(closed))
	}
}

func TestOrunaStatusLine(t *testing.T) {
	state := t.TempDir()
	if line := statusLine(state, time.Now()); !strings.Contains(line, "상태 없음") {
		t.Fatal(line)
	}
	b := newOrcaBridge("/bin/false", state, "")
	b.mu.Lock()
	b.writeStatusLocked(time.Now().Add(-time.Hour))
	b.mu.Unlock()
	if line := statusLine(state, time.Now()); !strings.Contains(line, "응답 없음") {
		t.Fatal(line)
	}
}

func TestMakeMailboxNeedsOrcaTerminal(t *testing.T) {
	t.Setenv("ORCA_TERMINAL_HANDLE", "")
	if err := makeMailbox("/bin/false", t.TempDir()); err == nil {
		t.Fatal("outside Orca")
	}
}

func TestOrcaOptions(t *testing.T) {
	base := []string{"-domain", "example.org", "-account", "u0:profile", "-aside", "/bin/echo"}
	for _, extra := range [][]string{{"-orca", "/bin/echo"}, {"-orca-workspace", "/tmp"}, {"-orca", "relative", "-orca-workspace", "/tmp"}, {"-orca-mailbox"}} {
		if _, err := parseConfig(append(base, extra...)); err == nil {
			t.Fatal("invalid config", extra)
		}
	}
	if _, err := parseConfig([]string{"-orca-mailbox", "-orca", "/bin/echo"}); err != nil {
		t.Fatal("mailbox mode", err)
	}
}

func TestOrunaRecreatesLostMailboxAndKeepsQueue(t *testing.T) {
	dir, cli := fakeOrca(t)
	state := t.TempDir()
	t.Setenv("FAKE_STATE", state)
	const newRun = "run_ba9876543210"
	os.WriteFile(filepath.Join(state, "oruna-mailbox"), []byte(testRun+"\n"), 0600)
	os.WriteFile(filepath.Join(dir, "lost"), []byte(testRun+"\n"), 0600)
	os.WriteFile(filepath.Join(dir, "newrun"), []byte(newRun+"\n"), 0600)
	first := newOrcaBridge(cli, state, state)
	if err := first.load(); err != nil {
		t.Fatal(err)
	}
	receipt, err := first.send(context.Background(), "[Dot 이 전한 말] 우편함이 사라진 뒤")
	if err != nil {
		t.Fatal(err)
	}
	// An attempt on the old mailbox: its request ID must not be reused,
	// or Orca could replay a message from the mailbox that is gone.
	first.mu.Lock()
	first.outbox[0].Attempts = 1
	oldRequest := first.outbox[0].Request
	first.saveLocked(time.Now())
	first.mu.Unlock()
	os.WriteFile(filepath.Join(dir, "up"), nil, 0600)
	b, _ := startBridge(t, cli, state)
	eventually(t, "not delivered through the new mailbox", func() bool {
		return b.refOf(receipt.URL) == "run:"+newRun+"/"+testBot+"/msg_abcdef123456"
	})
	if raw, _ := os.ReadFile(filepath.Join(state, "oruna-mailbox")); strings.TrimSpace(string(raw)) != newRun {
		t.Fatal("mailbox not replaced", string(raw))
	}
	sends, _ := os.ReadFile(filepath.Join(dir, "sends"))
	if strings.Count(string(sends), "\n") != 1 || !strings.Contains(string(sends), "--from run:"+newRun) || strings.Contains(string(sends), oldRequest) {
		t.Fatal("wrong send", string(sends))
	}
	if terminals, _ := os.ReadFile(filepath.Join(dir, "terminals")); strings.Count(string(terminals), "\n") != 1 {
		t.Fatal("mailbox pane count", string(terminals))
	}
}
