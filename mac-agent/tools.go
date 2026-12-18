package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// A Tool is one fixed command the owner allows remote clients to run. The
// command line is a template: argv[0] is an absolute path, and an argument
// value can only fill a {name} slot inside one argv element. Nothing is ever
// passed through a shell.
type Tool struct {
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Mode           string    `json:"mode"` // "read" or "write"
	Argv           []string  `json:"argv"`
	Args           []ArgSpec `json:"args"`
	TimeoutSeconds int       `json:"timeoutSeconds"`
	MaxOutputBytes int       `json:"maxOutputBytes"`
	RatePerMinute  int       `json:"perMinute"`
	RatePerHour    int       `json:"perHour"`

	timeout            time.Duration
	maxOutput          int
	perMinute, perHour int
}

type ArgSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	MaxLength   int    `json:"maxLength"` // in characters; default 500
}

const (
	maxTools          = 32
	maxToolArgs       = 8
	defaultArgLength  = 500
	maxArgLength      = 4000
	defaultTimeout    = 20 * time.Second
	maxTimeout        = 120 * time.Second
	defaultMaxOutput  = 4000
	maxMaxOutput      = 16000
	rawOutputLimit    = 256 << 10
	maxConcurrentRuns = 2
	truncatedMark     = "\n…(truncated)"
	maskMark          = "[masked]"
)

var (
	toolNameRE    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	placeholderRE = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)
	// A shell or interpreter as the command would turn an argument into code.
	shellNames = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true,
		"csh": true, "tcsh": true, "env": true, "osascript": true, "python": true, "python3": true, "node": true,
		"perl": true, "ruby": true, "eval": true, "xargs": true, "sudo": true}
)

