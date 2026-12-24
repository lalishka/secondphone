package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

const serverVersion = "0.4.17"

func textResult(id any, text string, isError bool) map[string]any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
	if isError {
		result["isError"] = true
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

// errorResult reports an RPC that failed before the phone produced a result.
func errorResult(id any, mutating bool, err error) map[string]any {
	var pe *phoneError
	if !errors.As(err, &pe) {
		pe = &phoneError{outcomeUnknown, "bridge_error", err.Error()}
	}
	m := map[string]any{"error_code": pe.Code, "error": pe.Msg}
	if mutating {
		m["outcome"] = pe.Outcome
	}
	addHint(m, pe.Code)
	return textResult(id, marshalResult(m), true)
}

func leaseBusyResult(id any, mutating bool, c *leaseConflict) map[string]any {
	if c.Updating {
		m := map[string]any{
			"error_code":     "updating",
			"error":          "SecondPhone is installing an update and restarts in about a minute. Nothing was done; call again after retry_after_ms.",
			"retry_after_ms": c.RetryAfterMs,
		}
		if mutating {
			m["outcome"] = outcomeNotSent
		}
		return textResult(id, marshalResult(m), true)
	}
	m := map[string]any{
		"error_code":     "busy",
		"error":          formatConflictMessage(c),
		"busy_by":        c.OwnerName,
		"retry_after_ms": c.RetryAfterMs,
	}
	if mutating {
		m["outcome"] = outcomeNotSent
	}
	if c.InFlight {
		m["in_flight"] = true
	}
	addHint(m, "busy")
	return textResult(id, marshalResult(m), true)
}

// releaseBudget is how long phone_release waits for the phone to answer.
const releaseBudget = 3 * time.Second

// handleRelease gives up the caller's screen lease before it expires, so
// another client can start at once. The phone has to agree: an input goes on
// there when its client hangs up, and the next client must not meet it. When
// the phone does not answer, the lease ends by itself as before.
func (a *App) handleRelease(ctx context.Context, id any, caller rpcCaller) map[string]any {
	notReleased := func(reason string) map[string]any {
		return textResult(id, marshalResult(map[string]any{"released": false, "reason": reason}), false)
	}
	if a.lease == nil {
		return notReleased(releaseNotHeld)
	}
	finish, reason := a.lease.beginRelease(caller.ClientID, "phone_release")
	if finish == nil {
		return notReleased(reason)
	}
	res, err := a.releaseOnPhone(ctx, caller)
	if err != nil {
		finish(false)
		return errorResult(id, false, err)
	}
	var answer struct {
		Released  bool   `json:"released"`
		ErrorCode string `json:"error_code"`
	}
	_ = json.Unmarshal(res, &answer)
	if finish(answer.Released) {
		return textResult(id, marshalResult(map[string]any{"released": true}), false)
	}
	if !answer.Released && answer.ErrorCode != "busy" {
		text, isError := renderToolResult(res)
		return textResult(id, text, isError)
	}
	return notReleased(releaseInFlight)
}

func (a *App) releaseOnPhone(ctx context.Context, caller rpcCaller) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseBudget)
	defer cancel()
	return a.callPhoneRPCBudget(ctx, "release", nil, caller, 0, releaseBudget.Milliseconds())
}

func injectScreenLease(raw json.RawMessage, snap *leaseSnapshot) json.RawMessage {
	if snap == nil {
		return raw
	}
	return injectField(raw, "screen_lease", snap)
}

// injectField adds one top-level field to a JSON object result.
func injectField(raw json.RawMessage, key string, value any) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return raw
	}
	m[key] = value
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// invalidRPC answers a message that is no JSON-RPC 2.0 request or
// notification at all (no method, or an id of the wrong type) with -32600,
// or returns nil for a well-formed one. {} is not a notification.
func invalidRPC(msg map[string]any) map[string]any {
	id, hasID := msg["id"]
	switch id.(type) {
	case nil, string, float64, int, int64, json.Number:
	default:
		return map[string]any{"jsonrpc": "2.0", "id": nil,
			"error": map[string]any{"code": -32600, "message": "Invalid Request: id must be a string or a number"}}
	}
	if v, hasVer := msg["jsonrpc"]; hasVer {
		if ver, ok := v.(string); !ok || ver != "2.0" {
			if !hasID {
				id = nil
			}
			return map[string]any{"jsonrpc": "2.0", "id": id,
				"error": map[string]any{"code": -32600, "message": "Invalid Request: jsonrpc must be \"2.0\""}}
		}
	}
	method, _ := msg["method"].(string)
	if method == "" {
		if !hasID {
			id = nil
		}
		return map[string]any{"jsonrpc": "2.0", "id": id,
			"error": map[string]any{"code": -32600, "message": "Invalid Request: method must be a non-empty string"}}
	}
	return nil
}

