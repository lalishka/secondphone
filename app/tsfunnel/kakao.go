package main

import "unicode/utf16"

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
