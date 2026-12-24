package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// phone_script takes a list of steps instead of code: the AI names what to do,
// and the phone does one step after another without coming back to it. The steps
// run as a script of our own (steps.js) on the path every script takes, so the
// screen lease, Pause, protected apps, the caller's scope, the time limit and
// the stop after an unknown outcome are the same for each step.

//go:embed steps.js
var stepsCode string

const (
	maxSteps = 30
	// A step can take two inputs (closing the keyboard, then the tap), so a
	// full list never runs into the cap on inputs halfway.
	stepsMutating = 2 * maxSteps
	// stepsScreenBudget bounds the read of the screen the steps ended on.
	stepsScreenBudget = 4 * time.Second
	stepsShotBudget   = 6 * time.Second
)

// stepKinds are the steps and what else each may carry.
var stepKinds = map[string]map[string]bool{
	"open":   keySet("open"),
	"url":    keySet("url"),
	"tap":    keySet("tap"),
	"x":      keySet("x", "y", "screenshot_id"),
	"type":   keySet("type", "into", "enter"),
	"scroll": keySet("scroll", "until"),
	"key":    keySet("key"),
	"wait":   keySet("wait", "ms"),
	"gone":   keySet("gone", "ms"),
	"still":  keySet("still", "ms"),
}

const stepNames = "open, url, tap, x with y, type, scroll, key, wait, gone or still"

func init() {
	errorHints["picture_only"] = "Names do not work on this screen. Tap by x,y with the screenshot_id of the picture."
	errorHints["no_effect"] = "The tap went out once and changed nothing. Look at the screen before tapping it again."
	errorHints["submit_not_sent"] = "The text was typed. Tap the screen's own search or send button."
}

// checkStepArgs refuses a call with a mistake anywhere in it, before its first step runs.
func checkStepArgs(args map[string]any) string {
	if nonNil(args, "code") {
		return "Give steps or code, not both."
	}
	if nonNil(args, "args") {
		return "args go with code, not with steps."
	}
	list, ok := args["steps"].([]any)
	if !ok {
		return "steps must be a list, such as [{\"open\":\"Settings\"},{\"tap\":\"Display\"}]."
	}
	if len(list) == 0 {
		return "steps is empty. Give at least one step."
	}
	if len(list) > maxSteps {
		return fmt.Sprintf("steps has %d entries. Give at most %d in one call.", len(list), maxSteps)
	}
	for i, raw := range list {
		if msg := checkStep(raw); msg != "" {
			return fmt.Sprintf("Step %d: %s", i+1, msg)
		}
	}
	if v, has := args["expect"]; has && v != nil {
		return checkStepTarget("expect", v)
	}
	return ""
}

func checkStep(raw any) string {
	st, ok := raw.(map[string]any)
	if !ok {
		return "must be an object, such as {\"tap\":\"Search\"}."
	}
	kind := ""
	for k := range stepKinds {
		if _, has := st[k]; !has {
			continue
		}
		if kind != "" {
			return "does two things (" + min(kind, k) + " and " + max(kind, k) + "). Make them two steps."
		}
		kind = k
	}
	if kind == "" {
		return "has no known action. Use one of " + stepNames + "."
	}
	if msg := rejectUnknownKeys(kind, st, stepKinds[kind], nil); msg != "" {
		return msg
	}
	for _, k := range []string{"open", "url", "type", "until", "key", "gone", "screenshot_id"} {
		v, has := st[k]
		if s, isText := v.(string); has && (!isText || strings.TrimSpace(s) == "" && k != "type") {
			return k + " must be a text."
		}
	}
	for _, k := range []string{"tap", "into", "wait"} {
		if v, has := st[k]; has {
			if msg := checkStepTarget(k, v); msg != "" {
				return msg
			}
		}
	}
	for _, k := range []string{"enter", "still"} {
		if v, has := st[k]; has {
			if b, isBool := v.(bool); !isBool || k == "still" && !b {
				return k + " must be true."
			}
		}
	}
	switch kind {
	case "x":
		for _, k := range []string{"x", "y"} {
			if _, has, msg := checkInt(st, k); msg != "" {
				return msg
			} else if !has {
				return "x needs y."
			}
		}
	case "scroll":
		if _, _, msg := checkEnum(st, "scroll", "up", "down", "left", "right"); msg != "" {
			return msg
		}
	case "key":
		if k := st["key"]; k != "back" && k != "home" && k != "recents" {
			if pe := validateActionArgs("key", "key", map[string]any{"key": k}); pe != nil {
				return "key must be back, home, recents or a key of phone_key such as enter."
			}
		}
	}
	if _, has := st["ms"]; has {
		n, ok, msg := checkInt(st, "ms")
		if msg != "" {
			return msg
		}
		if !ok || n < 1 || n > 10000 {
			return "ms must be 1 to 10000."
		}
	}
	return ""
}

// checkStepTarget checks what a step aims at: a text or a selector.
func checkStepTarget(name string, v any) string {
	m, isObj := v.(map[string]any)
	if !isObj {
		return checkSelectorValue(name, v)
	}
	if msg := rejectUnknownKeys(name, m, selectorKeys, nil); msg != "" {
		return msg
	}
	hasKey, _, msg := checkSelectorFields(name, m, true)
	if msg == "" && !hasKey {
		msg = name + " needs a key: text, desc, hint, text_regex, res_id or class."
	}
	return msg
}

