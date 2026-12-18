package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMediaLinkOneFileReadOnlyAndExpiring(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.s.media = &mediaStore{dir: dir, base: h.s.base, key: bytes.Repeat([]byte{8}, 32)}
	raw, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/alYAAAAASUVORK5CYII=")
	link, err := h.s.media.save(raw, h.now)
	if err != nil || !strings.HasPrefix(link, h.s.base+"/media/") {
		t.Fatal("no URL", err)
	}
	get := func(method, url string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, nil)
		r.Header.Set("Range", "bytes=0-5")
		w := httptest.NewRecorder()
		h.s.ServeHTTP(w, r)
		return w
	}
	if w := get("GET", link); w.Code != 206 || !bytes.Equal(w.Body.Bytes(), raw[:6]) || w.Header().Get("Content-Type") != "image/png" {
		t.Fatal("range failed", w.Code)
	}
	if w := get("GET", link); strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("a sandboxed opaque origin cannot play self-hosted media")
	}
	if w := get("HEAD", link); w.Code != 206 || w.Body.Len() != 0 {
		t.Fatal("HEAD failed")
	}
	if w := get("POST", link); w.Code != 405 {
		t.Fatal("accepted write")
	}
	for _, bad := range []string{link + "x", strings.Replace(link, ".png", ".mp4", 1), strings.Replace(link, "/media/", "/media/../", 1), h.s.base + "/media/unknown"} {
		if w := get("GET", bad); w.Code != 404 {
			t.Error("accepted tampered URL")
		}
	}
	if _, err := h.s.media.save([]byte("<html>"), h.now); err == nil {
		t.Fatal("served active content")
	}
	h.s.useMuse(nil)
	token, _ := h.login(nil)
	h.s.muse.jobs["msg_image"] = &delivery{threadRef: threadRef{Owner: h.client, Expires: h.now.Add(time.Hour)}, done: true, reply: museReply{Text: "image\n" + link}}
	rec := h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_reply"}}`)
	if !strings.Contains(rec.Body.String(), `"type":"image"`) || !strings.Contains(rec.Body.String(), "image/png") {
		t.Fatal("missing image block")
	}
	h.now = h.now.Add(24 * time.Hour)
	if w := get("GET", link); w.Code != 404 {
		t.Fatal("expired link")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("local file lost")
	}
	name := filepath.Join(dir, files[0].Name())
	if fi, err := os.Stat(name); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
	h.now = h.now.Add(-time.Hour)
	if err := os.WriteFile(name, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := get("GET", link); w.Code != 404 {
		t.Fatal("served a different file")
	}
}

func TestReadReplyDeliversFileWithoutLeakingItInAudit(t *testing.T) {
	h := newHarness(t)
	h.s.media = &mediaStore{dir: h.dir, base: h.s.base, key: bytes.Repeat([]byte{7}, 32)}
	h.s.useMuse(nil)
	token, _ := h.login(nil)
	m := h.s.muse
	m.jobs["msg_photo"] = &delivery{threadRef: threadRef{Owner: h.client, URL: fakeThread, Expires: h.now.Add(time.Hour)}}
	m.read = func(context.Context, string, seenCounts) (museReply, error) {
		return museReply{URL: fakeThread, Text: "완성", Files: [][]byte{[]byte("\x89PNG\r\n\x1a\nimage")}}, nil
	}
	for range 40 {
		out, failed := callMCP(t, h, token, "read_reply", nil)
		if failed {
			t.Fatal("failed read")
		}
		if out != "pending" {
			if !strings.Contains(out, "완성") || !strings.Contains(out, h.s.base+"/media/") {
				t.Fatal("no media link")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no result")
}
