package shell

import "unsafe"

const (
	dwmwaCloak    = 13
	revealTimerID = 0x5C72
	revealTimeout = 3000 // milliseconds
)

// DWM keeps the host off screen while the web view lays out and paints.
// Apply the cloak before ShowWindow and before restoring saved placement.
func (sw *shellWindow) cloak() {
	sw.cloaked = setCloaked(sw.hwnd, true)
}

// Count from navigation so a cold browser start doesn't use up the
// time allowed for the page. Reveal even if navigation fails or hangs.
func (sw *shellWindow) startRevealTimer() {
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

// requestAnimationFrame runs before painting. The paint timing entry
// arrives once Chromium has actually presented a frame. An empty page
// may never produce one, so also bound the wait after DOMContentLoaded.
const revealScript = `(() => {
 if (location.href === 'about:blank') return;
 let observer, timer;
 const fallback = () => { timer = setTimeout(reveal, 400); };
 const reveal = () => {
  observer?.disconnect();
  document.removeEventListener('DOMContentLoaded', fallback);
  clearTimeout(timer);
  window.chrome.webview.postMessage({shell: 'reveal'});
 };
 document.addEventListener('DOMContentLoaded', fallback, {once: true});
 if (window.PerformanceObserver?.supportedEntryTypes.includes('paint')) {
  observer = new PerformanceObserver(reveal);
  observer.observe({type: 'paint', buffered: true});
 }
})();`
