package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const builtinConfig = `{"tools":[
 {"name":"status_summary","description":"what the agents are doing","builtin":"status"},
 {"name":"leave_note","description":"leave a note","builtin":"inbox","perMinute":3}]}`

func builtinTools(t *testing.T) (tools []Tool, dir string) {
	t.Helper()
	p := writeConfig(t, builtinConfig, 0o600)
	tools, err := loadTools(p)
	if err != nil {
		t.Fatal(err)
	}
	return tools, filepath.Dir(p)
}

func TestBuiltinToolsGetFixedModeAndArgs(t *testing.T) {
	tools, _ := builtinTools(t)
	if tools[0].Mode != "read" || len(tools[0].Args) != 0 {
		t.Fatalf("status tool %+v", tools[0])
	}
	if tools[1].Mode != "write" || len(tools[1].Args) != 2 || !tools[1].Args[0].Required || tools[1].Args[0].Name != "text" {
		t.Fatalf("inbox tool %+v", tools[1])
	}
	bad := map[string]string{
		"unknown builtin":   `{"tools":[{"name":"a","builtin":"shell"}]}`,
		"builtin with argv": `{"tools":[{"name":"a","builtin":"inbox","argv":["/bin/echo"]}]}`,
		"builtin with args": `{"tools":[{"name":"a","builtin":"inbox","args":[{"name":"x"}]}]}`,
		"wrong mode":        `{"tools":[{"name":"a","builtin":"inbox","mode":"read"}]}`,
	}
	for name, body := range bad {
		if _, err := loadTools(writeConfig(t, body, 0o600)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLeaveNoteWritesOnePrivateFilePerNote(t *testing.T) {
	tools, dir := builtinTools(t)
	out, err := runTool(context.Background(), tools[1], map[string]any{"text": "내일 예약 확인; $(rm -rf /)", "to_hint": "세일모닝 코디"})
	if err != nil || !strings.Contains(out, "saved") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	info, err := os.Stat(filepath.Join(dir, "inbox"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("inbox dir %v %v", info, err)
	}
	notes, err := dumpNotes(filepath.Join(dir, "inbox"))
	if err != nil || len(notes) != 1 || notes[0].Text != "내일 예약 확인; $(rm -rf /)" || notes[0].ToHint != "세일모닝 코디" || !noteIDRE.MatchString(notes[0].ID) {
		t.Fatalf("notes=%+v err=%v", notes, err)
	}
	file, err := os.Stat(filepath.Join(dir, "inbox", notes[0].ID+".json"))
	if err != nil || file.Mode().Perm() != 0o600 {
		t.Fatalf("note file %v %v", file, err)
	}
	for _, args := range []map[string]any{{}, {"text": "  "}, {"text": strings.Repeat("가", maxNoteLength+1)}, {"text": "x", "to": "term_1"}, {"text": "a\x00b"}} {
		if _, err := runTool(context.Background(), tools[1], args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestInboxRefusesWhenFullAndIgnoresStrangeFiles(t *testing.T) {
	inbox := filepath.Join(t.TempDir(), "inbox")
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < maxPendingNotes; i++ {
		if _, err := saveNote(inbox, fmt.Sprint("n", i), "", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := saveNote(inbox, "one more", "", now); err == nil {
		t.Fatal("inbox grew past its limit")
	}
	// Files that are not notes are never read out.
	os.WriteFile(filepath.Join(inbox, "evil.json"), []byte(`{"id":"../../x","text":"t"}`), 0o600)
	os.WriteFile(filepath.Join(inbox, "20260101T000000Z-00000000.json"), []byte(strings.Repeat("x", maxNoteFile+1)), 0o600)
	os.Symlink("/etc/passwd", filepath.Join(inbox, "20260101T000000Z-00000001.json"))
	notes, err := dumpNotes(inbox)
	if err != nil || len(notes) != maxDumpNotes {
		t.Fatalf("dumped %d err=%v", len(notes), err)
	}
	for _, n := range notes {
		if !strings.HasPrefix(n.Text, "n") {
			t.Fatalf("dumped a strange file: %+v", n)
		}
	}
}

func TestAckMovesNotesOutAndRejectsBadIDs(t *testing.T) {
	inbox := filepath.Join(t.TempDir(), "inbox")
	id, _ := saveNote(inbox, "hello", "", time.Unix(1_800_000_000, 0))
	if err := ackNotes(inbox, []string{"../" + id}); err == nil {
		t.Fatal("path in an id accepted")
	}
	if err := ackNotes(inbox, []string{id, "20260101T000000Z-ffffffff"}); err != nil {
		t.Fatalf("ack of a present and an absent note: %v", err)
	}
	if notes, _ := dumpNotes(inbox); len(notes) != 0 {
		t.Fatalf("note still pending: %+v", notes)
	}
	if _, err := os.Stat(filepath.Join(inbox, "done", id+".json")); err != nil {
		t.Fatalf("acked note was not kept: %v", err)
	}
}

func TestStatusIsMaskedCappedAndCarriesItsAge(t *testing.T) {
	tools, dir := builtinTools(t)
	if out, err := runTool(context.Background(), tools[0], nil); err == nil || strings.Contains(out, "panic") {
		t.Fatalf("missing status file: %q %v", out, err)
	}
	path := filepath.Join(dir, "status.txt")
	if err := putStatus(path, strings.NewReader("harintoon: drawing ep 12\napi_key=abcdef1234567890\n"+strings.Repeat("y ", maxStatusFile))); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 || info.Size() > maxStatusFile+int64(len(truncatedMark)) {
		t.Fatalf("status file mode %v size %d", info.Mode(), info.Size())
	}
	old := time.Now().Add(-3 * time.Hour)
	os.Chtimes(path, old, old)
	out, err := runTool(context.Background(), tools[0], nil)
	if err != nil || !strings.Contains(out, "drawing ep 12") || strings.Contains(out, "abcdef1234567890") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if !strings.Contains(out, old.UTC().Format("2006-01-02 15:04")) || !strings.Contains(out, "3h") {
		t.Fatalf("no age in %q", out[:120])
	}
	if len(out) > tools[0].maxOutput+len(truncatedMark)+200 {
		t.Fatalf("output is %d bytes", len(out))
	}
}
