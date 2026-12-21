package main

import (
	"strings"

	"github.com/dop251/goja"
)

// kakaoShareRecipe is the only recipe that may share into KakaoTalk. The
// phone (IntentPolicy) refuses KakaoTalk unless the call names it, and only
// the runner that admitted the hash-matched, opted-in recipe sets it here.
const kakaoShareRecipe = "kakao_share_send"

// intentParams builds the phone's intent call from a script: the script's
// object, minus any recipe it claims, plus the one its runner admitted.
func (s *scriptRun) intentParams(call goja.FunctionCall) map[string]any {
	return s.objArg("intent", true, call.Argument(0))
}

// withRecipe, after the step's arguments passed validation (where recipe is
// an unknown key for everyone), names the recipe the script's runner
// admitted (a verified, hash-matched, opted-in KakaoTalk recipe). The phone
// decides what each recipe may start (IntentPolicy.target): KakaoTalk opens
// for open_app and open_url in any of them, and takes a share only from
// kakao_share_send.
func (s *scriptRun) withRecipe(p map[string]any) map[string]any {
	if p == nil {
		return p
	}
	if isKakaoRecipe(s.opts.Recipe) {
		p["recipe"] = s.opts.Recipe
	}
	return p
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
