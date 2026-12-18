package main

import (
	"context"
	"net"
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

func TestOrcaCLIUsesOnlyFixedDestinationAndStdin(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "orca")
	script := `#!/bin/sh
set -eu
case "$2" in
 send)
   test "$*" = "orchestration send --to bot:오루나 --type handoff --subject 오루나에게 전달한 요청입니다. 이 메일에 결과를 답해 주세요. --body-file - --json --full"
   cat > "$0.input"
   echo '{"ok":true,"result":{"message":{"id":"msg_abcdef123456","from_handle":"` + testPane + `","to_handle":"` + testBot + `"}}}'
   ;;
 inbox)
   test "$*" = "orchestration inbox --terminal ` + testPane + ` --limit 200 --full --json"
   echo '{"ok":true,"result":{"messages":[{"thread_id":"msg_abcdef123456","from_handle":"` + testBot + `","to_handle":"` + testPane + `","sequence":42,"body":"받았음"}]}}'
   ;;
 *) exit 1;;
esac`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	b := &orcaBridge{cli: cli, state: dir}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	text := "[Dot 이 전한 말] hello $() --to bot:other\n' *"
	res, err := b.post(ctx, testPane, text)
	if err != nil || res != testMail {
		t.Fatal("post", err)
	}
	input, err := os.ReadFile(cli + ".input")
	if err != nil || string(input) != text {
		t.Fatal("lost stdin")
	}
	if _, err := b.post(ctx, "", text); err == nil {
		t.Fatal("no terminal accepted")
	}
	if _, err := b.post(ctx, testPane, ""); err == nil {
		t.Fatal("empty message")
	}
	if _, err := b.read(ctx, "--terminal other"); err == nil {
		t.Fatal("unsafe ref")
	}
	if reply, err := b.read(ctx, res); err != nil || reply.Text != "받았음" {
		t.Fatal("read", err)
	}
}

func TestOrcaBridgeSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "mac-")
	if err != nil {
		t.Fatal(err)
	}
	b := &orcaBridge{state: dir}
	ln, err := net.Listen("unix", b.socket())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	text := "[Dot 이 전한 말] test"
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		b.serveConn(c, func(_ context.Context, body string) (string, error) {
			if text != body {
				t.Error("message changed")
			}
			return testMail, nil
		})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reply, err := b.send(ctx, text)
	if err != nil || reply.URL != testMail {
		t.Fatal("socket", err)
	}
}

func TestOrcaOptions(t *testing.T) {
	base := []string{"-domain", "example.org", "-account", "u0:profile", "-aside", "/bin/echo"}
	for _, extra := range [][]string{{"-orca", "/bin/echo"}, {"-orca-workspace", "/tmp"}, {"-orca", "relative", "-orca-workspace", "/tmp"}, {"-orca-bridge"}} {
		if _, err := parseConfig(append(base, extra...)); err == nil {
			t.Fatal("invalid config", extra)
		}
	}
}