// isNotification reports a JSON-RPC 2.0 notification (§4.1): a well-formed
// message with a method and no "id" member. An MCP "notifications/..."
// message sent with "id": null counts as one too, since an answer with
// "id": null breaks strict MCP clients. The server never answers one; the
// HTTP layer replies 202 with no body.
func isNotification(msg map[string]any) bool {
	if invalidRPC(msg) != nil {
		return false
	}
	id, hasID := msg["id"]
	if !hasID {
		return true
	}
	method, _ := msg["method"].(string)
	return id == nil && strings.HasPrefix(method, "notifications/")
}

// Legacy grants can fall back to full access for old tools. This new
// permission requires a recorded control grant.
// A call that came through a hub never resumes: a paused phone is resumed on
// that phone.
func canResume(caller rpcCaller) bool {
	return caller.ClientID != "" && !caller.viaHub() && slices.Contains(strings.Fields(caller.Scope), scopeControl)
}

// remoteResume reports whether the owner let AIs resume this phone (off by default).
func (a *App) remoteResume() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.RemoteResume
}

// controlRemoteResume: {"allow": bool}, the owner's switch on the phone.
func (a *App) controlRemoteResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Allow *bool `json:"allow"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Allow == nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "allow (boolean) is required"})
		return
	}
	a.mu.Lock()
	before := a.state.RemoteResume
	a.state.RemoteResume = *body.Allow
	err := a.saveStateLocked()
	if err != nil {
		a.state.RemoteResume = before
	}
	a.mu.Unlock()
	if err != nil {
		writeControlJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "persist_failed"})
		return
	}
	log.Printf("[Control] remote resume allowed=%v", *body.Allow)
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "allow": *body.Allow})
}

func pausedStatus(id any) map[string]any {
	return textResult(id, marshalResult(map[string]any{"paused": true, "hint": errorHints["paused"]}), false)
}

func (a *App) handleRPC(ctx context.Context, msg map[string]any) (answer map[string]any) {
	if resp := invalidRPC(msg); resp != nil {
		return resp
	}
	// Count JSON-RPC messages, including batch items, independently of HTTP
	// requests. Never log a caller-supplied method, ID or parameters verbatim.
	method, _ := msg["method"].(string)
	switch method {
	case "initialize", "notifications/initialized", "tools/list", "tools/call", "ping", "resources/list", "resources/read":
		log.Printf("[MCP] method=%s", method)
	default:
		log.Print("[MCP] method=other")
	}
	// A notification gets no answer, whatever its method. Nothing is run
	// for it either, so a tools/call sent without an id never reaches the
	// phone.
	if isNotification(msg) {
		return nil
	}
	id := msg["id"]
	params, _ := msg["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	switch method {
	case "ping":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}
	case "initialize":
		caller, hasCaller := callerFromContext(ctx)
		proto, _ := params["protocolVersion"].(string)
		if proto == "" {
			proto = "2025-03-26"
		}
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": false},
					"resources": map[string]any{"subscribe": false, "listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":        "secondphone",
					"title":       serverTitle,
					"version":     serverVersion,
					"description": serverDescription,
					"websiteUrl":  serverWebsiteURL,
					"icons":       a.serverIcons(ctx),
				},
				"instructions": a.instructions(caller, hasCaller),
			},
		}
	case "resources/list":
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  map[string]any{"resources": mcpResourceList()},
		}
	case "resources/templates/list":
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  map[string]any{"resourceTemplates": []map[string]any{}},
		}
	case "resources/read":
		caller, hasCaller := callerFromContext(ctx)
		return readMCPResource(id, params, caller, hasCaller)
	case "tools/list":
		tools := mcpTools
		if caller, ok := callerFromContext(ctx); ok {
			tools = a.toolsForCaller(caller)
			if !canResume(caller) || !a.remoteResume() {
				tools = slices.DeleteFunc(slices.Clone(tools), func(t map[string]any) bool { return t["name"] == "phone_resume" })
			}
		}
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  map[string]any{"tools": tools},
		}
	case "tools/call":
		name, _ := params["name"].(string)
		rawArgs, hasArgs := params["arguments"]
		args, okArgs := rawArgs.(map[string]any)
		// Every call that gets this far is in the activity log, however it ends
		// (but see takesBack below).
		ctx, record := a.startCall(ctx, name, args)
		defer func() {
			record(answer)
			a.addUpdateNotice(ctx, name, answer)
		}()
		spec, ok := toolActions[name]
		if !ok {
			return map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"error":   map[string]any{"code": -32601, "message": "Unknown tool: " + name},
			}
		}
		caller, hasCaller := callerFromContext(ctx)
		log.Printf("[MCP] tools/call %s", name)
		// A token approved for reading only never reaches a tool that changes
		// something, whatever the client lists or calls.
		// The hub may start this phone's update only where the owner allowed it at the cable
		// (secondphone update --hub on), main phone or not; the phone's own switch for agents applies as well.
		if name == "phone_update" && caller.viaHub() && !a.hubUpdates.Load() {
			return errorResult(id, true, &phoneError{outcomeNotSent, "hub_cannot_update",
				"This phone does not take updates through the hub. Its owner can allow it over USB: secondphone update --serial <this phone> --hub on."})
		}
		if name == "phone_resume" && caller.viaHub() {
			return errorResult(id, true, &phoneError{outcomeNotSent, "hub_cannot_resume",
				"A paused phone is resumed only on that phone, not through another phone."})
		}
		if (name == "phone_resume" && !canResume(caller)) || (hasCaller && spec.mutating && !scopeAllowsControl(caller.Scope)) {
			log.Printf("[MCP] tools/call %s rejected: read-only scope", name)
			return errorResult(id, true, &phoneError{outcomeNotSent, "insufficient_scope",
				"this connection needs " + scopeControl + " to use " + name})
		}
		if hasArgs && rawArgs != nil && !okArgs {
			return errorResult(id, spec.mutating, &phoneError{outcomeNotSent, "invalid_args", "arguments must be an object."})
		}
		if !hasCaller {
			caller = rpcCaller{}
		}
		if name == "phone_list" {
			return a.handlePhoneList(ctx, id, caller)
		}
		if name == "phone_hub" {
			return a.handleHubTool(ctx, id, args, caller)
		}
		// device picks the phone: none is this one, another only by its
		// exact name (hub.go). It never reaches a phone as an argument.
		device, hasDevice := args["device"]
		if hasDevice {
			args = maps.Clone(args)
			delete(args, "device")
		}
		remote, pe := a.resolveDevice(device, hasDevice, caller)
		if pe != nil {
			return errorResult(id, spec.mutating, pe)
		}
		if remote != nil {
			return a.forwardToRemote(ctx, id, name, spec, args, caller, *remote)
		}
		if name == "phone_resume" && !a.remoteResume() {
			return errorResult(id, true, &phoneError{outcomeNotSent, "resume_on_phone",
				"Only the owner resumes this phone: Resume on the phone, or secondphone resume over its USB cable. Do not retry."})
		}
		if takesBack(caller, name, params) {
			// The hub's doing, not a call of the AI it names: only what is
			// deleted is listed.
			noteFrom(ctx).unlisted = true
			if name == "phone_connections" {
				return a.takeBackApproved(id, caller)
			}
			if optString(args, "action") != "delete" {
				return a.takeBackScript(id, args, caller)
			}
		}
		if name == "phone_connections" {
			return a.handleConnections(id, args, caller)
		}
		if name == "phone_settings" {
			return a.handleSettings(ctx, id, args, caller)
		}
		if name == "phone_file" {
			return a.handleFileTool(ctx, id, args, caller)
		}
		if spec.local {
			return a.handleScriptTool(ctx, id, name, args, caller, hasCaller)
		}
		if pe := validateToolArgs(name, args); pe != nil {
			return errorResult(id, spec.mutating, pe)
		}
		if name == "phone_status" && a.isPaused() {
			return pausedStatus(id)
		}
		if name == "phone_release" {
			return a.handleRelease(ctx, id, caller)
		}
		var leaseTTLMs int64
		if a.lease != nil && hasCaller && spec.screen != screenNone {
			release, ttl, conflict := a.lease.acquire(caller, name, spec.screen)
			if conflict != nil {
				log.Printf("[MCP] tools/call %s rejected: busy", name)
				return leaseBusyResult(id, spec.mutating, conflict)
			}
			leaseTTLMs = ttl.Milliseconds()
			defer release()
		}
		if name != "phone_status" && name != "phone_resume" && a.pausedSince(ctx) {
			return errorResult(id, spec.mutating, &phoneError{outcomeNotSent, "paused", pausedMessage})
		}
		supportsReturnShot := name == "phone_click" || name == "phone_drag" || name == "phone_pinch"
		res, err := a.callPhoneRPCWithMeta(ctx, spec.action, args, caller, leaseTTLMs)
		if err != nil {
			return errorResult(id, spec.mutating, err)
		}
		if name == "phone_get_tree" {
			noteScreenError(ctx, res)
		}
		if name == "phone_status" {
			// Android can pause before the next control sync reaches Go.
			var state struct {
				ErrorCode string `json:"error_code"`
			}
			if a.isPaused() || (json.Unmarshal(res, &state) == nil && state.ErrorCode == "paused") {
				return pausedStatus(id)
			}
			if a.lease != nil {
				if snap := a.lease.snapshot(caller.ClientID); snap != nil {
					res = injectScreenLease(res, snap)
				}
			}
			res = injectField(res, "scripts", a.scriptsStatus())
			res = injectField(res, "recipes", a.recipeList(caller, hasCaller, true))
			res = injectField(res, "resources", mcpResourceURIs())
		}
		if name == "phone_screenshot" {
			if image, meta := screenshotContent(res); image != nil {
				return imageResult(id, image, string(compactJSON(meta)))
			}
		}
		if supportsReturnShot && args["return_screenshot"] == true {
			return a.actionWithScreenshot(ctx, id, name, res, caller, leaseTTLMs)
		}
		text, isError := renderToolResult(res)
		return textResult(id, text, isError)
	default:
		// An MCP notification sent with an id is a request: it is
		// acknowledged with an empty result, and nothing is run.
		if strings.HasPrefix(method, "notifications/") {
			return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}
		}
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": -32601, "message": "Method not found: " + method},
		}
	}
}

func imageResult(id any, image map[string]any, text string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
		"content": []map[string]any{image, {"type": "text", "text": text}},
	}}
}

// Keep the JPEG out of the text block, including when it accompanies a click.
func screenshotContent(raw json.RawMessage) (image, meta map[string]any) {
	var shot map[string]any
	if json.Unmarshal(raw, &shot) != nil || shot["error_code"] != nil {
		return nil, nil
	}
	data, _ := shot["base64"].(string)
	if data == "" {
		return nil, nil
	}
	mime, _ := shot["mime_type"].(string)
	if mime == "" {
		mime = "image/jpeg"
	}
	image = map[string]any{"type": "image", "data": data, "mimeType": mime}
	meta = map[string]any{}
	for _, k := range []string{"screen_width", "screen_height", "image_width", "image_height", "screenshot_id", "rotation", "package", "grid", "grid_step", "crop", "masked_protected", "settled", "waited_ms", "frames", "changed_percent", "indicator"} {
		if v, ok := shot[k]; ok {
			meta[k] = v
		}
	}
	note := "Use this JPEG's top-left as origin. Earlier image coordinates are invalid."
	if meta["crop"] != nil {
		note = "Crop bounds are screen pixels. " + note
	}
	if meta["masked_protected"] != nil {
		note = "A small window of a protected app is painted black. " + note
	}
	if meta["settled"] == false {
		note = "The picture was still changing when wait_still ran out of time. " + note
	}
	meta["note"] = note + ` For clicks, swipes, drags, pinches or another zoom, pass coord_space:"screenshot" and this screenshot_id with the image coordinates.`
	return image, meta
}

// The caller still holds the action's screen lease. A separate read uses the
// standard pixel guards and cannot turn a delivered input into a failed input.
func (a *App) actionWithScreenshot(ctx context.Context, id any, toolName string, actionRes json.RawMessage, caller rpcCaller, ttl int64) map[string]any {
	var result map[string]any
	if json.Unmarshal(actionRes, &result) != nil || result["outcome"] != outcomeSent || result["error_code"] != nil {
		text, failed := renderToolResult(actionRes)
		return textResult(id, text, failed)
	}
	noun := "action"
	switch toolName {
	case "phone_click":
		noun = "click"
	case "phone_drag":
		noun = "drag"
	case "phone_pinch":
		noun = "pinch"
	}
	skip := func(code string) map[string]any {
		result["screenshot_error"] = code
		result["hint"] = "The " + noun + " was sent. Do not repeat it. Check the screen separately with phone_screenshot when available."
		text, _ := renderResultMap(result)
		return textResult(id, text, false)
	}
	access := func() string {
		if a.isPaused() {
			return "paused"
		}
		if revokedContext(ctx) || a.callerRevoked(caller) {
			return "revoked"
		}
		if ctx.Err() != nil {
			return "request_cancelled"
		}
		return ""
	}
	if code := access(); code != "" {
		delete(result, "screen")
		return skip(code)
	}
	if code := nestedFatalCode(result); code != "" {
		return skip(code)
	}
	raw, err := a.callPhoneRPCWithMeta(ctx, "screenshot", nil, caller, ttl)
	if code := access(); code != "" {
		delete(result, "screen")
		return skip(code)
	}
	if err != nil {
		var pe *phoneError
		if errors.As(err, &pe) {
			return skip(pe.Code)
		}
		return skip("screenshot_failed")
	}
	image, meta := screenshotContent(raw)
	if image == nil {
		var failure struct {
			Code string `json:"error_code"`
		}
		if json.Unmarshal(raw, &failure) == nil && failure.Code != "" {
			return skip(failure.Code)
		}
		return skip("screenshot_failed")
	}
	result["screenshot"] = meta
	text, _ := renderResultMap(result)
	return imageResult(id, image, text)
}
