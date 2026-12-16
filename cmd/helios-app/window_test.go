package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for a Neutron core host, as
// docs/protocol.md in neutron-core describes one: it says hello, opens a
// window on window.create, reports a page that left the app loading in it, closes it at once as a person would, and exits
// on app.quit. It writes each request it gets to HELIOS_FAKE_HOST_LOG.
func TestMain(m *testing.M) {
	if log := os.Getenv("HELIOS_FAKE_HOST_LOG"); log != "" {
		fakeHost(log)
		return
	}
	os.Exit(m.Run())
}

func fakeHost(log string) {
	in := bufio.NewReader(os.Stdin)
	out := os.Stdout
	send := func(v any) {
		b, _ := json.Marshal(v)
		out.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(b))))
		out.Write(b)
	}
	f, _ := os.Create(log)
	defer f.Close()
	f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
	send(map[string]any{"event": "core.hello", "params": map[string]any{"protocol": 1, "engine": "system", "capabilities": []string{"window"}}})
	for {
		m, err := read(in)
		if err != nil {
			return
		}
		params, _ := json.Marshal(json.RawMessage(m.Params))
		f.WriteString(m.Method + " " + string(params) + "\n")
		switch m.Method {
		case "window.create":
			send(map[string]any{"id": m.ID, "result": map[string]any{"windowId": 7}})
			send(map[string]any{"event": "webview.loaded", "params": map[string]any{"windowId": 7, "url": "https://github.com/part-avocado/helios"}})
			send(map[string]any{"event": "window.closed", "params": map[string]any{"windowId": 7}})
		case "app.quit":
			send(map[string]any{"id": m.ID, "result": map[string]any{}})
			return
		default:
			send(map[string]any{"id": m.ID, "result": map[string]any{}})
		}
	}
}

func TestWindowSpeaksCoreProtocol(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("the stand-in core sits next to the test binary on Linux")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(filepath.Dir(exe), "core")
	if err := os.MkdirAll(core, 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(core)
	os.WriteFile(filepath.Join(core, "core.json"), []byte(`{"engine":"system","version":"1.2.3","host":"fake-host"}`), 0o644)
	if err := os.Symlink(exe, filepath.Join(core, "fake-host")); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "host.log")
	t.Setenv("HELIOS_FAKE_HOST_LOG", log)
	t.Setenv("HELIOS_DATA_DIR", t.TempDir())

	w, err := openWindow("http://localhost:7879/app.html", "http://localhost:7879", func(loaded string) string {
		if loaded == "https://github.com/part-avocado/helios" {
			return "http://localhost:7879/app.html"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.engine != "system 1.2.3" {
		t.Errorf("engine = %q", w.engine)
	}
	select {
	case <-w.done: // closing the window quit the host, and so the app
	case <-time.After(5 * time.Second):
		t.Fatal("closing the window did not end the app")
	}
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 3 {
		t.Fatalf("host log:\n%s", b)
	}
	if !strings.Contains(lines[0], "--neutron-allow-origin=http://localhost:7879") || !strings.Contains(lines[0], "--neutron-profile=") {
		t.Errorf("host args = %s", lines[0])
	}
	if !strings.HasPrefix(lines[1], `window.create {"height":800,"title":"Helios","url":"http://localhost:7879/app.html","width":1180}`) {
		t.Errorf("first request = %s", lines[1])
	}
	if !strings.Contains(string(b), `webview.navigate {"url":"http://localhost:7879/app.html","windowId":7}`) {
		t.Errorf("a page that left was not sent back:\n%s", b)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "app.quit") {
		t.Errorf("last request = %s, want app.quit", lines[len(lines)-1])
	}
}
