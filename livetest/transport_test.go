//go:build windows || (darwin && shell_live)

package livetest

import (
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

func TestBrowserUploadAndWebSocket(t *testing.T) {
	runTestApp(t, "transport")
}

// Use the browser's own cookie store, Origin headers and WebSocket client.
func transportApp() error {
	result := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, transportPage)
	})
	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		fmt.Fprint(w, header.Filename, ":")
		io.Copy(w, file)
	})
	mux.HandleFunc("GET /socket", sendGreeting)
	mux.HandleFunc("GET /result", func(w http.ResponseWriter, r *http.Request) {
		result <- r.URL.Query().Get("value")
		shell.Quit()
	})
	if err := shell.Run(shell.Options{
		Title: "go-shell transport test", Width: 360, Height: 200,
		BackgroundColor: "#123456", Handler: mux,
	}); err != nil {
		return err
	}
	select {
	case got := <-result:
		if got != "file.txt:upload ok" {
			return fmt.Errorf("browser reported %q", got)
		}
		return nil
	default:
		return errors.New("app closed before the browser reported a result")
	}
}

// Just the RFC 6455 opening handshake and one text frame for the browser.
func sendGreeting(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" || r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "invalid handshake", http.StatusBadRequest)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	accept := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		base64.StdEncoding.EncodeToString(accept[:]))
	rw.WriteString("\x81\x02ok")
	rw.Flush()
	rw.ReadByte() // keep the connection open until the browser closes it
}

const transportPage = `<!doctype html><style>html{background:#123456}</style><script>
async function test() {
 if (location.search || document.cookie.includes('shell_session_')) throw Error('exposed session');
 const data = new FormData();
 data.append('file', new Blob(['upload']), 'file.txt');
 const response = await fetch('/upload', {method: 'POST', body: data});
 if (!response.ok) throw Error('upload failed ' + response.status);
 const greeting = await new Promise((resolve, reject) => {
  const socket = new WebSocket('ws://' + location.host + '/socket');
  socket.onmessage = e => { resolve(e.data); socket.close(); };
  socket.onerror = () => reject(Error('WebSocket failed'));
 });
 return await response.text() + ' ' + greeting;
}
test().catch(String).then(value => fetch('/result?' + new URLSearchParams({value})));
</script>`
