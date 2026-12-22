package main

import (
	"strings"

	"github.com/dop251/goja"
)

// kakaoShareRecipe is the built-in recipe that shares into KakaoTalk.
const kakaoShareRecipe = "kakao_share_send"

// intentParams builds the phone's intent call from a script's object.
func (s *scriptRun) intentParams(call goja.FunctionCall) map[string]any {
	return s.objArg("intent", true, call.Argument(0))
}

// validateKakaoShareArgs: one exact recipient and one message, nothing to split or trim.
func validateKakaoShareArgs(args map[string]any) string {
	to, ok := args["to"].(string)
	if !ok || to == "" || strings.TrimSpace(to) != to || !fitsRecipeString(to, 100) || strings.ContainsAny(to, ",\n\r\t") {
		return "to must be one exact recipient name of 1 to 100 characters, without commas or surrounding whitespace."
	}
	text, ok := args["text"].(string)
	if !ok || strings.TrimSpace(text) == "" || !fitsRecipeString(text, 2000) {
		return "text must be a nonblank message of up to 2000 characters."
	}
	return ""
}
