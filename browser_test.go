package shell

import (
	"slices"
	"strings"
	"testing"
)

func TestBrowserURLs(t *testing.T) {
	good := []string{
		"http://localhost:8080/", "https://example.org/a%20b?q=%23#here",
		"HTTPS://[::1]/", "file:///tmp/My%20page.htm", "file://localhost/tmp/Test.HTML",
		"file:///C:/folder/test.xhtml#frag", "file:///tmp/other.xht",
		"file:///tmp/a.shtml", "file:///tmp/Test.SHTM", "file:///tmp/page.xhtm",
	}
	bad := []string{
		"example.org", "https:", "http://", "https:opaque", "//example.org/",
		"about:blank", "javascript:alert(1)", "data:text/html,test", "--register-browser",
		"file://server/share/a.html", "file:relative.htm", "file:///tmp/file.txt",
		"file:///tmp/x%00a.html", "file:////server/share/a.html", "file://user@localhost/file.html",
		"https://example.com/\nhttps://example.org", "scout://settings",
	}
	for _, raw := range good {
		if !browserURL(raw) {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range bad {
		if browserURL(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
	var got []string
	app := func(urls []string) { got = append(got, urls...) }
	var first *windowHooks
	first.openURLs(app, slices.Concat(good[:2], bad, good[2:]))
	if !slices.Equal(got, good) {
		t.Errorf("first window got %q", got)
	}
	var other []string
	hooks := &windowHooks{WindowOptions: WindowOptions{OnOpenURLs: func(urls []string) { other = append(other, urls...) }}}
	if hooks.empty() {
		t.Fatal("the only hook was discarded")
	}
	hooks.openURLs(app, good[:2])
	if !slices.Equal(other, good[:2]) || !slices.Equal(got, good) {
		t.Errorf("other window got %q, app got %q", other, got)
	}
}

func TestBrowserRegistration(t *testing.T) {
	const exe = `C:\Users\A B\My Browser.exe`
	const caps = `Software\Clients\StartMenuInternet\com.example.browser\Capabilities`
	b := BrowserOptions{ID: "com.example.browser", Name: "My Browser", Description: "An example"}
	values := map[string]string{}
	for _, v := range b.registration(exe) {
		if v.key != registeredApps &&
			!strings.HasPrefix(v.key, `Software\Classes\com.example.browser.`) &&
			!strings.HasPrefix(v.key, `Software\Clients\StartMenuInternet\com.example.browser`) {
			t.Errorf("registration writes outside the browser's keys: %s", v.key)
		}
		values[v.key+"|"+v.name] = v.value
	}
	for key, want := range map[string]string{
		registeredApps + "|My Browser":                                  caps,
		caps + "|ApplicationName":                                       b.Name,
		caps + "|ApplicationDescription":                                b.Description,
		caps + `\URLAssociations|http`:                                  b.ID + ".URL",
		caps + `\URLAssociations|https`:                                 b.ID + ".URL",
		caps + `\FileAssociations|.htm`:                                 b.ID + ".HTML",
		caps + `\FileAssociations|.html`:                                b.ID + ".HTML",
		`Software\Classes\com.example.browser.URL|URL Protocol`:         "",
		`Software\Classes\com.example.browser.URL\shell\open\command|`:  `"` + exe + `" --open-url "%1"`,
		`Software\Classes\com.example.browser.HTML\shell\open\command|`: `"` + exe + `" --open-file "%1"`,
	} {
		if got, ok := values[key]; !ok || got != want {
			t.Errorf("%s = %q (present %t), want %q", key, got, ok, want)
		}
	}
}
