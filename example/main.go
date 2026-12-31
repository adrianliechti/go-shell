// Command example showcases the go-shell window: JavaScript dialogs, file
// pickers, uploads, downloads, external links, zoom and the authenticated
// loopback server. With -tray it also puts an icon in the menu bar or
// notification area whose popover opens windows and quits the app; -hidden
// starts with only that icon.
//
//	go run ./example [-tray] [-hidden]
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

func main() {
	withTray := flag.Bool("tray", false, "add a menu bar / notification area icon")
	hidden := flag.Bool("hidden", false, "start with only the tray icon (implies -tray)")
	flag.Parse()

	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Query().Get("tray") != "" {
			io.WriteString(w, trayPage)
			return
		}
		io.WriteString(w, page)
	})

	// The tray popover's buttons.
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		if err := shell.ShowWindow(nil); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		shell.Quit()
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/time", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"time": time.Now().Format(time.RFC3339)})
	})

	// Served with Content-Disposition — the shell turns this navigation into
	// a download to ~/Downloads.
	mux.HandleFunc("GET /download.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="example.csv"`)
		fmt.Fprintf(w, "id,name\n1,go-shell\n2,example\n")
	})

	mux.HandleFunc("POST /api/upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var files []map[string]any

		for _, headers := range r.MultipartForm.File {
			for _, header := range headers {
				files = append(files, map[string]any{"name": header.Filename, "size": header.Size})
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(files)
	})

	// Opens another window of the example; the page reads the params from its URL.
	mux.HandleFunc("POST /api/window", func(w http.ResponseWriter, r *http.Request) {
		_, err := shell.NewWindow(shell.WindowOptions{
			Params: map[string]string{"opened": time.Now().Format(time.TimeOnly)},
		})
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, errors.ErrUnsupported) {
				status = http.StatusNotImplemented
			}
			http.Error(w, err.Error(), status)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/folder", func(w http.ResponseWriter, r *http.Request) {
		path, err := shell.PickFolder("Choose a folder")

		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"path": path})
	})

	var tray *shell.TrayOptions
	if *withTray || *hidden {
		tray = &shell.TrayOptions{
			Icon:   trayIcon(),
			Params: map[string]string{"tray": "1"},
			Width:  300,
			Height: 220,
		}
	}

	// Match the page's light-dark() background during startup.
	background := "#f5f5f7"
	if shell.DarkMode() {
		background = "#1c1c1e"
	}
	err := shell.Run(shell.Options{
		Title:           "Shell Example",
		Handler:         mux,
		BackgroundColor: background,

		Tray:   tray,
		Hidden: *hidden,

		Width:  860,
		Height: 680,

		MinWidth:  480,
		MinHeight: 360,

		FileMenu: []shell.MenuItem{
			{Title: "New Window", Command: "new-window", Symbol: "macwindow.badge.plus", Key: "n", Shift: true},
		},

		Debug: os.Getenv("SHELL_DEBUG") != "",
	})

	if err != nil {
		log.Fatal(err)
	}

	// Run returns when the last window closes, or with a tray when the app
	// quits — cleanup (closing connections, flushing state, ...) belongs here.
	log.Println("shutting down")
}