// loadTools reads the owner's tool list. A missing file means no tools.
func loadTools(path string) ([]Tool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := ownerOnlyWritable(path, info); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct {
		Tools []Tool `json:"tools"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(file.Tools) > maxTools {
		return nil, fmt.Errorf("%s: more than %d tools", path, maxTools)
	}
	seen := map[string]bool{}
	for i := range file.Tools {
		t := &file.Tools[i]
		if err := t.prepare(); err != nil {
			return nil, fmt.Errorf("%s: tool %q: %w", path, t.Name, err)
		}
		if seen[t.Name] {
			return nil, fmt.Errorf("%s: tool %q is defined twice", path, t.Name)
		}
		seen[t.Name] = true
	}
	return file.Tools, nil
}

// ownerOnlyWritable refuses a file another local user could have changed.
func ownerOnlyWritable(path string, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by group or others", path)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user", path)
	}
	return nil
}

func (t *Tool) prepare() error {
	if !toolNameRE.MatchString(t.Name) {
		return errors.New("name must match " + toolNameRE.String())
	}
	if t.Mode != "read" && t.Mode != "write" {
		return errors.New(`mode must be "read" or "write"`)
	}
	if len(t.Description) > 1000 {
		return errors.New("description is too long")
	}
	if len(t.Argv) == 0 || len(t.Argv) > 64 {
		return errors.New("argv must have 1 to 64 elements")
	}
	cmd := t.Argv[0]
	if !filepath.IsAbs(cmd) || placeholderRE.MatchString(cmd) {
		return errors.New("argv[0] must be a fixed absolute path")
	}
	if shellNames[filepath.Base(cmd)] {
		return errors.New("argv[0] must not be a shell or interpreter; point it at a script file instead")
	}
	info, err := os.Stat(cmd)
	if err != nil {
		return err
	}
	if err := ownerOnlyWritable(cmd, info); err != nil {
		return err
	}
	if len(t.Args) > maxToolArgs {
		return fmt.Errorf("more than %d args", maxToolArgs)
	}
	declared := map[string]bool{}
	for i := range t.Args {
		a := &t.Args[i]
		if !toolNameRE.MatchString(a.Name) || declared[a.Name] {
			return fmt.Errorf("bad or repeated arg name %q", a.Name)
		}
		declared[a.Name] = true
		if a.MaxLength == 0 {
			a.MaxLength = defaultArgLength
		}
		if a.MaxLength < 1 || a.MaxLength > maxArgLength {
			return fmt.Errorf("arg %q: maxLength must be 1 to %d", a.Name, maxArgLength)
		}
	}
	used := map[string]bool{}
	for _, elem := range t.Argv[1:] {
		for _, m := range placeholderRE.FindAllStringSubmatch(elem, -1) {
			if !declared[m[1]] {
				return fmt.Errorf("argv uses {%s}, which is not in args", m[1])
			}
			used[m[1]] = true
		}
	}
	if len(used) != len(declared) {
		return errors.New("every arg must appear in argv")
	}
	t.timeout = time.Duration(t.TimeoutSeconds) * time.Second
	if t.timeout == 0 {
		t.timeout = defaultTimeout
	}
	if t.timeout < time.Second || t.timeout > maxTimeout {
		return fmt.Errorf("timeoutSeconds must be 1 to %d", int(maxTimeout/time.Second))
	}
	t.maxOutput = t.MaxOutputBytes
	if t.maxOutput == 0 {
		t.maxOutput = defaultMaxOutput
	}
	if t.maxOutput < 1 || t.maxOutput > maxMaxOutput {
		return fmt.Errorf("maxOutputBytes must be 1 to %d", maxMaxOutput)
	}
	t.perMinute, t.perHour = t.RatePerMinute, t.RatePerHour
	if t.perMinute == 0 {
		t.perMinute = map[string]int{"read": 12, "write": 3}[t.Mode]
	}
	if t.perHour == 0 {
		t.perHour = map[string]int{"read": 120, "write": 20}[t.Mode]
	}
	if t.perMinute < 1 || t.perHour < 1 {
		return errors.New("perMinute and perHour must be positive")
	}
	return nil
}

func (t Tool) validate(args map[string]any) (map[string]string, error) {
	values := map[string]string{}
	for _, spec := range t.Args {
		raw, present := args[spec.Name]
		if !present {
			if spec.Required {
				return nil, fmt.Errorf("argument %q is required", spec.Name)
			}
			values[spec.Name] = ""
			continue
		}
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a string", spec.Name)
		}
		if spec.Required && strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("argument %q is required", spec.Name)
		}
		if !utf8.ValidString(s) {
			return nil, fmt.Errorf("argument %q is not valid UTF-8", spec.Name)
		}
		if n := utf8.RuneCountInString(s); n > spec.MaxLength {
			return nil, fmt.Errorf("argument %q is longer than %d characters", spec.Name, spec.MaxLength)
		}
		for _, r := range s {
			if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
				return nil, fmt.Errorf("argument %q contains a control character", spec.Name)
			}
		}
		values[spec.Name] = s
	}
	for name := range args {
		if _, known := values[name]; !known {
			return nil, fmt.Errorf("unknown argument %q", name)
		}
	}
	return values, nil
}

// buildArgv checks the caller's arguments and puts each into its slots. A
// value stays inside the argv element its slot is in, is never expanded
// again, and cannot turn an element into an option.
func (t Tool) buildArgv(args map[string]any) ([]string, error) {
	values, err := t.validate(args)
	if err != nil {
		return nil, err
	}
	argv := make([]string, len(t.Argv))
	argv[0] = t.Argv[0]
	for i, elem := range t.Argv[1:] {
		out := placeholderRE.ReplaceAllStringFunc(elem, func(m string) string { return values[m[1:len(m)-1]] })
		if strings.HasPrefix(elem, "{") && strings.HasPrefix(out, "-") {
			return nil, errors.New("an argument must not start with '-'")
		}
		argv[i+1] = out
	}
	return argv, nil
}

type cappedBuffer struct {
	limit int
	mu    sync.Mutex
	buf   []byte
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := c.limit
	if limit == 0 {
		limit = rawOutputLimit
	}
	if room := limit - len(c.buf); room > 0 {
		c.buf = append(c.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// runTool runs the tool and returns its output, masked and cut to length.
func runTool(ctx context.Context, t Tool, args map[string]any) (string, error) {
	argv, err := t.buildArgv(args)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = cleanEnv()
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	var out cappedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	// The tool gets its own process group so a timeout takes its children too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	text := cleanOutput(string(out.buf), t.maxOutput)
	if ctx.Err() == context.DeadlineExceeded {
		return text, errors.New("the tool took too long and was stopped")
	}
	return text, err
}

// cleanEnv keeps the agent's own environment (which may hold secrets) away
// from tools.
func cleanEnv() []string {
	env := []string{"LANG=en_US.UTF-8"}
	for _, k := range []string{"HOME", "PATH", "USER", "LOGNAME", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

var maskRules = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`-----BEGIN [A-Z ]+-----[\s\S]*?(-----END [A-Z ]+-----|$)`), maskMark},
	{regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`), "Bearer " + maskMark},
	{regexp.MustCompile(`\beyJ[\w-]{8,}\.[\w-]{8,}\.[\w-]{4,}`), maskMark},
	{regexp.MustCompile(`\b(sk|pk|rk)-[A-Za-z0-9_-]{16,}|\bgh[pousr]_[A-Za-z0-9]{20,}|\bgithub_pat_\w{20,}|\bxox[abprs]-[\w-]{10,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[\w-]{30,}|\b(at|rt)_[A-Za-z0-9_-]{20,}`), maskMark},
	{regexp.MustCompile(`(?i)\b([\w-]*(?:password|passwd|secret|token|api[_-]?key|authorization|cookie))(["']?\s*[:=]\s*["']?)[^\s"',;]+`), "$1$2" + maskMark},
	{regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`), maskMark},
	{regexp.MustCompile(`\b01[016789][-. ]?\d{3,4}[-. ]?\d{4}\b`), maskMark},
	{regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b|[A-Za-z0-9_-]{40,}`), maskMark},
}

// cleanOutput masks what looks like a credential or personal contact detail,
// then cuts the text to at most max bytes without splitting a character.
// It is a safety net, not a guarantee: a tool should not print secrets at all.
func cleanOutput(s string, max int) string {
	s = strings.ToValidUTF8(s, "?")
	for _, rule := range maskRules {
		s = rule.re.ReplaceAllString(s, rule.with)
	}
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncatedMark
}

// rateLimiter counts calls per tool, across all clients.
type rateLimiter struct {
	mu    sync.Mutex
	calls map[string][]time.Time
}

func (l *rateLimiter) allow(name string, perMinute, perHour int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == nil {
		l.calls = map[string][]time.Time{}
	}
	kept := l.calls[name][:0]
	lastMinute := 0
	for _, at := range l.calls[name] {
		if now.Sub(at) < time.Hour {
			kept = append(kept, at)
			if now.Sub(at) < time.Minute {
				lastMinute++
			}
		}
	}
	if lastMinute >= perMinute || len(kept) >= perHour {
		l.calls[name] = kept
		return false
	}
	l.calls[name] = append(kept, now)
	return true
}
