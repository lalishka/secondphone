package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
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
		select {
		case <-finish:
			return museReply{URL: fakeThread, Text: "받았음"}, nil
		case <-ctx.Done():
			return museReply{}, ctx.Err()
		}
	})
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
		if failed {
			t.Fatal(id)
		}
		for poll := range 50 {
			out, failed := callMCP(t, h, token, "read_reply", map[string]any{"id": id})
			if failed {
				if !strings.Contains(out, "delivery_failed") || strings.Contains(out, "private") {
					t.Fatal(out)
				}
				break
			}
			time.Sleep(time.Millisecond)
			if out != "pending" || poll == 49 {
				t.Fatal(out)
			}
		}
	}
}
