package main

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
)

// The three script tools run in tsfunnel: a script is a sequence of phone
// RPCs, not a single one. What each step may do is set by the caller's
// scope, step by step. No owner approval is asked (owner decision 2026-12-22):
// Pause, the protected app list and the owner's off switch on a saved script
// or recipe are what stop them.

func init() {
	errorHints["script_disabled"] = "Nothing ran. The owner switched it off in the SecondPhone app. Do not retry until they say they switched it on."
	errorHints["script_not_found"] = "Use phone_scripts with action \"list\" to see the saved scripts."
	errorHints["script_timeout"] = "The script hit its time limit. Inputs it sent may have landed: check the screen before running it again."
	errorHints["script_action_limit"] = "The script sent as many inputs as it may. Split the work into several runs."
	errorHints["script_syntax_error"] = "Nothing ran. Fix the JavaScript syntax error and retry (ES5.1+, no async; see droidpod://script-api)."
	errorHints["script_error"] = "The script threw an error. Check error, logs and failed_call (see droidpod://script-api)."
	errorHints["revoked"] = "The user revoked this connection's access on the phone. Stop; do not retry."
	errorHints["script_changed"] = "The saved script changed after the request was made. Read it again with phone_scripts get, then retry."
	errorHints["output_too_large"] = "Return less data from the script, or split it into several runs."
}

func scriptToolResult(id any, m map[string]any) map[string]any {
	isError := false
	if code, _ := m["error_code"].(string); code != "" {
		isError = true
		addHint(m, code)
	}
	if ok, has := m["ok"].(bool); has && !ok {
		isError = true
	}
	return textResult(id, marshalResult(m), isError)
}

func scriptArgError(id any, msg string) map[string]any {
	return scriptToolResult(id, map[string]any{"outcome": outcomeNotSent, "error_code": "invalid_args", "error": msg})
}

func optString(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

// scriptTimeout reads timeout_ms.
func scriptTimeout(args map[string]any) time.Duration {
	switch v := args["timeout_ms"].(type) {
	case float64:
		return time.Duration(v) * time.Millisecond
	case int:
		return time.Duration(v) * time.Millisecond
	case int64:
		return time.Duration(v) * time.Millisecond
	}
	return 0
}

func scriptArgs(args map[string]any) (map[string]any, bool) {
	raw, has := args["args"]
	if !has || raw == nil {
		return map[string]any{}, true
	}
	m, ok := raw.(map[string]any)
	return m, ok
}

// handleScriptTool handles scripts, recipe discovery and recipe execution.
func (a *App) handleScriptTool(ctx context.Context, id any, name string, args map[string]any, caller rpcCaller, hasCaller bool) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	control := !hasCaller || scopeAllowsControl(caller.Scope)
	if name == "phone_scripts" {
		if action := optString(args, "action"); action == "save" || action == "delete" {
			if a.isPaused() {
				return errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
			}
			if a.callerRevoked(caller) {
				return errorResult(id, true, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()})
			}
			if !control {
				return errorResult(id, true, &phoneError{outcomeNotSent, "insufficient_scope",
					"this connection was approved for " + scopeRead + " only, so it cannot " + action + " scripts"})
			}
		}
	}
	if pe := validateToolArgs(name, args); pe != nil {
		return scriptArgError(id, pe.Msg)
	}
	switch name {
	case "phone_script":
		return a.toolScript(ctx, id, args, caller, hasCaller, control)
	case "phone_run_script":
		return a.toolRunScript(ctx, id, args, caller, hasCaller, control)
	case "phone_recipes":
		return scriptToolResult(id, map[string]any{"recipes": a.recipeList(caller, hasCaller, false)})
	case "phone_recipe_run", kakaoShareRecipe:
		if !hasCaller || !control {
			return errorResult(id, true, &phoneError{outcomeNotSent, "insufficient_scope", "Named recipes require phone:control."})
		}
		if a.isPaused() {
			return errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
		}
		if a.callerRevoked(caller) {
			return errorResult(id, true, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()})
		}
		if name != "phone_recipe_run" {
			args = map[string]any{"name": name, "args": args}
		}
		return a.toolRecipeRun(ctx, id, args, caller, hasCaller, control)
	case "phone_scripts":
		return a.toolScripts(ctx, id, args, caller, control)
	}
	return scriptArgError(id, "unknown script tool")
}

