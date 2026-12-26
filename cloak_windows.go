package shell

import "unsafe"

const (
	dwmwaCloak    = 13
	revealTimerID = 0x5C72
	revealTimeout = 3000 // milliseconds
)

// DWM keeps the host off screen while the web view lays out and paints.
// Apply the cloak before ShowWindow and before restoring saved placement.
// The timer reveals the window even if navigation fails or the page hangs.
func (sw *shellWindow) cloak() {
	sw.cloaked = setCloaked(sw.hwnd, true)
	if sw.cloaked {
		if id, _, _ := procSetTimer.Call(sw.hwnd, revealTimerID, revealTimeout, 0); id == 0 {
			sw.reveal()
		}
	}
}

func (sw *shellWindow) reveal() {
	if sw.cloaked {
		sw.cloaked = false
		procKillTimer.Call(sw.hwnd, revealTimerID)
		setCloaked(sw.hwnd, false)
	}
}

func setCloaked(hwnd uintptr, cloaked bool) bool {
	value := int32(boolArg(cloaked))
	hr, _, _ := procSetWindowAttribute.Call(hwnd, dwmwaCloak, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	return int32(hr) >= 0
}

// Signal after the first rendering opportunity, with a fallback in case
// animation frames are throttled for a cloaked host.
const revealScript = `(() => {
 if (location.href === 'about:blank') return;
 document.addEventListener('DOMContentLoaded', () => {
  const reveal = () => window.chrome.webview.postMessage({shell: 'reveal'});
  const fallback = setTimeout(reveal, 100);
  requestAnimationFrame(() => {
   clearTimeout(fallback);
   setTimeout(reveal, 0);
  });
 }, {once: true});
})();`
