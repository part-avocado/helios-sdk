package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/part-avocado/helios-sdk/web"
)

type app struct {
	cli, appDir string
	port        string // where the app serves its pages
	dash        *dashboard
	window      *window
	engine      string // what draws the window, for the About line
	updates     *updater
	focus       chan struct{}
	restart     chan struct{} // quits, and starts the app again

	mu      sync.Mutex
	clients map[chan []byte]bool
	last    []byte    // the latest live event, for a page that connects later
	empty   time.Time // since when no page has been connected
	signIn  *login    // the latest `helios login`, while it runs and after
	checked []check   // what the latest repair found and fixed

	fixing sync.Mutex // one repair at a time
}

// The site's stylesheet loads its fonts from Google. The app serves its own
// copies instead, so opening it contacts no one.
var fontImport = regexp.MustCompile(`(?m)^@import url\("https://fonts\.googleapis\.com[^"]*"\);\n?`)

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	own := http.FileServerFS(web.FS)
	target, _ := url.Parse(a.dash.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(res *http.Response) error {
		if res.Request.URL.Path != "/base.css" {
			return nil
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return err
		}
		b = fontImport.ReplaceAll(b, nil)
		res.Body = io.NopCloser(bytes.NewReader(b))
		res.ContentLength = int64(len(b))
		res.Header.Set("Content-Length", strconv.Itoa(len(b)))
		return nil
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/app.html", http.StatusFound)
			return
		}
		if page, ok := pages[r.URL.Path]; ok {
			a.page(w, page)
			return
		}
		// The app's own pages, and everything else from the CLI's dashboard:
		// its scripts, styles, strings, and the numbers at /api/dashboard.
		if _, err := fs.Stat(web.FS, strings.TrimPrefix(r.URL.Path, "/")); err == nil {
			w.Header().Set("Cache-Control", "no-cache")
			own.ServeHTTP(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /app/info", a.info)
	mux.HandleFunc("POST /app/setup", func(w http.ResponseWriter, r *http.Request) {
		path := addToPath(cliDir())
		out, err := runCLI(a.cli, "setup", "-yes")
		if err == nil {
			os.WriteFile(filepath.Join(a.appDir, "setup-done"), nil, 0o600)
			a.choose("tracking-off", false)
			go a.repair(true)
		}
		writeJSON(w, map[string]any{"ok": err == nil, "output": out, "path": path})
	})
	mux.HandleFunc("POST /app/focus", func(w http.ResponseWriter, r *http.Request) {
		select {
		case a.focus <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /app/live", a.live)
	a.actions(mux)
	return localOnly(mux)
}

// pages are the CLI's pages the app shows, by their path in the app.
var pages = map[string]string{
	"/app.html":       "dashboard.html",
	"/dashboard.html": "dashboard.html", // where the projects page's cards link
	"/projects.html":  "projects.html",
	"/settings.html":  "settings.html",
}

// page is one of the CLI's own pages with the app's parts added: its fonts
// and styles, links out that open in the browser (app-links.js), and on
// the dashboard, the line that shows what is happening now and the first
// start's setup. Settings keeps the site's layout with
// this computer's settings in it. So the app shows the same pages as
// `helios dashboard` and follows them as the CLI changes.
func (a *app) page(w http.ResponseWriter, name string) {
	res, err := http.Get(a.dash.url + "/" + name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	b, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK {
		http.Error(w, "the helios dashboard did not answer", http.StatusBadGateway)
		return
	}
	html := string(b)
	html = googleFonts.ReplaceAllString(html, "")
	edits := [][2]string{
		{`<html lang="en">`, `<html lang="en" data-app="` + runtime.GOOS + `">`},
		{`</head>`, "\t<link rel=\"stylesheet\" href=\"app.css\">\n\t<script src=\"app-links.js\"></script>\n</head>"},
	}
	switch name {
	case "dashboard.html":
		head, _ := fs.ReadFile(web.FS, "app-head.html")
		edits = append(edits,
			[2]string{`dashboard.js"></script>`, `dashboard.js app.js"></script>`},
			[2]string{`<div id="content">`, string(head) + "\n\t" + `<div id="content">`})
	case "settings.html":
		panes, _ := fs.ReadFile(web.FS, "app-settings.html")
		i, j := strings.Index(html, `<div class="settings">`), strings.Index(html, "</main>")
		if i < 0 || j < i {
			log.Printf("app page: the CLI's settings.html has no settings to replace")
		} else {
			html = html[:i] + string(panes) + html[j:]
		}
		edits = append(edits, [2]string{`settings.js"></script>`, `app-settings.js"></script>`})
	}
	for _, e := range edits {
		if !strings.Contains(html, e[0]) {
			log.Printf("app page: the CLI's %s has no %q; that part of the app is missing", name, e[0])
		}
		html = strings.Replace(html, e[0], e[1], 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, html)
}

var googleFonts = regexp.MustCompile(`(?m)^\s*<link[^>]*fonts\.(googleapis|gstatic)\.com[^>]*>\n?`)

// localOnly refuses requests whose Host is not this computer, so a web page
// that points its own name at 127.0.0.1 can't read your stats, and requests
// that change something without the app's header or a JSON body, which a
// page from another site can't send without asking first.
func localOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// The site's own scripts send JSON (the theme picker's POST /api/look),
		// which another site can't send here either without asking first.
		json := strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Helios-App") != "1" && !json {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (a *app) info(w http.ResponseWriter, r *http.Request) {
	cliV, _ := cliVersion(a.cli)
	engine := a.engine
	if a.window != nil {
		engine = a.window.engine
	}
	info := settings()
	info["version"] = version
	info["cli"] = a.cli
	info["cli_version"] = cliV
	info["engine"] = engine
	info["tracking"] = a.tracking()
	info["app_update"] = a.updateInfo()
	writeJSON(w, info)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// live streams what the hooks record as they record it (server-sent
// events), so the page shows work the moment it happens and reads the
// numbers again.
func (a *app) live(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	ch := make(chan []byte, 8)
	a.mu.Lock()
	if a.clients == nil {
		a.clients = map[chan []byte]bool{}
	}
	a.clients[ch] = true
	last := a.last
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.clients, ch)
		if len(a.clients) == 0 {
			a.empty = time.Now()
		}
		a.mu.Unlock()
	}()
	fmt.Fprint(w, "retry: 2000\n\n")
	if last != nil {
		fmt.Fprintf(w, "data: %s\n\n", last)
	}
	flusher.Flush()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case b := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", b)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-r.Context().Done():
			return
		}
		flusher.Flush()
	}
}

// watchJournal looks at the hook journal every two seconds, and tells the
// page about each new event. A look is one stat of one file.
func (a *app) watchJournal() {
	var name string
	var size int64
	for first := true; ; first = false {
		n := filepath.Join(dataDir(), "events-"+time.Now().UTC().Format("2006-01")+".jsonl")
		cur := int64(0)
		if st, err := os.Stat(n); err == nil {
			cur = st.Size()
		}
		if cur > 0 && (first || n != name || cur != size) {
			if ev := lastEvent(n, cur); ev != nil {
				if first {
					a.mu.Lock()
					a.last = ev // what was last happening, for the first page
					a.mu.Unlock()
				} else {
					a.broadcast(ev)
				}
			}
		}
		name, size = n, cur
		time.Sleep(2 * time.Second)
	}
}

// lastEvent reads the journal's last line as what the page shows: which
// tool, in which project, when.
func lastEvent(path string, size int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	from := max(0, size-8192)
	buf := make([]byte, size-from)
	if _, err := f.ReadAt(buf, from); err != nil && err != io.EOF {
		return nil
	}
	lines := bytes.Split(bytes.TrimSpace(buf), []byte("\n"))
	var ev struct {
		Time  time.Time `json:"t"`
		Tool  string    `json:"tool"`
		Event string    `json:"event"`
		Human bool      `json:"human"`
		Cwd   string    `json:"cwd"`
	}
	if json.Unmarshal(lines[len(lines)-1], &ev) != nil {
		return nil
	}
	project := ""
	if ev.Cwd != "" {
		project = filepath.Base(filepath.FromSlash(ev.Cwd))
	}
	b, _ := json.Marshal(map[string]any{"tool": ev.Tool, "event": ev.Event, "human": ev.Human, "project": project, "at": ev.Time.UnixMilli()})
	return b
}

func (a *app) broadcast(b []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = b
	for ch := range a.clients {
		select {
		case ch <- b:
		default:
		}
	}
}

// idle is closed once the page has been closed for two minutes, after it
// was first opened. In the browser that is how the app knows it is done.
func (a *app) idle() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		start := time.Now()
		for {
			time.Sleep(10 * time.Second)
			a.mu.Lock()
			gone := len(a.clients) == 0 && ((a.clients != nil && time.Since(a.empty) > 2*time.Minute) || (a.clients == nil && time.Since(start) > 5*time.Minute))
			a.mu.Unlock()
			if gone {
				close(done)
				return
			}
		}
	}()
	return done
}
