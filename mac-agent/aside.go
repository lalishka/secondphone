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
		// Only fixed code goes to the REPL. Aside's opaque secret handle supplies
		// the message as data directly to fill(), never JS or a process argument.
		cmd := exec.CommandContext(ctx, bin, "repl", "--host", "local", "--account", account, "--agent", "chatgpt", "--title", "Mac agent to Muse", "--json", "--secret", "message=-", museScript)
		cmd.Env = cleanEnv()
		cmd.Stdin = strings.NewReader(message)
		cmd.WaitDelay = 2 * time.Second
		var stdout cappedBuffer
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil {
			return museReply{}, err
		}
		return parseAside(stdout.buf)
	}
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
					if err == nil && json.Unmarshal(body, &r) == nil && threadURL.MatchString(r.URL) && strings.TrimSpace(r.Text) != "" {
						return r, nil
					}
				}
			}
		}
	}
	return museReply{}, errors.New("no completed Muse thread")
}
