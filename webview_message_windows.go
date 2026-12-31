package shell

import (
	"encoding/json"
	"net/url"
)

const (
	coreAddWebMessageReceived = 34
	messageGetSource          = 3
	messageGetJSON            = 4
)

var iidWebMessageReceived = comGUID{0x57213f19, 0x00e6, 0x49fa, [8]byte{0x8e, 0x07, 0x89, 0x8e, 0xa0, 0x1e, 0xcb, 0xd2}}

// Document scripts also run in child frames. Only the top-level app page
// should receive the shell environment and drive the native window.
func (sw *shellWindow) windowScript(overlay bool) string {
	script := shellEnvironmentScript("windows", overlay)
	if sw.popover {
		script += trayScript
	} else if sw.cloaked {
		script += revealScript
	}
	if overlay {
		script += windowDragScript
		if sw.app.opts.CloseCommands {
			script += windowCloseScript
		}
	}
	return `if (window === window.top) {` + script + `}`
}

// The native side also checks the opt-in because pages can post web messages directly.
const windowCloseScript = `window.addEventListener('shell:command', ({ detail }) => {
	if (detail === 'close-window' || detail === 'close-all')
		window.chrome.webview.postMessage({shell: detail});
});`

type webMessage struct {
	Action string `json:"shell"`
	Height int    `json:"height"`
	Color  string `json:"color"`
}

func subscribeWebMessages(core *comObject, base *url.URL, handle func(webMessage)) (func(), error) {
	return subscribeWebViewEvent(core, coreAddWebMessageReceived, iidWebMessageReceived, "WebMessageReceived", func(args *comObject) uintptr {
		// A navigation can be in progress. Check the sending document.
		source, hr := webViewString(args, messageGetSource)
		if int32(hr) < 0 || !isAppNavigation(base, source) {
			return hr
		}
		raw, hr := webViewString(args, messageGetJSON)
		if int32(hr) < 0 {
			return hr
		}
		var msg webMessage
		if err := json.Unmarshal([]byte(raw), &msg); err == nil && msg.Action != "" {
			// Dragging and system menus can enter modal message loops. Wait
			// for the WebView2 event to return before acting on the message.
			dispatch(func() { handle(msg) })
		}
		return sOK
	})
}

func (sw *shellWindow) handleWebMessage(msg webMessage) {
	if sw.closed {
		return
	}
	if sw.popover {
		switch msg.Action {
		case "tray-height":
			if msg.Height > 0 && msg.Height < 1<<20 {
				sw.app.setPopoverHeight(msg.Height)
			}
		case "tray-close":
			sw.app.hidePopover()
		}
		return
	}
	if msg.Action == "reveal" {
		sw.reveal()
		return
	}
	if f := lookupFrame(sw.hwnd); f != nil {
		switch msg.Action {
		case "titlebar":
			sw.eval(titleBarPushScript(f.insets()))
		case "titlebar-background":
			if color, err := parseBackground(msg.Color); err == nil && color != 0 {
				f.controls.setBackground(color)
			}
		case "drag":
			beginWindowDrag(sw.hwnd, cursorPosition())
		case "toggle-maximize":
			if isZoomed(sw.hwnd) {
				f.sysCommand(scRestore)
			} else {
				f.sysCommand(scMaximize)
			}
		case "system-menu":
			showSystemMenu(sw.hwnd, cursorPosition())
		case "close-window", "close-all":
			if !sw.app.opts.CloseCommands {
				return
			}
			// WM_CLOSE follows the caption button's path, including HideOnClose.
			if msg.Action == "close-window" {
				procPostMessage.Call(sw.hwnd, wmClose, 0, 0)
				return
			}
			for _, window := range sw.app.windows {
				if !window.closed && !window.auxiliary && !window.floating {
					procPostMessage.Call(window.hwnd, wmClose, 0, 0)
				}
			}
		}
	}
}
