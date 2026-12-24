package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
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
	// maxStepText leaves room for the rest of the call a text goes out in.
	maxStepText = maxExportString - 256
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
	errorHints["value_mismatch"] = "Put the text in the field right before anything is submitted."
	errorHints["value_unconfirmed"] = "Look at the field before anything is submitted."
	errorHints["unconfirmed"] = "Look at the screen to see whether the tap took."
	errorHints["not_still"] = "Something on the screen goes on moving. Wait for a text instead."
	errorHints["still_moving"] = "Look at the screen, and tap once the target has stopped."
	errorHints["app_changed"] = "Look at the screen. Another app or window came to the front: go back, or go on with what is there now."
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
		if textBytes(v) > maxStepText {
			return "expect is too long."
		}
		return checkStepTarget("expect", v)
	}
	return ""
}

// textBytes counts the bytes of the texts in v as they are, not as JSON writes them.
func textBytes(v any) (n int) {
	switch x := v.(type) {
	case string:
		return len(x)
	case map[string]any:
		for _, e := range x {
			n += textBytes(e)
		}
	}
	return n
}

func checkStep(raw any) string {
	st, ok := raw.(map[string]any)
	if !ok {
		return "must be an object, such as {\"tap\":\"Search\"}."
	}
	for _, k := range slices.Sorted(maps.Keys(st)) {
		if st[k] == nil {
			return k + " must not be null."
		}
		// The most one call of a script can carry, less the rest of the call.
		if textBytes(st[k]) > maxStepText {
			return k + " is too long."
		}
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
	case "wait":
		if m, isObj := st["wait"].(map[string]any); isObj && nonNil(m, "index") {
			return "wait takes no index: it waits until anything matches."
		}
	case "x":
		for _, k := range []string{"x", "y"} {
			if n, has, msg := checkInt(st, k); msg != "" {
				return msg
			} else if !has {
				return "x needs y."
			} else if n < 0 {
				return "x and y must be 0 or more."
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

// checkStepsOnPhone has the phone judge what follows its own rules, the patterns and links in the
// steps, by the code that would refuse them later. It returns nil when there is nothing against them.
func (a *App) checkStepsOnPhone(ctx context.Context, args map[string]any, caller rpcCaller, leaseTTLMs int64) *phoneError {
	lists := map[string][]any{}
	where := map[string][]string{}
	add := func(list, name string, v any) {
		if _, isObj := v.(map[string]any); isObj || list == "urls" && v != nil {
			lists[list], where[list] = append(lists[list], v), append(where[list], name)
		}
	}
	for i, raw := range args["steps"].([]any) {
		st, name := raw.(map[string]any), fmt.Sprintf("Step %d", i+1)
		add("urls", name, st["url"])
		for _, k := range []string{"tap", "into", "wait"} {
			add("selectors", name, st[k])
		}
	}
	add("selectors", "expect", args["expect"])
	if len(lists) == 0 {
		return nil
	}
	params := map[string]any{}
	for k, v := range lists {
		params[k] = v
	}
	raw, err := a.callPhoneRPCWithMeta(ctx, "check", params, caller, leaseTTLMs)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &phoneError{outcomeNotSent, "script_timeout", "the time limit ran out before the first step"}
	}
	if err != nil {
		var pe *phoneError
		if !errors.As(err, &pe) {
			pe = &phoneError{Code: "bridge_error", Msg: err.Error()}
		}
		return &phoneError{outcomeNotSent, pe.Code, pe.Msg}
	}
	var m struct {
		Code  string `json:"error_code"`
		Error string `json:"error"`
		List  string `json:"list"`
		At    int    `json:"at"`
		OK    bool   `json:"ok"`
	}
	if err := json.Unmarshal(raw, &m); err == nil && m.OK && m.Code == "" {
		return nil
	}
	if m.Code == "" {
		return &phoneError{outcomeNotSent, "bridge_bad_response", "the phone did not say whether the steps are right"}
	}
	if names := where[m.List]; m.At >= 0 && m.At < len(names) {
		m.Error = names[m.At] + ": " + m.Error
	}
	return &phoneError{outcomeNotSent, m.Code, m.Error}
}

// stepsResult turns the run of steps.js into the answer: how far it came, why
// it stopped, and the screen now, with a picture when the screen is one. Once
// every step is done, nothing that goes wrong in looking at the screen makes
// the answer a failure.
func (s *scriptRun) stepsResult(run map[string]any) (out, image map[string]any) {
	of := len(s.opts.Args["steps"].([]any))
	out = map[string]any{"outcome": s.outcome(), "duration_ms": run["duration_ms"], "of": of}
	picture, stop := false, ""
	if r, ok := run["result"].(map[string]any); ok {
		for _, k := range []string{"done", "stopped_at", "error_code", "error", "hint", "candidates", "expect", "expect_error"} {
			if v, has := r[k]; has {
				out[k] = v
			}
		}
		picture, _ = r["picture"].(bool)
		stop, _ = out["error_code"].(string)
	} else {
		// Ended from outside (a guard, the time limit, an input nobody knows
		// the fate of), or the result was too big. steps.js left word of how
		// far it was.
		done, _ := s.outputs["done"].(int64)
		stop, _ = run["error_code"].(string)
		if failed, _ := s.outputs["failed"].(string); failed != "" {
			stop = failed
		}
		out["done"] = done
		if done == int64(of) {
			if nonNil(s.opts.Args, "expect") {
				out["expect"] = s.outputs["expect"]
				if out["expect"] == nil {
					out["expect_error"] = stop
				}
			}
		} else {
			if stop == "" {
				stop = "script_error"
			}
			out["stopped_at"], out["error_code"] = done+1, stop
			if msg, _ := run["error"].(string); msg != "" {
				out["error"] = clipRunes(msg, 600)
			}
		}
	}
	code, _ := out["error_code"].(string)
	out["ok"] = code == ""
	switch {
	case code != "":
		noteFrom(s.parent).code = code
		if out["step_sent"] = s.stepSent; s.uncertain {
			out["step_sent"] = nil
		}
		s.stepsHint(out, code)
	case out["expect"] == false:
		out["hint"] = "Every step was done; do not run them again. The expected text is not among the texts of this screen, which leaves out some things, such as the choice in a web page's select. Judge by the screen."
	case out["expect_error"] != nil:
		out["hint"] = "Every step was done; do not run them again. Whether the expected text is there could not be seen. Look at the screen."
	}
	sc, why := s.endScreen(stop)
	if sc != nil {
		out["screen"] = sc
	} else {
		out["screen_error"] = why
	}
	if picture && why == "" {
		image = s.endPicture(out)
	}
	return out, image
}

const doNotResend = "Do not send these steps again: first look at the screen and phone_status.last_actions, and go on from what they show."

// stepsHint says first what must not be repeated, then what to do about the step that failed.
func (s *scriptRun) stepsHint(out map[string]any, code string) {
	at := out["stopped_at"]
	var parts []string
	switch {
	case s.uncertain:
		parts = append(parts, fmt.Sprintf("Nobody knows whether step %v went through. %s", at, doNotResend))
	case s.stepSent:
		parts = append(parts, fmt.Sprintf("Step %v's input went out, but its effect was not confirmed. Look at the screen first, and do not do it or the steps before it again if it took.", at))
	case out["done"] != int64(0):
		parts = append(parts, fmt.Sprintf("Go on from step %v; do not repeat the steps before it.", at))
	}
	if !s.uncertain {
		own, _ := out["hint"].(string)
		if own == "" {
			own = strings.TrimPrefix(hintFor(code, out), "Nothing was sent. ")
		}
		if out["candidates"] != nil && code == "ambiguous_selector" {
			own = "Use the target of one of the candidates."
		}
		if code == "no_focused_field" {
			own = "Look at the screen and name the field with into, or tap it first."
			if out["candidates"] != nil {
				own = "Name the field with into, such as the target of a candidate, or tap it first."
			}
		}
		if own != "" {
			parts = append(parts, own)
		}
	}
	if len(parts) > 0 {
		out["hint"] = strings.Join(parts, " ")
	}
}

// noteStepInput keeps whether the step that runs has sent its own input. The
// back that closes a keyboard for it is not that.
func (s *scriptRun) noteStepInput(name string) {
	if !s.opts.Steps {
		return
	}
	done, _ := s.outputs["done"].(int64)
	if list := s.opts.Args["steps"].([]any); int(done) < len(list) {
		st, _ := list[done].(map[string]any)
		s.stepSent = s.stepSent || name != "globalAction" || st["key"] != nil
	}
}

// mayLook reports whether the caller may still be shown the screen.
func (s *scriptRun) mayLook() bool {
	return s.parent.Err() == nil && !s.a.isPaused() && !revokedContext(s.parent) && !s.a.callerRevoked(s.opts.Caller)
}

// endScreen reads the screen the steps ended on. After a stop by a protection
// there is none. code says why there is no screen, nor one to photograph.
func (s *scriptRun) endScreen(stopped string) (sc map[string]any, code string) {
	if scriptFatalCodes[stopped] {
		return nil, stopped
	}
	if !s.mayLook() {
		return nil, "paused"
	}
	ctx, cancel := context.WithTimeout(s.parent, stepsScreenBudget)
	defer cancel()
	raw, err := s.a.callPhoneRPCBudget(ctx, "get_tree", nil, s.opts.Caller, s.opts.LeaseTTLMs, stepsScreenBudget.Milliseconds()-500)
	var m map[string]any
	var pe *phoneError
	switch {
	case !s.mayLook():
		return nil, "paused"
	case errors.As(err, &pe):
		return nil, pe.Code
	case err != nil || json.Unmarshal(raw, &m) != nil:
		return nil, "bridge_error"
	}
	if c := nestedFatalCode(m); c != "" && c != "blocked_app" {
		return nil, c
	}
	sc, _ = m["screen"].(map[string]any)
	if sc == nil {
		if code, _ = m["error_code"].(string); code == "" {
			code = "bridge_bad_response"
		}
		return nil, code
	}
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

// lostSteps answers for steps another phone was sent and never answered: what
// must not be done now, and that phone's screen when it can still be read.
func (a *App) lostSteps(ctx context.Context, id any, caller rpcCaller, r hubRemote, pe *phoneError) map[string]any {
	hint := "The steps may have been done in part or in full, and may still be running. " + doNotResend
	if pe.Code == "paused" {
		hint += " " + errorHints["paused"]
	}
	res := textResult(id, marshalResult(map[string]any{"ok": false, "outcome": pe.Outcome, "error_code": pe.Code, "error": pe.Msg, "step_sent": nil, "hint": hint}), true)
	ctx, cancel := context.WithTimeout(ctx, stepsShotBudget)
	defer cancel()
	screen, err := a.callRemote(ctx, "phone_get_tree", nil, caller, r, false)
	if err != nil {
		return res
	}
	got, _ := screen["result"].(map[string]any)
	if blocks, _ := got["content"].([]map[string]any); got["isError"] != true {
		out := res["result"].(map[string]any)
		out["content"] = append(out["content"].([]map[string]any), blocks...)
	}
	return res
}

var refusedSteps = regexp.MustCompile(`unknown arguments? for phone_script: (.*, )?(steps|expect)\b`)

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
		if !refusedSteps.MatchString(msg) {
			continue
		}
		m["hint"] = "Nothing ran. " + name + " has a SecondPhone older than 0.4.14, which does not know steps. Do it with single tools or with code, and tell the user that " + name + " can be updated with phone_update."
		b["text"] = marshalResult(m)
	}
}
