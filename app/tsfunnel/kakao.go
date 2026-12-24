package main

import (
	"context"
	"time"
	"unicode/utf16"
)

func isKakaoRecipe(name string) bool { return name == kakaoShareRecipe }

// kakaoTools are aliases for the built-in KakaoTalk recipe, offered while its
// switch is on.
var kakaoTools = []map[string]any{kakaoShareTool()}

// kakaoShareTool: KakaoTalk's own share screen, one exact friend, one message.
func kakaoShareTool() map[string]any {
	input := schema([]string{"to", "text"}, map[string]any{
		"to":   map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Exact name of one friend or chat as KakaoTalk's share list shows it, or the chat with yourself."},
		"text": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000, "description": "Message to send, up to 2000 UTF-16 units."},
	})
	input["additionalProperties"] = false
	return map[string]any{"name": kakaoShareRecipe, "description": "Run the kakao_share_send recipe: shares text through KakaoTalk's share screen to one exactly named recipient and taps \"1 보내기\" once. Stops if the name is not exactly one row. If the result is unclear, do not send again.", "inputSchema": input,
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}}
}

// Re-evaluate discovery on every tools/list. Never mutate the shared base slice.
func (a *App) toolsForCaller(c rpcCaller) []map[string]any {
	if !scopeAllowsControl(c.Scope) {
		return readOnlyTools()
	}
	if !a.canRunRecipes(c, true) {
		return mcpTools
	}
	tools := mcpTools[:len(mcpTools):len(mcpTools)]
	for _, tool := range kakaoTools {
		if a.recipeOn(tool["name"].(string)) {
			tools = append(tools, tool)
		}
	}
	return tools
}

func fitsRecipeString(s string, maxUnits int) bool {
	for _, r := range s {
		maxUnits -= utf16.RuneLen(r)
		if maxUnits < 0 {
			return false
		}
	}
	return true
}

// closeKakaoShareCode is leave() of recipes/kakaotalk/share.js: Back only
// while the share sheet itself is seen, then Home.
const closeKakaoShareCode = `
var now = {return_tree: false, settle: 'none'};
try {
  for (var i = 0; i < 5; i++) {
    var f = find({res_id: 'handle_container'}, {settle: 'none'});
    if (f['package'] !== 'com.kakao.talk' || !f.count) break;
    globalAction('back', now);
    sleep(400);
  }
} catch (e) {}
globalAction('home', now);
`

const closeKakaoShareTimeout = 8 * time.Second

// closeKakaoShare closes the share screen after a run that was cut off by a
// stop the recipe cannot catch (time limit, cancelled request, unknown
// outcome). The owner's Pause and Revoke stop every input, so then the screen
// stays as it is; so it does when a hub hangs up, before or during the clean-up,
// which is how a Pause there arrives. The caller still holds the screen lease.
func (a *App) closeKakaoShare(ctx context.Context, res map[string]any, opts scriptOptions) {
	code, _ := res["error_code"].(string)
	if res["ok"] == true || res["outcome"] == outcomeNotSent || code == "paused" || code == "revoked" ||
		revokedContext(ctx) || opts.Caller.viaHub() && ctx.Err() != nil || a.pausedSince(ctx) || a.callerRevoked(opts.Caller) {
		return
	}
	// The request may be gone; the clean-up is not, but Revoke still ends it.
	if !opts.Caller.viaHub() {
		ctx = context.WithoutCancel(ctx)
	}
	ctx, untrack := a.trackRun(ctx, opts.Caller.ClientID)
	defer untrack()
	a.runScript(ctx, scriptOptions{Code: closeKakaoShareCode, Timeout: closeKakaoShareTimeout,
		Caller: opts.Caller, Control: opts.Control, LeaseTTLMs: opts.LeaseTTLMs})
}