func (a *App) toolScript(ctx context.Context, id any, args map[string]any, caller rpcCaller, hasCaller, control bool) map[string]any {
	if nonNil(args, "steps") {
		sargs := map[string]any{"steps": args["steps"]}
		if nonNil(args, "expect") {
			sargs["expect"] = args["expect"]
		}
		return a.execScript(ctx, id, "", "", sargs, scriptTimeout(args), caller, hasCaller, control, nil)
	}
	code, _ := args["code"].(string)
	if a.officialCode(code) {
		return errorResult(id, true, &phoneError{outcomeNotSent, "built_in_recipe", builtInMessage})
	}
	if err := validateScriptCode(code); err != nil {
		return scriptArgError(id, err.Error())
	}
	sargs, ok := scriptArgs(args)
	if !ok {
		return scriptArgError(id, "args must be an object")
	}
	return a.execScript(ctx, id, "", code, sargs, scriptTimeout(args), caller, hasCaller, control, nil)
}

// builtInMessage: official recipe code runs only as the built-in recipe, under
// the owner's switch and the KakaoTalk limits.
const builtInMessage = "This is a built-in recipe. Call phone_recipe_run with its name; nothing needs saving."

// toolRecipeRun runs a built-in recipe: the code the app ships, while the
// owner's switch for it is on.
func (a *App) toolRecipeRun(ctx context.Context, id any, args map[string]any, caller rpcCaller, hasCaller, control bool) map[string]any {
	name := optString(args, "name")
	spec, known := a.recipe(name)
	sargs, ok := scriptArgs(args)
	if !known || !ok {
		return scriptArgError(id, "Unknown recipe or arguments. Check phone_recipes.")
	}
	if problem := validateRecipeInput(name, sargs); problem != "" {
		return scriptArgError(id, problem)
	}
	noteFrom(ctx).script = name
	switchedOff := func() map[string]any {
		return scriptToolResult(id, map[string]any{"outcome": outcomeNotSent, "error_code": "script_disabled",
			"error": "the recipe " + name + " is switched off",
			"hint":  "Nothing ran. The owner switches it on in the SecondPhone app. Do not retry automatically."})
	}
	if !a.recipeOn(name) {
		return switchedOff()
	}
	code, ok := a.recipeSource(spec)
	if !ok {
		return errorResult(id, true, &phoneError{outcomeNotSent, "recipe_unavailable", "This app's copy of the recipe is damaged. Update SecondPhone."})
	}
	return a.execScript(ctx, id, name, code, sargs, scriptTimeout(args), caller, hasCaller, control, func() map[string]any {
		if a.pausedSince(ctx) {
			return errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
		}
		if !a.recipeOn(name) {
			return switchedOff()
		}
		return nil
	})
}

// recipeNotFoundHint tells the agent what to do when kakao_share_send finds no such recipient.
const recipeNotFoundHint = "Nothing was sent. If the room is not in the share list, open KakaoTalk with phone_open_app and search for the room yourself."

func (a *App) toolRunScript(ctx context.Context, id any, args map[string]any, caller rpcCaller, hasCaller, control bool) map[string]any {
	name := optString(args, "name")
	if err := validateScriptName(name); err != nil {
		return scriptArgError(id, err.Error())
	}
	sargs, ok := scriptArgs(args)
	if !ok {
		return scriptArgError(id, "args must be an object")
	}
	saved, found := a.scripts.get(name)
	if !found {
		return scriptToolResult(id, map[string]any{"outcome": outcomeNotSent, "error_code": "script_not_found",
			"error": "no saved script is named " + name})
	}
	if a.officialCode(saved.Code) {
		return errorResult(id, true, &phoneError{outcomeNotSent, "built_in_recipe", builtInMessage})
	}
	noteFrom(ctx).script = saved.Name
	if !saved.Enabled {
		return scriptToolResult(id, map[string]any{"outcome": outcomeNotSent, "error_code": "script_disabled",
			"error": "the saved script " + name + " is switched off"})
	}
	return a.execScript(ctx, id, name, saved.Code, sargs, scriptTimeout(args), caller, hasCaller, control, func() map[string]any {
		if a.pausedSince(ctx) {
			return errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
		}
		a.scripts.recordRun(name)
		return nil
	})
}

