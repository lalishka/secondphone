package main

import (
	"strings"
	"unicode/utf16"
)

// These are aliases for two owner-approved saved scripts, never script sources.
// Both navigate the phone. Even opening a room may send a read receipt.
var kakaoTools = []map[string]any{
	kakaoTool("kakao_send", "Run the approved kakao_send recipe. Opens the exact KakaoTalk room and sends a message. Verify delivery before retrying.", "text", map[string]any{"type": "string", "minLength": 1, "maxLength": 2000, "description": "Message to send, up to 2000 UTF-16 units."}),
	kakaoTool("kakao_read", "Run the approved kakao_read recipe. Opens the exact KakaoTalk room, marks messages as read and returns recent visible messages.", "n", map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Number of recent messages to read."}),
}

func kakaoTool(name, description, value string, field map[string]any) map[string]any {
	input := schema([]string{"room", value}, map[string]any{
		"room": map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Exact, unique chat room name, up to 100 UTF-16 units."},
		"self": prop("boolean", "If true, require the chat with yourself."),
		value:  field,
	})
	input["additionalProperties"] = false
	return map[string]any{"name": name, "description": description, "inputSchema": input,
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}}
}

// Re-evaluate discovery on every tools/list. Never mutate the shared base slice.
func (a *App) toolsForCaller(c rpcCaller) []map[string]any {
	if !scopeAllowsControl(c.Scope) {
		return readOnlyTools()
	}
	if a.isPaused() || a.callerRevoked(c) || a.scriptPolicy().EffectivePolicy == scriptPolicyOff {
		return mcpTools
	}
	tools := mcpTools[:len(mcpTools):len(mcpTools)]
	for _, tool := range kakaoTools {
		if s, ok := a.scripts.get(tool["name"].(string)); ok && s.Approved && s.Enabled {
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

// The saved recipes use JS String.length (UTF-16 units). No normalizing room
// names or message text, and no implicit type conversions for optional fields.
func validateKakaoArgs(name string, args map[string]any) string {
	room, ok := args["room"].(string)
	if !ok || room == "" || strings.TrimSpace(room) != room || !fitsRecipeString(room, 100) {
		return "room must be an exact room name of 1 to 100 characters without surrounding whitespace."
	}
	if self, has := args["self"]; has {
		if _, ok := self.(bool); !ok {
			return "self must be a boolean."
		}
	}
	if name == "kakao_read" {
		n, ok := asInt64(args["n"])
		if !ok || n < 1 || n > 50 {
			return "n must be an integer from 1 to 50."
		}
	} else {
		text, ok := args["text"].(string)
		if !ok || strings.TrimSpace(text) == "" || !fitsRecipeString(text, 2000) {
			return "text must be a nonblank message of up to 2000 characters."
		}
	}
	return ""
}
