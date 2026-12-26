//go:build windows || (darwin && shell_live)

package livetest

import (
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"testing"

	shell "github.com/adrianliechti/go-shell"
)

// Overlay mode is an app-wide setting. Run a separate app so other tests
// can still create fixed-size and frameless windows.
func TestOverlayAtDocumentStartAndAfterNavigation(t *testing.T) {
	runTestApp(t, "overlay")
}

func overlayApp() error {
	platform := "windows"
	if runtime.GOOS == "darwin" {
		platform = "macos"
	}
	reports := make(chan url.Values, 2)
	err := shell.Run(shell.Options{
		Title: "go-shell overlay test", Width: 480, Height: 300,
		TitleBar: shell.TitleBarOptions{Overlay: true},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/", "/next":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(w, overlayPage)
			case "/report":
				q := r.URL.Query()
				reports <- q
				if q.Get("page") != "/" || q.Get("ready") != "true" {
					shell.Quit()
				}
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}),
	})
	if err != nil {
		return err
	}
	for _, path := range []string{"/", "/next"} {
		select {
		case q := <-reports:
			if q.Get("page") != path || q.Get("platform") != platform || q.Get("ready") != "true" {
				return fmt.Errorf("invalid shell environment on %s: %s", path, q.Encode())
			}
		default:
			return fmt.Errorf("app closed before %s reported its shell environment", path)
		}
	}
	return nil
}

// The first inline script must see the environment synchronously. Native
// geometry can arrive later, but its JavaScript and CSS values must agree.
const overlayPage = `<!doctype html><script>
const env = window.shell;
const bar = env?.titleBar;
function report(ready) {
 const q = new URLSearchParams({platform: env?.platform, ready, page: location.pathname});
 fetch('/report?' + q).then(() => {
   if (ready && location.pathname === '/') location.replace('/next');
 });
}
function check() {
 if (!bar?.height) return;
 clearTimeout(timer);
 window.removeEventListener('shell:titlebar-change', check);
 const el = document.documentElement;
 const side = env.platform === 'macos' ? 'left' : 'right';
 report(bar.overlay && Object.isFrozen(env) && Object.isFrozen(bar)
   && bar.insets[side] > 0 && el.dataset.windowChrome === env.platform + '-overlay'
   && el.style.getPropertyValue('--shell-titlebar-height') === bar.height + 'px'
   && el.style.getPropertyValue('--shell-titlebar-inset-' + side) === bar.insets[side] + 'px');
}
let timer;
document.addEventListener('DOMContentLoaded', () => {
 timer = setTimeout(() => report(false), 5000);
 window.addEventListener('shell:titlebar-change', check);
 check();
});
</script>`