// execScript runs code while holding the screen lease for the whole run, so
// no other client's input lands between two of its steps. admit runs once
// the lease is held and may still refuse (it is where a one-time approval is
// used). Revoke All, or Revoke on the caller, stops the run where it stands.
func (a *App) execScript(ctx context.Context, id any, name, code string, sargs map[string]any, timeout time.Duration, caller rpcCaller, hasCaller, control bool, admit func() map[string]any) map[string]any {
	start := time.Now()
	// The check of the steps, the run and the clean-up are one request to Pause.
	ctx = a.withPauses(ctx)
	ctx, untrack := a.trackRun(ctx, caller.ClientID)
	defer untrack()
	if a.callerRevoked(caller) {
		return scriptToolResult(id, map[string]any{"outcome": outcomeNotSent, "error_code": "revoked", "error": errAccessRevoked.Error()})
	}
	label := name
	if label == "" {
		label = "(ad-hoc)"
	}
	tool := "phone_script"
	if name != "" {
		tool = "phone_run_script"
	}
	var leaseTTLMs int64
	if a.lease != nil && hasCaller {
		use := screenRead
		if control {
			use = screenControl
		}
		release, ttl, conflict := a.lease.acquire(caller, tool, use)
		if conflict != nil {
			return leaseBusyResult(id, true, conflict)
		}
		leaseTTLMs = ttl.Milliseconds()
		defer release()
	}
	if admit != nil {
		if refused := admit(); refused != nil {
			return refused
		}
	}
	// Only this path has admitted a hash-matched, opted-in saved recipe.
	recipe := ""
	if isKakaoRecipe(name) {
		recipe = name
	}
	opts := scriptOptions{
		Recipe: recipe,
		Code:   code, Args: sargs, Timeout: timeout, Caller: caller,
		Control: control, LeaseTTLMs: leaseTTLMs,
	}
	if code == "" { // steps: validateScriptCode lets no empty code through
		opts.Code, opts.Steps, opts.MaxMutating, opts.Start = stepsCode, true, stepsMutating, start
		if !a.pausedSince(ctx) {
			checkCtx, cancel := context.WithDeadline(ctx, start.Add(scriptTimeLimit(timeout)))
			pe := a.checkStepsOnPhone(checkCtx, sargs, caller, leaseTTLMs)
			cancel()
			if pe != nil {
				return errorResult(id, true, pe)
			}
		}
	}
	res := a.runScript(ctx, opts)
	if recipe != "" {
		a.closeKakaoShare(ctx, res, opts)
	}
	code2, _ := res["error_code"].(string)
	// The log names the script and the outcome, never its code, its
	// arguments or a code the script chose for an error it threw.
	log.Printf("[Script] %s ok=%v outcome=%v calls=%v error_code=%s",
		label, res["ok"], res["outcome"], res["calls"], scriptLogCode(code2))
	if name != "" {
		res["name"] = name
	}
	if r, _ := res["result"].(map[string]any); name == kakaoShareRecipe && r != nil && r["status"] == "recipient_not_found" {
		r["hint"] = recipeNotFoundHint
	}
	if opts.Steps {
		image, _ := res["image"].(map[string]any)
		delete(res, "image")
		text, failed := renderResultMap(res)
		if image != nil {
			out := imageResult(id, image, text)
			if failed {
				out["result"].(map[string]any)["isError"] = true
			}
			return out
		}
		return textResult(id, text, failed)
	}
	return scriptToolResult(id, res)
}