// trayIcon draws a ring as a 36x36 PNG. Only its alpha matters on macOS,
// which tints it to match the menu bar.
func trayIcon() []byte {
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			d := math.Hypot(float64(x)+.5-size/2, float64(y)+.5-size/2)
			// Antialiased ring between radius 9 and 14.
			a := math.Min(math.Max(14.5-d, 0), 1) * math.Min(math.Max(d-8.5, 0), 1)
			img.SetNRGBA(x, y, color.NRGBA{R: 0x63, G: 0x66, B: 0xf1, A: uint8(a * 255)})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// trayPage is the popover: its background stays transparent so the
// platform's menu material shows through.
const trayPage = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  :root { color-scheme: light dark; }
  html, body { background: transparent; }
  body { margin: 0; padding: 14px; font: 13px/1.4 -apple-system, "Segoe UI", sans-serif; }
  h1 { font-size: 13px; margin: 0 0 8px; }
  button {
    display: block; width: 100%; text-align: left; font: inherit; padding: 5px 8px;
    border: none; border-radius: 6px; background: none; color: inherit; cursor: default;
  }
  button:hover { background: #6366f1; color: #fff; }
  hr { border: none; border-top: 1px solid light-dark(rgba(0,0,0,.1), rgba(255,255,255,.12)); margin: 6px 0; }
  output { display: block; opacity: .6; font-size: 12px; margin-bottom: 8px; }
</style>
</head>
<body>
<h1>go-shell example</h1>
<output id="shown"></output>
<button onclick="post('/api/show')">Show Window</button>
<button onclick="post('/api/window')">New Window</button>
<hr>
<button onclick="post('/api/quit')">Quit</button>
<script>
  // The page stays loaded while the popover is hidden.
  let opened = 0;
  const update = () => {
    if (document.visibilityState !== 'visible') return;
    opened++;
    shown.value = 'shown ' + opened + 'x, last at ' + new Date().toLocaleTimeString();
  };
  document.addEventListener('visibilitychange', update);
  update();

  async function post(path) {
    const response = await fetch(path, { method: 'POST' });
    if (!response.ok) shown.value = await response.text();
  }
</script>
</body>
</html>
`

const page = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>Shell Example</title>
<style>
  :root { color-scheme: light dark; }
  body {
    margin: 0; padding: 2rem; font: 15px/1.5 -apple-system, "Segoe UI", sans-serif;
    background: light-dark(#f5f5f7, #1c1c1e); color: light-dark(#1c1c1e, #f5f5f7);
  }
  h1 { font-size: 1.4rem; }
  p.hint { opacity: .65; margin-top: -.5rem; }
  section {
    background: light-dark(#fff, #2c2c2e); border-radius: 12px;
    padding: 1rem 1.25rem; margin: 1rem 0; box-shadow: 0 1px 3px rgba(0,0,0,.12);
  }
  section h2 { font-size: 1rem; margin: 0 0 .5rem; }
  button, input[type=file]::file-selector-button {
    font: inherit; padding: .35rem .9rem; margin: 0 .5rem .25rem 0;
    border: none; border-radius: 8px; background: #6366f1; color: #fff; cursor: pointer;
  }
  button:hover, input[type=file]::file-selector-button:hover { background: #4f46e5; }
  output { display: block; margin-top: .5rem; opacity: .8; font-size: .9rem; white-space: pre-wrap; }
  a { color: #6366f1; }
</style>
</head>
<body>
<h1>go-shell example</h1>
<p class="hint">A plain web app in a native window — served on an authenticated loopback port. Try Cmd/Ctrl+R to reload and Cmd +/− to zoom.</p>

<section>
  <h2>JavaScript dialogs</h2>
  <button onclick="alert('Hello from a native alert.')">alert()</button>
  <button onclick="dialogOut.value = 'confirm: ' + confirm('Proceed with the example?')">confirm()</button>
  <button onclick="dialogOut.value = 'prompt: ' + prompt('Name this window', 'Shell Example')">prompt()</button>
  <output id="dialogOut"></output>
</section>

<section>
  <h2>File picker &amp; upload</h2>
  <input type="file" id="files" multiple>
  <output id="uploadOut"></output>
</section>

<section>
  <h2>Native folder picker</h2>
  <button onclick="pickFolder()">shell.PickFolder()</button>
  <output id="folderOut">The backend opens the dialog and receives the path.</output>
</section>

<section id="windowsDemo" hidden>
  <h2>Windows</h2>
  <button onclick="newWindow()">shell.NewWindow</button>
  <output id="windowOut"></output>
</section>

<section>
  <h2>Downloads</h2>
  <button onclick="location.href='/download.csv'">Server download (Content-Disposition)</button>
  <button onclick="blobDownload()">Client download (blob + download attribute)</button>
  <output>Files land in your Downloads folder.</output>
</section>

<section>
  <h2>Server &amp; links</h2>
  <button onclick="fetchTime()">Fetch /api/time</button>
  <a href="https://github.com/adrianliechti/go-shell" target="_blank">Open GitHub in the default browser</a>
  <output id="timeOut"></output>
</section>

<script>
  files.addEventListener('change', async () => {
    const body = new FormData();
    for (const file of files.files) body.append('files', file);
    const response = await fetch('/api/upload', { method: 'POST', body });
    uploadOut.value = 'server received: ' + JSON.stringify(await response.json());
  });

  function blobDownload() {
    const blob = new Blob(['generated on ' + new Date().toISOString() + '\n'], { type: 'text/plain' });
    const anchor = document.createElement('a');
    anchor.href = URL.createObjectURL(blob);
    anchor.download = 'example.txt';
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
  }

  async function pickFolder() {
    const response = await fetch('/api/folder', { method: 'POST' });
    const result = await response.json();
    folderOut.value = result.path ? 'picked: ' + result.path : 'cancelled';
  }

  if (window.shell) {
    windowsDemo.hidden = false;
    const opened = new URLSearchParams(location.search).get('opened');
    const menu = window.shell.platform === 'macos' ? 'File › New Window (Shift+Cmd+N) works too.' : '';
    windowOut.value = opened ? 'opened at ' + opened + ' by another window' : menu;
    window.addEventListener('shell:command', (event) => {
      if (event.detail === 'new-window') newWindow();
    });
  }

  async function newWindow() {
    const response = await fetch('/api/window', { method: 'POST' });
    if (!response.ok) windowOut.value = await response.text();
  }

  async function fetchTime() {
    const response = await fetch('/api/time');
    timeOut.value = JSON.stringify(await response.json());
  }
</script>
</body>
</html>
`
