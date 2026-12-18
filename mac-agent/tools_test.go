package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func writeConfig(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tools.json")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

const echoConfig = `{"tools":[{"name":"say","description":"d","mode":"write",
 "argv":["/bin/echo","--","note: {text}","{hint}"],
 "args":[{"name":"text","required":true,"maxLength":20},{"name":"hint"}]}]}`

func TestLoadToolsMissingFileIsEmpty(t *testing.T) {
	tools, err := loadTools(filepath.Join(t.TempDir(), "none.json"))
	if err != nil || len(tools) != 0 {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
}

func TestLoadToolsRejectsUnsafeConfig(t *testing.T) {
	cases := map[string]string{
		"relative command":     `{"tools":[{"name":"a","mode":"read","argv":["echo"]}]}`,
		"placeholder command":  `{"tools":[{"name":"a","mode":"read","argv":["/bin/{x}"],"args":[{"name":"x"}]}]}`,
		"undeclared arg":       `{"tools":[{"name":"a","mode":"read","argv":["/bin/echo","{x}"]}]}`,
		"bad mode":             `{"tools":[{"name":"a","mode":"admin","argv":["/bin/echo"]}]}`,
		"bad name":             `{"tools":[{"name":"A b","mode":"read","argv":["/bin/echo"]}]}`,
		"duplicate":            `{"tools":[{"name":"a","mode":"read","argv":["/bin/echo"]},{"name":"a","mode":"read","argv":["/bin/echo"]}]}`,
		"empty argv":           `{"tools":[{"name":"a","mode":"read","argv":[]}]}`,
		"unknown field":        `{"tools":[{"name":"a","mode":"read","argv":["/bin/echo"],"shell":"sh -c"}]}`,
		"unused arg":           `{"tools":[{"name":"a","mode":"read","argv":["/bin/echo"],"args":[{"name":"x"}]}]}`,
		"shell as the command": `{"tools":[{"name":"a","mode":"read","argv":["/bin/sh","-c","{x}"],"args":[{"name":"x"}]}]}`,
	}
	for name, body := range cases {
		if _, err := loadTools(writeConfig(t, body, 0o600)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := loadTools(writeConfig(t, echoConfig, 0o666)); err == nil {
		t.Error("world-writable config accepted")
	}
	if _, err := loadTools(writeConfig(t, echoConfig, 0o600)); err != nil {
		t.Errorf("good config rejected: %v", err)
	}
}

func mustTool(t *testing.T) Tool {
	t.Helper()
	tools, err := loadTools(writeConfig(t, echoConfig, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	return tools[0]
}

func TestBuildArgvKeepsEachValueInOneFixedSlot(t *testing.T) {
	tool := mustTool(t)
	evil := `a b"; $(id) {hint}`
	argv, err := tool.buildArgv(map[string]any{"text": evil})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/echo", "--", "note: " + evil, ""}
	if strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv=%q", argv)
	}
}

func TestBuildArgvRejectsBadArguments(t *testing.T) {
	tool := mustTool(t)
	bad := []map[string]any{
		{},                                    // required missing
		{"text": ""},                          // required empty
		{"text": "x", "extra": "y"},           // unknown key
		{"text": 7},                           // not a string
		{"text": strings.Repeat("가", 21)},     // too long (runes)
		{"text": "a\x00b"},                    // NUL
		{"text": "a\x1bb"},                    // control character
		{"text": "ok", "hint": "--to=term_x"}, // would become a flag
		{"text": "ok", "hint": "\xff\xfe"},    // invalid UTF-8
	}
	for i, args := range bad {
		if argv, err := tool.buildArgv(args); err == nil {
			t.Errorf("case %d accepted: %q", i, argv)
		}
	}
	if _, err := tool.buildArgv(map[string]any{"text": strings.Repeat("가", 20), "hint": "줄\n바꿈"}); err != nil {
		t.Errorf("valid arguments rejected: %v", err)
	}
}

func TestRunToolPassesLiteralArgumentsWithoutShell(t *testing.T) {
	tool := mustTool(t)
	out, err := runTool(context.Background(), tool, map[string]any{"text": "$(id) `id`; ls"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "note: $(id) `id`; ls") {
		t.Fatalf("out=%q", out)
	}
}

func TestRunToolTimesOutAndKillsChildren(t *testing.T) {
	tool := Tool{Name: "slow", Mode: "read", Argv: []string{"/bin/sleep", "30"}, timeout: 200 * time.Millisecond, maxOutput: 100}
	start := time.Now()
	_, err := runTool(context.Background(), tool, map[string]any{})
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestRunToolUsesCleanEnvironment(t *testing.T) {
	t.Setenv("SECRET_FOR_TEST", "leak-me")
	tool := Tool{Name: "env", Mode: "read", Argv: []string{"/usr/bin/env"}, timeout: 5 * time.Second, maxOutput: 8000}
	out, err := runTool(context.Background(), tool, map[string]any{})
	if err != nil || strings.Contains(out, "SECRET_FOR_TEST") || !strings.Contains(out, "HOME=") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestCleanOutputMasksSecretsAndPersonalData(t *testing.T) {
	in := strings.Join([]string{
		"status ok",
		"Authorization: Bearer abcdef1234567890abcdef",
		"key sk-abcdefghijklmnopqrstuvwx",
		"gh ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"aws AKIAABCDEFGHIJKLMNOP",
		"password=hunter2hunter2",
		"mail someone@example.com phone 010-1234-5678",
		"opaque 0123456789abcdef0123456789abcdef0123456789abcdef",
		"-----BEGIN PRIVATE KEY-----\nMIIabc\n-----END PRIVATE KEY-----",
	}, "\n")
	out := cleanOutput(in, 4000)
	for _, leak := range []string{"abcdef1234567890abcdef", "sk-abcdefgh", "ghp_", "AKIAABCDEFGHIJKLMNOP", "hunter2", "someone@example.com", "1234-5678", "0123456789abcdef0123456789abcdef", "MIIabc"} {
		if strings.Contains(out, leak) {
			t.Errorf("leaked %q in %q", leak, out)
		}
	}
	if !strings.Contains(out, "status ok") {
		t.Errorf("dropped plain text: %q", out)
	}
}

func TestCleanOutputTruncatesOnRuneBoundary(t *testing.T) {
	out := cleanOutput(strings.Repeat("가나다", 1000), 100)
	if len(out) > 100+len(truncatedMark) || !utf8.ValidString(out) || !strings.HasSuffix(out, truncatedMark) {
		t.Fatalf("len=%d valid=%v", len(out), utf8.ValidString(out))
	}
}

func TestRateLimiterPerMinuteAndHour(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	l := &rateLimiter{}
	for i := 0; i < 2; i++ {
		if !l.allow("t", 2, 3, now) {
			t.Fatalf("call %d refused", i)
		}
	}
	if l.allow("t", 2, 3, now) {
		t.Fatal("third call in a minute allowed")
	}
	now = now.Add(61 * time.Second)
	if !l.allow("t", 2, 3, now) {
		t.Fatal("call after a minute refused")
	}
	now = now.Add(61 * time.Second)
	if l.allow("t", 2, 3, now) {
		t.Fatal("fourth call in an hour allowed")
	}
	if !l.allow("other", 2, 3, now) {
		t.Fatal("limits are not per tool")
	}
	now = now.Add(time.Hour)
	if !l.allow("t", 2, 3, now) {
		t.Fatal("call after an hour refused")
	}
}