func (a *App) toolScripts(ctx context.Context, id any, args map[string]any, caller rpcCaller, control bool) map[string]any {
	action := optString(args, "action")
	switch action {
	case "list":
		return scriptToolResult(id, map[string]any{
			"scripts": a.scripts.list(),
			"recipes": a.recipeList(caller, caller.ClientID != "", false),
		})
	case "get":
		name := optString(args, "name")
		s, ok := a.scripts.get(name)
		if !ok {
			return scriptToolResult(id, map[string]any{"error_code": "script_not_found", "error": "no saved script is named " + name})
		}
		noteFrom(ctx).script = s.Name
		return scriptToolResult(id, map[string]any{"script": s})
	case "save", "delete":
	default:
		return scriptArgError(id, "action must be list, get, save or delete")
	}
	if a.isPaused() {
		return errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
	}
	if a.callerRevoked(caller) {
		return errorResult(id, true, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()})
	}
	if !control {
		return errorResult(id, true, &phoneError{outcomeNotSent, "insufficient_scope",
			"this connection was approved for " + scopeRead + " only, so it cannot " + action + " scripts"})
	}
	name := optString(args, "name")
	if err := validateScriptName(name); err != nil {
		return scriptArgError(id, err.Error())
	}
	// For the activity log: a name nothing is saved under is just text.
	if s, ok := a.scripts.get(name); ok {
		noteFrom(ctx).script = s.Name
	}
	if action == "save" {
		code, _ := args["code"].(string)
		// Built-in recipes are not saved: not under their names, and their
		// code not under any name.
		if _, recipe := a.recipe(name); recipe || a.officialCode(code) {
			return errorResult(id, true, &phoneError{outcomeNotSent, "built_in_recipe", builtInMessage})
		}
		if err := validateScriptCode(code); err != nil {
			return scriptArgError(id, err.Error())
		}
		// A replaced script stays off if the owner switched it off.
		on := true
		if prev, ok := a.scripts.get(name); ok {
			on = prev.Enabled
		}
		err := a.saveScriptFor(caller, name, optString(args, "description"), code, on)
		if errors.Is(err, errAccessRevoked) {
			return errorResult(id, true, &phoneError{outcomeNotSent, "revoked", err.Error()})
		}
		if err != nil {
			return scriptToolResult(id, map[string]any{"error_code": "script_save_failed", "error": err.Error()})
		}
		noteFrom(ctx).script = name
		log.Printf("[Script] saved %s (client=%s)", name, caller.ClientID)
		s, ok := a.scripts.get(name)
		if !ok { // deleted since, by a revoke or another AI
			return scriptToolResult(id, map[string]any{"error_code": "script_not_found", "error": "no saved script is named " + name})
		}
		return scriptToolResult(id, map[string]any{"saved": true, "script": s.summary()})
	}
	if err := a.scripts.remove(name); errors.Is(err, errScriptNotFound) {
		return scriptToolResult(id, map[string]any{"error_code": "script_not_found", "error": "no saved script is named " + name})
	} else if err != nil {
		return scriptToolResult(id, map[string]any{"error_code": "script_delete_failed", "error": err.Error()})
	}
	a.recordEvent(activityScriptDeleted, caller.ClientID, caller.displayName(), name, "")
	log.Printf("[Script] deleted %s (client=%s)", name, caller.ClientID)
	return scriptToolResult(id, map[string]any{"deleted": true, "name": name})
}

// saveScriptFor saves a script as caller's, so that revoking the caller also
// removes it. A caller revoked while it was being saved leaves nothing behind.
func (a *App) saveScriptFor(caller rpcCaller, name, desc, code string, on bool) error {
	if _, err := a.scripts.putFor(caller.ClientID, name, desc, code, caller.displayName(), true, on); err != nil {
		return err
	}
	// Revoke takes the access away before it drops the scripts, so one of the
	// two always sees this script.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientGoneLocked(caller) {
		a.dropScriptsLocked(caller.runID())
		_ = a.saveRevokesLocked() // settleRevokes tries again
		return errAccessRevoked
	}
	return nil
}

// scriptsStatus is what phone_status says about scripting.
func (a *App) scriptsStatus() map[string]any {
	return map[string]any{"saved_count": a.scripts.count()}
}
