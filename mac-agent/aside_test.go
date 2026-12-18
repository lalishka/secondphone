package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAsideReplKeepsTextOffCommandLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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
	t.Setenv("HOME", t.TempDir())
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
	if _, err := read(context.Background(), fakeThread+"?redirect=evil", seenCounts{}); err == nil {
		t.Fatal("accepted bad URL")
	}
	r, err := read(context.Background(), fakeThread, seenCounts{})
	if err != nil || !r.Pending || r.URL != fakeThread {
		t.Fatal("lost pending thread", err)
	}
}

func TestAsideContinueKeepsTextOffCommandLineAndReportsRefusals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(t.TempDir(), "aside")
	ok, _ := json.Marshal(museReply{URL: fakeThread, Pending: true, Text: "이전 답", Answers: 2, Media: 1})
	script := `#!/bin/sh
[ "$1" = repl ] || exit 1
case "$*" in *"--secret message=-"*"const continueURL = \"` + fakeThread + `\";"*) ;; *) exit 2;; esac
case "$*" in *"private"*) exit 3;; esac
if [ "$(cat)" = private ]; then out=` + base64.StdEncoding.EncodeToString(ok) + `; else out=` + base64.StdEncoding.EncodeToString([]byte(`{"Error":"thread_unavailable"}`)) + `; fi
printf '%s\n' '{"run":{"content":[{"text":"MUSE:'"$out"'"}]}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	send := asideContinue(bin, "u0:personal")
	if _, err := send(context.Background(), "https://muse.ai/", "private"); err == nil {
		t.Fatal("accepted an address that is not a thread")
	}
	r, err := send(context.Background(), fakeThread, "private")
	if err != nil || r.URL != fakeThread || r.Answers != 2 || r.Media != 1 || r.Text != "이전 답" {
		t.Fatalf("reply=%v err=%v", r, err)
	}
	if _, err := send(context.Background(), fakeThread, "gone"); err != refusal("thread_unavailable") {
		t.Fatal("lost the refusal", err)
	}
	if _, err := parseAside([]byte(`{"run":{"content":[{"text":"MUSE:` + base64.StdEncoding.EncodeToString([]byte(`{"Error":"other","URL":"`+fakeThread+`","Pending":true}`)) + `"}]}}`)); err == nil {
		t.Fatal("accepted an unknown error")
	}
}

func TestAsideUsesSharedMuseLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".local/state/orca-tools/phone-desk/muse.lock")
	bin := filepath.Join(home, "aside")
	result, _ := json.Marshal(museReply{URL: fakeThread, Text: "받았음"})
	script := `#!/bin/sh
set -eu
[ -d "$HOME/.local/state/orca-tools/phone-desk/muse.lock" ]
case "$(cat "$HOME/.local/state/orca-tools/phone-desk/muse.lock/owner")" in mac-agent\ pid=*\ delivery=msg_test\ at=*) ;; *) exit 1;; esac
printf '%s\n' '{"run":{"content":[{"text":"MUSE:` + base64.StdEncoding.EncodeToString(result) + `"}]}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	calls := []func(context.Context) (museReply, error){
		func(ctx context.Context) (museReply, error) { return asideChat(bin, "u0:personal")(ctx, "hello") },
		func(ctx context.Context) (museReply, error) {
			return asideRead(bin, "u0:personal")(ctx, fakeThread, seenCounts{})
		},
		func(ctx context.Context) (museReply, error) {
			return asideContinue(bin, "u0:personal")(ctx, fakeThread, "hello")
		},
	}
	for i, call := range calls {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		ownerPath := filepath.Join(path, "owner")
		owner := []byte("phone-desk pid=123 at=2000-01-01T00:00:00Z")
		if err := os.WriteFile(ownerPath, owner, 0600); err != nil {
			t.Fatal(err)
		}
		wait, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		_, err := call(wait)
		cancel()
		if !errors.Is(err, errMuseLockBusy) {
			t.Fatalf("call %d did not refuse: %v", i, err)
		}
		if actual, err := os.ReadFile(ownerPath); err != nil || string(actual) != string(owner) {
			t.Fatal("foreign lock changed", err)
		}
		if err := os.Remove(ownerPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}

		ctx := context.WithValue(context.Background(), museDeliveryKey{}, "msg_test")
		if _, err := call(ctx); err != nil {
			t.Fatalf("call %d did not hold shared lock: %v", i, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("call %d left lock: %v", i, err)
		}
	}
}
