package main

import (
	"strings"
	"unicode/utf16"
)

// kakaoSends: a recipe that sends messages. Its released code installs
// switched on (owner decision 2026-12-21); the owner switches it off on the phone.
func kakaoSends(name string) bool { return name == "kakao_send" || name == kakaoShareRecipe }

func isKakaoRecipe(name string) bool {
	return name == "kakao_send" || name == "kakao_read" || name == kakaoShareRecipe
}

// These previously published versions can open global search, or send an
// older text (kakao_share_send v1). Even a saved
// copy under another name cannot inherit trust from the self-only catalog.
func retiredKakaoDigest(hash string) bool {
	switch hash {
	case "7b4c5b3f0961bfb645d47a9b99f8eeaeeaf46ea8b09033be0098aa15f7a77599",
		"466e2af79aea0b56b130fa8087c88f3dc81c8048514a6c1c7c4b7114021273fd",
		// kakao_share_send v1: sent a share sheet left open with its older text (2026-12-22).
		"aeb904369db5ddb9e7063a0ce5ea4af04eae82516569947552204c23b678066e":
		return true
	}
	return false
}

// currentKakaoRecipe: code is a KakaoTalk recipe's current, verified code under its own name.
func (a *App) currentKakaoRecipe(name, code string) bool {
	hash := codeHash(code)
	for _, spec := range a.recipes {
		if spec.Name == name && isKakaoRecipe(name) && spec.Verified && spec.SHA256 == hash && !retiredKakaoDigest(hash) {
			return true
		}
	}
	return false
}

func (a *App) knownKakaoCode(code string) bool {
	hash := codeHash(code)
	if retiredKakaoDigest(hash) {
		return true
	}
	for _, spec := range a.recipes {
		if isKakaoRecipe(spec.Name) && spec.SHA256 == hash {
			return true
		}
	}
	return false
}

// These are aliases for two owner-approved saved scripts, never script sources.
// Both navigate the phone. Even opening a room may send a read receipt.
var kakaoTools = []map[string]any{
	kakaoTool("kakao_send", "Run the approved kakao_send recipe. Opens only the marked chat with yourself and sends a message. Never retry automatically.", "text", map[string]any{"type": "string", "minLength": 1, "maxLength": 2000, "description": "Message to send, up to 2000 UTF-16 units."}),
	kakaoShareTool(),
	kakaoTool("kakao_read", "Run the approved kakao_read recipe. Opens only the marked chat with yourself, marks messages as read and returns recent visible messages.", "n", map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Number of recent messages to read."}),
}

func kakaoTool(name, description, value string, field map[string]any) map[string]any {
	input := schema([]string{"room", value, "self"}, map[string]any{
		"room": map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Exact, unique chat room name, up to 100 UTF-16 units."},
		"self": map[string]any{"type": "boolean", "const": true, "description": "Required. Only the marked chat with yourself is supported."},
		value:  field,
	})
	input["additionalProperties"] = false
	return map[string]any{"name": name, "description": description, "inputSchema": input,
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}}
}

// kakaoShareTool: KakaoTalk's own share screen, one exact friend, one message.
func kakaoShareTool() map[string]any {
	input := schema([]string{"to", "text"}, map[string]any{
		"to":   map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Exact name of one friend or chat as KakaoTalk's share list shows it, or the chat with yourself."},
		"text": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000, "description": "Message to send, up to 2000 UTF-16 units."},
	})
	input["additionalProperties"] = false
	return map[string]any{"name": kakaoShareRecipe, "description": "Run the approved kakao_share_send recipe: shares text through KakaoTalk's share screen to one exactly named recipient and taps \"1 보내기\" once. Stops if the name is not exactly one row. If the result is unclear, do not send again.", "inputSchema": input,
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
		spec, known := a.recipe(tool["name"].(string))
		if s, ok := a.scripts.get(spec.Name); known && ok && s.Approved && s.Enabled && s.KakaoOptIn && spec.matches(s) {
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
// names or message text, and no implicit type conversions.
func validateKakaoArgs(name string, args map[string]any) string {
	if name == kakaoShareRecipe {
		return validateKakaoShareArgs(args)
	}
	room, ok := args["room"].(string)
	if !ok || room == "" || strings.TrimSpace(room) != room || !fitsRecipeString(room, 100) {
		return "room must be an exact room name of 1 to 100 characters without surrounding whitespace."
	}
	if self, ok := args["self"].(bool); !ok || !self {
		return "self must be explicitly true. Only the chat with yourself is supported."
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
