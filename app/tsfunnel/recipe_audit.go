package main

import (
	"log"

	"github.com/dop251/goja"
)

// Only the admitted, digest-matched recipes get this capability. Never
// format a rejected argument, room name, message, error or caller identity.
func (s *scriptRun) recipeCheckpoint(call goja.FunctionCall) goja.Value {
	invalid := func() { panic(s.vm.NewTypeError("Invalid recipe checkpoint")) }
	stage, stageOK := call.Argument(0).(goja.String)
	category, categoryOK := call.Argument(1).(goja.String)
	if !isKakaoRecipe(s.opts.Recipe) || len(call.Arguments) != 2 || !stageOK || !categoryOK {
		invalid()
	}
	switch stage.String() {
	case "app_open", "self_row_found", "self_row_missing", "room_entered", "send_tapped", "send_confirmed", "send_unconfirmed", "read_done":
	default:
		invalid()
	}
	switch category.String() {
	case "self", "unknown", "general", "open":
	default:
		invalid()
	}
	log.Printf("[Recipe] time_ms=%d recipe=%s stage=%s category=%s", s.a.now().UnixMilli(), s.opts.Recipe, stage.String(), category.String())
	return s.vm.ToValue(true)
}
