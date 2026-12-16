package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// A window drawn by a Neutron core host: the small program in a Neutron
// "system" core that wraps the OS's own web view (WebView2 on Windows,
// WKWebView on macOS, WebKitGTK on Linux). The app speaks Neutron's core
// protocol to it directly (docs/protocol.md in neutron-core): each message
// is a 4-byte little-endian length and that many bytes of JSON, over the
// host's stdin and stdout. The page needs no bridge, since it talks to the
// app over HTTP like any page, so the app needs neither the neutron
// launcher nor a Node runtime core.
type window struct {
	engine string // such as "system 158.0.4370.45"
	done   chan struct{}

	cmd *exec.Cmd
	mu  sync.Mutex
	in  io.WriteCloser
	id  int // the last request's ID
	win int // the window's ID
}

type message struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Event  string          `json:"event,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// coreHost finds the core that ships with the app: a folder named core
// next to its executable (Helios.app/Contents/Resources/core on macOS),
// with Neutron's core.json naming the host program.
func coreHost() (path, version string, err error) {
	dir := filepath.Join(exeDir(), "core")
	if runtime.GOOS == "darwin" {
		dir = filepath.Join(exeDir(), "..", "Resources", "core")
	}
	b, err := os.ReadFile(filepath.Join(dir, "core.json"))
	if err != nil {
		return "", "", errNoCore
	}
	var info struct {
		Engine  string `json:"engine"`
		Version string `json:"version"`
		Host    string `json:"host"`
	}
	if err := json.Unmarshal(b, &info); err != nil || info.Host == "" {
		return "", "", fmt.Errorf("core.json: %v", err)
	}
	host := filepath.Join(dir, info.Host)
	if runtime.GOOS == "darwin" {
		// macOS names the app, its menu bar, and its Dock icon after the
		// bundle the running program is in, so the host runs from the
		// app's own Contents/MacOS rather than from core/.
		host = filepath.Join(exeDir(), info.Host)
	}
	return host, info.Engine + " " + info.Version, nil
}

// openWindow starts the core host and opens one window on url. Each time a
// page finishes loading in it, back says where the window should go
// instead, or "" to stay.
func openWindow(url, origin string, back func(loaded string) string) (*window, error) {
	host, engine, err := coreHost()
	if err != nil {
		return nil, err
	}
	profile := filepath.Join(dataDir(), "app", "webview")
	os.MkdirAll(profile, 0o700)
	cmd := exec.Command(host,
		"--neutron-particle=dev.helios.app",
		"--neutron-profile="+profile,
		"--neutron-name=Helios",
		"--neutron-allow-origin="+origin)
	// Not hideWindow: the host has no console to hide, and Windows would
	// apply its "start hidden" to the host's first window instead.
	cmd.Stderr = log.Writer()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tie(cmd.Process)
	w := &window{engine: engine, done: make(chan struct{}), cmd: cmd, in: in}
	r := bufio.NewReader(out)

	// The host says hello when it is ready for requests.
	hello := make(chan error, 1)
	go func() {
		m, err := read(r)
		if err == nil && m.Event != "core.hello" {
			err = fmt.Errorf("the core host said %q before hello", m.Event)
		}
		hello <- err
	}()
	select {
	case err = <-hello:
	case <-time.After(20 * time.Second):
		err = errors.New("the core host did not start")
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}

	created := make(chan json.RawMessage, 1)
	go w.serve(r, created, back)
	w.request("window.create", map[string]any{"url": url, "title": "Helios", "width": 1180, "height": 800})
	select {
	case res := <-created:
		var v struct {
			WindowID int `json:"windowId"`
		}
		json.Unmarshal(res, &v)
		w.mu.Lock()
		w.win = v.WindowID
		w.mu.Unlock()
	case <-w.done:
		return nil, errors.New("the core host closed")
	case <-time.After(20 * time.Second):
		w.close()
		return nil, errors.New("the core host opened no window")
	}
	w.setMenu()
	return w, nil
}

// serve reads the host's messages until it exits. The first response is
// window.create's; closing the window ends the app.
func (w *window) serve(r *bufio.Reader, created chan json.RawMessage, back func(string) string) {
	defer func() {
		w.cmd.Wait()
		close(w.done)
	}()
	for {
		m, err := read(r)
		if err != nil {
			return
		}
		switch {
		case m.Method != "":
			// The page uses HTTP, never the bridge, so any request is refused.
			w.send(map[string]any{"id": m.ID, "error": map[string]string{"code": "no_handler", "message": "no handler"}})
		case m.Event == "window.closed":
			w.request("app.quit", nil)
		case m.Event == "webview.loaded":
			var p struct {
				WindowID int    `json:"windowId"`
				URL      string `json:"url"`
			}
			json.Unmarshal(m.Params, &p)
			if to := back(p.URL); to != "" {
				w.request("webview.navigate", map[string]any{"windowId": p.WindowID, "url": to})
			}
		case m.Event == "menu.clicked":
		case m.ID != 0 && created != nil:
			if m.Error != nil {
				log.Printf("core host: %s: %s", m.Error.Code, m.Error.Message)
			}
			created <- m.Result
			created = nil
		}
	}
}

// setMenu gives macOS its usual menus, so Quit, Copy, and Paste have their
// keys. Elsewhere the window has no menu bar.
func (w *window) setMenu() {
	if runtime.GOOS != "darwin" {
		return
	}
	role := func(r string) map[string]string { return map[string]string{"role": r} }
	sep := map[string]string{"type": "separator"}
	w.request("menu.setApplicationMenu", map[string]any{"menu": []any{
		map[string]any{"label": "Helios", "submenu": []any{role("about"), sep, role("hide"), role("hideOthers"), role("unhide"), sep, role("quit")}},
		map[string]any{"label": "Edit", "submenu": []any{role("undo"), role("redo"), sep, role("cut"), role("copy"), role("paste"), role("selectAll")}},
		map[string]any{"label": "Window", "submenu": []any{role("minimize"), role("zoom"), role("close"), role("togglefullscreen")}},
	}})
}

func (w *window) focus() {
	w.mu.Lock()
	id := w.win
	w.mu.Unlock()
	w.request("window.focus", map[string]any{"windowId": id})
}

// close quits the host, and stops it if it doesn't go.
func (w *window) close() {
	w.request("app.quit", nil)
	w.in.Close() // the host also exits at the end of its input
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		w.cmd.Process.Kill()
	}
}

func (w *window) request(method string, params any) {
	if params == nil {
		params = map[string]any{}
	}
	w.mu.Lock()
	w.id++
	id := w.id
	w.mu.Unlock()
	w.send(map[string]any{"id": id, "method": method, "params": params})
}

func (w *window) send(v any) {
	b, _ := json.Marshal(v)
	frame := binary.LittleEndian.AppendUint32(nil, uint32(len(b)))
	w.mu.Lock()
	defer w.mu.Unlock()
	w.in.Write(append(frame, b...))
}

func read(r *bufio.Reader) (message, error) {
	var m message
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return m, err
	}
	if n > 16<<20 {
		return m, errors.New("frame too large")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}
