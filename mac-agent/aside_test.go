package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAsideReplKeepsTextOffCommandLine(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "aside")
	result, _ := json.Marshal(museReply{URL: fakeThread, Text: "받았음"})
	script := `#!/bin/sh
set -eu
[ "$1" = repl ] && [ "$2" = --host ] && [ "$3" = local ] || exit 1
case "$*" in *"u0:personal"*"--secret message=-"*) ;; *) exit 2;; esac
case "$*" in *"private"*) exit 3;; esac
[ "$(cat)" = "private" ] || exit 4
printf '%s\n' '{"run":{"content":[{"type":"text","text":"opening\nMUSE:` + base64.StdEncoding.EncodeToString(result) + `\nclosed"}]}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := asideChat(bin, "u0:personal")(context.Background(), "private")
	if err != nil || got.URL != fakeThread || got.Text != "받았음" {
		t.Fatalf("reply=%v err=%v", got, err)
	}
}

func TestAsideRejectsBadOutput(t *testing.T) {
	for _, raw := range []string{"", "MUSE:broken", `{"run":{"content":[{"text":"MUSE:e30="}]}}`} {
		if _, err := parseAside([]byte(raw)); err == nil {
			t.Error("invalid reply accepted")
		}
	}
}

func TestAsideResumeOnlyAcceptsExactThread(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "aside")
	b, _ := json.Marshal(museReply{URL: fakeThread, Pending: true})
	script := `#!/bin/sh
[ "$1" = repl ] || exit 1
case "$*" in *"--secret"*) exit 2;; esac
case "$(cat)" in *"` + fakeThread + `"*) ;; *) exit 3;; esac
printf '%s\n' '{"run":{"content":[{"text":"MUSE:` + base64.StdEncoding.EncodeToString(b) + `"}]}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	read := asideRead(bin, "u0:personal")
	if _, err := read(context.Background(), fakeThread+"?redirect=evil"); err == nil {
		t.Fatal("accepted bad URL")
	}
	r, err := read(context.Background(), fakeThread)
	if err != nil || !r.Pending || r.URL != fakeThread {
		t.Fatal("lost pending thread", err)
	}
}
