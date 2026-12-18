package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

//go:embed muse.js
var museScript string

var threadURL = regexp.MustCompile(`^https://muse\.ai/thread/[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func asideChat(bin, account string) museChat {
	return func(ctx context.Context, message string) (museReply, error) {
		// A secret handle supplies data to fill(), never JS or a process argument.
		return runAside(ctx, bin, account, message, "--secret", "message=-", museScript)
	}
}

func asideRead(bin, account string) museRead {
	return asideReadMode(bin, account, false)
}

func asideReadMode(bin, account string, inspect bool) museRead {
	return func(ctx context.Context, address string, seen seenCounts) (museReply, error) {
		if !threadURL.MatchString(address) {
			return museReply{}, errors.New("invalid thread")
		}
		encoded, _ := json.Marshal(address)
		counts, _ := json.Marshal(seen)
		checkOnly, _ := json.Marshal(inspect)
		return runAside(ctx, bin, account, "const resumeURL = "+string(encoded)+", seen = "+string(counts)+", checkOnly = "+string(checkOnly)+";\n"+museScript, "--file", "-")
	}
}

// The saved address is not secret and travels with the script. The message
// still reaches fill() only through the secret handle on stdin.
func asideContinue(bin, account string) museContinue {
	return func(ctx context.Context, address, message string) (museReply, error) {
		if !threadURL.MatchString(address) {
			return museReply{}, errors.New("invalid thread")
		}
		encoded, _ := json.Marshal(address)
		return runAside(ctx, bin, account, message, "--secret", "message=-", "const continueURL = "+string(encoded)+";\n"+museScript)
	}
}

func runAside(ctx context.Context, bin, account, input string, options ...string) (museReply, error) {
	if ctx.Value(museLockHeldKey{}) != true {
		release, err := acquireSharedMuseLock(ctx)
		if err != nil {
			return museReply{}, err
		}
		defer func() {
			// A killed REPL may not have finished closing its browser tab.
			// Leave recovery to the coordinator in that uncertain case.
			if ctx.Err() != nil {
				logf("Muse operation interrupted; leaving shared lock for manual recovery")
				return
			}
			release()
		}()
	}
	args := []string{"repl", "--host", "local", "--account", account, "--agent", "chatgpt", "--title", "Mac agent to Muse", "--json"}
	cmd := exec.CommandContext(ctx, bin, append(args, options...)...)
	cmd.Env = cleanEnv()
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	stdout := cappedBuffer{limit: 2 * maxMediaBytes}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return museReply{}, err
	}
	return parseAside(stdout.buf)
}

func parseAside(raw []byte) (museReply, error) {
	var result struct {
		Run struct {
			Content []struct{ Text string }
			Error   any
		}
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return museReply{}, errors.New("invalid Aside response")
	}
	if result.Run.Error == nil {
		for _, part := range result.Run.Content {
			for line := range strings.Lines(part.Text) {
				if enc, ok := strings.CutPrefix(strings.TrimSpace(line), "MUSE:"); ok {
					body, err := base64.StdEncoding.DecodeString(enc)
					var r museReply
					if err == nil && json.Unmarshal(body, &r) == nil {
						switch refusal(r.Error) {
						case "busy", "thread_unavailable", "thread_mismatch":
							return museReply{}, refusal(r.Error)
						}
					}
					if err == nil && json.Unmarshal(body, &r) == nil && r.Error == "" && threadURL.MatchString(r.URL) && (r.Pending || strings.TrimSpace(r.Text) != "") {
						return r, nil
					}
				}
			}
		}
	}
	return museReply{}, errors.New("no completed Muse thread")
}
