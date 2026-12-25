package shell

/*
#include <stdint.h>
*/
import "C"

import (
	_ "embed"
	"encoding/json"
	"runtime/cgo"
)

//go:embed console_darwin.js
var consoleScript string

//export shellPageEvent
func shellPageEvent(ctx C.uintptr_t, kind C.int, address, detail *C.char) {
	w := cgo.Handle(ctx).Value().(*windowHooks)
	w.OnPageEvent(PageEvent{Kind: PageEventKind(kind), URL: C.GoString(address), Detail: C.GoString(detail)})
}

//export shellConsoleMessage
func shellConsoleMessage(ctx C.uintptr_t, body *C.char) {
	var msg struct {
		Level, Text, Source string
		Line                int
	}
	if json.Unmarshal([]byte(C.GoString(body)), &msg) != nil || msg.Line < 0 {
		return
	}
	w := cgo.Handle(ctx).Value().(*windowHooks)
	w.OnConsole(ConsoleMessage{Level: consoleLevel(msg.Level), Text: msg.Text, Source: msg.Source, Line: msg.Line})
}