// stepsResult turns the run of steps.js into the answer: how far it came, why
// it stopped, and the screen now, with a picture when the screen is one.
func (s *scriptRun) stepsResult(run map[string]any) (out, image map[string]any) {
	out = map[string]any{"outcome": s.outcome(), "duration_ms": run["duration_ms"], "of": len(s.opts.Args["steps"].([]any))}
	picture := false
	if r, ok := run["result"].(map[string]any); ok {
		for _, k := range []string{"done", "stopped_at", "error_code", "error", "hint", "candidates", "expect"} {
			if v, has := r[k]; has {
				out[k] = v
			}
		}
		picture, _ = r["picture"].(bool)
	} else {
		// Ended from outside: a guard, the time limit, or an input nobody
		// knows the fate of. steps.js left word of how far it was.
		done, _ := s.outputs["done"].(int64)
		out["done"] = done
		out["stopped_at"] = done + 1
		out["error_code"], out["error"] = run["error_code"], run["error"]
		if done == int64(out["of"].(int)) {
			delete(out, "stopped_at")
		}
	}
	code, _ := out["error_code"].(string)
	out["ok"] = code == ""
	if code != "" {
		noteFrom(s.parent).code = code
		s.stepsHint(out, code)
	} else if out["expect"] == false {
		out["hint"] = "Every step was done; do not run them again. The expected text is not among the texts of this screen, which leaves out some things, such as the choice in a web page's select. Judge by the screen."
	}
	sc, code := s.endScreen(code)
	if sc != nil {
		out["screen"] = sc
	}
	if picture && code == "" {
		image = s.endPicture(out)
	}
	return out, image
}

// stepsHint says first what must not be repeated, then what to do about the step that failed.
func (s *scriptRun) stepsHint(out map[string]any, code string) {
	at, stopped := out["stopped_at"], out["stopped_at"] != nil
	var parts []string
	switch {
	case s.uncertain && stopped:
		parts = append(parts, fmt.Sprintf("Nobody knows whether step %v went through. Check the screen, and never send it again unless the screen shows it did not.", at))
	case s.delivered > 0 && stopped:
		parts = append(parts, fmt.Sprintf("Go on from step %v; do not repeat the steps before it.", at))
	}
	if !s.uncertain {
		own, _ := out["hint"].(string)
		if own == "" {
			own = strings.TrimPrefix(hintFor(code, out), "Nothing was sent. ")
		}
		if own != "" {
			parts = append(parts, own)
		}
	}
	if len(parts) > 0 {
		out["hint"] = strings.Join(parts, " ")
	}
}

// mayLook reports whether the caller may still be shown the screen.
func (s *scriptRun) mayLook() bool {
	return s.parent.Err() == nil && !s.a.isPaused() && !revokedContext(s.parent) && !s.a.callerRevoked(s.opts.Caller)
}

// endScreen reads the screen the steps ended on. After a stop by a protection
// there is none. code is why there is no screen to photograph either.
func (s *scriptRun) endScreen(stopped string) (sc map[string]any, code string) {
	if scriptFatalCodes[stopped] || !s.mayLook() {
		return nil, "paused"
	}
	ctx, cancel := context.WithTimeout(s.parent, stepsScreenBudget)
	defer cancel()
	raw, err := s.a.callPhoneRPCBudget(ctx, "get_tree", nil, s.opts.Caller, s.opts.LeaseTTLMs, stepsScreenBudget.Milliseconds()-500)
	var m map[string]any
	if err != nil || json.Unmarshal(raw, &m) != nil || !s.mayLook() {
		return nil, ""
	}
	if c := nestedFatalCode(m); c != "" && c != "blocked_app" {
		return nil, c
	}
	sc, _ = m["screen"].(map[string]any)
	code, _ = sc["error"].(string)
	return sc, code
}

// endPicture takes the picture for a screen without names. It never makes a
// finished run a failed one.
func (s *scriptRun) endPicture(out map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(s.parent, stepsShotBudget)
	defer cancel()
	raw, err := s.a.callPhoneRPCBudget(ctx, "screenshot", map[string]any{"wait_still": map[string]any{"timeout_ms": 3000}},
		s.opts.Caller, s.opts.LeaseTTLMs, stepsShotBudget.Milliseconds()-500)
	if !s.mayLook() {
		delete(out, "screen")
		return nil
	}
	image, meta := screenshotContent(raw)
	if err != nil || image == nil {
		out["screenshot_error"] = "screenshot_failed"
		var pe *phoneError
		var failure struct {
			Code string `json:"error_code"`
		}
		if errors.As(err, &pe) {
			out["screenshot_error"] = pe.Code
		} else if json.Unmarshal(raw, &failure) == nil && failure.Code != "" {
			out["screenshot_error"] = failure.Code
		}
		return nil
	}
	out["screenshot"] = meta
	return image
}

// oldPhoneSteps adds what to do when another phone, older than this one,
// refused steps. It refuses them before it does anything.
func oldPhoneSteps(answer map[string]any, name string) {
	res, _ := answer["result"].(map[string]any)
	blocks, _ := res["content"].([]map[string]any)
	for _, b := range blocks {
		text, _ := b["text"].(string)
		var m map[string]any
		if res["isError"] != true || json.Unmarshal([]byte(text), &m) != nil {
			continue
		}
		msg, _ := m["error"].(string)
		if !strings.Contains(msg, "unknown argument for phone_script: steps") && !strings.Contains(msg, "unknown argument for phone_script: expect") {
			continue
		}
		m["hint"] = "Nothing ran. " + name + " has a SecondPhone older than 0.4.14, which does not know steps. Do it with single tools or with code, and tell the user that " + name + " can be updated with phone_update."
		b["text"] = marshalResult(m)
	}
}
