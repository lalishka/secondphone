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

func asideRead(bin, account string) museChat {
	return func(ctx context.Context, address string) (museReply, error) {
		if !threadURL.MatchString(address) {
			return museReply{}, errors.New("invalid thread")
		}
		encoded, _ := json.Marshal(address)
		return runAside(ctx, bin, account, "const resumeURL = "+string(encoded)+";\n"+museScript, "--file", "-")
	}
}

func runAside(ctx context.Context, bin, account, input string, options ...string) (museReply, error) {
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
					if err == nil && json.Unmarshal(body, &r) == nil && threadURL.MatchString(r.URL) && (r.Pending || strings.TrimSpace(r.Text) != "") {
						return r, nil
					}
				}
			}
		}
	}
	return museReply{}, errors.New("no completed Muse thread")
}
