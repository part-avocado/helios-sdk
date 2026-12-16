package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the CLI does from a terminal, the app does from its Settings page.
// Each action runs the installed helios, so the app does exactly what the
// command does, and shows what it printed without the terminal's hints.

// actions are the commands the Settings page may run, by name. Each one's
// output is shown as it is, less its hints to run other commands.
var actions = map[string][]string{
	"sync":             {"sync"},
	"sync-force":       {"sync", "-force"},
	"auto-sync-on":     {"sync", "-auto", "on"},
	"auto-sync-off":    {"sync", "-auto", "off"},
	"update":           {"update"},
	"auto-update-on":   {"update", "-auto", "on"},
	"auto-update-off":  {"update", "-auto", "off"},
	"setup":            {"setup", "-yes"},
	"remove-hooks":     {"setup", "-remove-hooks", "-yes"},
	"calibrate":        {"calibrate"},
	"relay":            {"relay", "-verbose"},
	"uninstall":        {"uninstall", "-yes", "-keep-data"},
	"uninstall-delete": {"uninstall", "-yes"},
}

func (a *app) actions(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/checks", a.checks)
	mux.HandleFunc("POST /app/run", a.run)
	mux.HandleFunc("POST /app/login", a.startLogin)
	mux.HandleFunc("GET /app/login", a.loginState)
	mux.HandleFunc("DELETE /app/login", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if a.signIn != nil {
			a.signIn.cancel()
		}
		a.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /app/open", a.open)
}

// settings is what the Settings page shows without running anything: the
// files the CLI keeps its choices in. Changing them goes through the CLI.
func settings() map[string]any {
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dataDir(), name))
		return strings.TrimSpace(string(b))
	}
	missing := func(name string) bool {
		_, err := os.Stat(filepath.Join(dataDir(), name))
		return err != nil
	}
	s := map[string]any{
		"site":        read("server"),
		"auto_sync":   missing("auto-sync-off"),
		"auto_update": missing("auto-update-off"),
	}
	if st, err := os.Stat(filepath.Join(dataDir(), "last-sync")); err == nil {
		s["last_sync"] = st.ModTime().UnixMilli()
	}
	return s
}

// check is one line of `helios doctor`: what it checked, how it stands
// ("ok", "note", or "fix"), and what to do. Fix is the action that does
// it, when the app can.
type check struct {
	Name   string `json:"name"`
	Level  string `json:"level"`
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
	Fix    string `json:"fix,omitempty"`
	Fixed  bool   `json:"fixed,omitempty"` // the app fixed it by itself
}

var doctorLine = regexp.MustCompile(`^(ok|note|FIX)\s+([^:]+): (.*)$`)

// parseDoctor reads `helios doctor`: a line per check, with what to do
// indented under any that needs it.
func parseDoctor(out string) []check {
	var checks []check
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := doctorLine.FindStringSubmatch(line); m != nil {
			// Some details say what to run themselves: "no site set; run `helios login ...`".
			c := check{Name: m[2], Level: strings.ToLower(m[1]), Detail: plain(m[3])}
			if run := hintClause.FindString(m[3]); run != "" {
				c.Fix = fixFor(run)
			}
			checks = append(checks, c)
			continue
		}
		if strings.HasPrefix(line, "      ") && len(checks) > 0 {
			c := &checks[len(checks)-1]
			hint := strings.TrimSpace(line)
			if c.Fix == "" {
				c.Fix = fixFor(hint)
			}
			if c.Fix == "" {
				if p := plain(hint); p != "" {
					c.Hint = strings.TrimSpace(c.Hint + " " + p)
				}
			}
		}
	}
	return checks
}

var heliosCommand = regexp.MustCompile("`helios ([a-z-]+)([^`]*)`")

// fixFor is the action that does what a doctor hint says to run, if the
// app has one: "Run `helios setup amp`." is setup:amp.
func fixFor(hint string) string {
	m := heliosCommand.FindStringSubmatch(hint)
	if m == nil {
		return ""
	}
	args := strings.Fields(m[2])
	switch m[1] {
	case "setup":
		if len(args) == 2 && (args[0] == "-auto-sync" || args[0] == "-auto-update") && args[1] == "on" {
			return args[0][1:] + "-on"
		}
		if len(args) == 1 && toolName.MatchString(args[0]) {
			return "setup:" + args[0]
		}
		if len(args) == 0 {
			return "setup"
		}
	case "login":
		return "login"
	case "sync", "update":
		if len(args) == 0 {
			return m[1]
		}
	case "relay":
		if len(args) == 0 || args[0] == "-verbose" {
			return m[1]
		}
	}
	return ""
}

var toolName = regexp.MustCompile(`^[a-z0-9]{2,20}$`)

// hintClause is a clause that tells someone at a terminal what to type.
var hintClause = regexp.MustCompile("(?i)[;,.]?\\s*(?:then |or |and )?(?:run|see|copy|try)\\b[^;.`]*`[^`]*`[^;.]*\\.?")

// plain is CLI text without its hints to type commands, which the app
// shows as buttons instead.
func plain(s string) string {
	s = hintClause.ReplaceAllString(s, "")
	return strings.TrimRight(strings.TrimSpace(s), ";,")
}

func (a *app) checks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("ping") {
		// ping also checks, end to end, that time recorded here reaches the site.
		out, _ := runCLI(a.cli, "ping")
		writeJSON(w, map[string]any{"checks": parseDoctor(out)})
		return
	}
	writeJSON(w, map[string]any{"checks": a.repair(q.Has("again"))})
}

// repair checks this computer as `helios doctor` does, and fixes by itself
// every problem it safely can: hooks and plugins, the PATH, a stale helios,
// a failed or late sync. It asks for nothing and removes nothing; a fix
// that needs the person, such as connecting a site, stays a button. It
// runs at launch, after an update, and when the person checks again, one
// at a time, and only once tracking is set up here.
//
// With again unset, a repair that ran while this one waited answers for it.
func (a *app) repair(again bool) []check {
	a.fixing.Lock()
	defer a.fixing.Unlock()
	a.mu.Lock()
	last := a.checked
	a.mu.Unlock()
	if last != nil && !again {
		return last
	}
	tracking := a.tracking()
	if tracking {
		addToPath(cliDir())
	}
	out, _ := runCLI(a.cli, "doctor") // exits 1 when something needs fixing
	checks := parseDoctor(out)
	ran := map[string]bool{}
	for _, c := range checks {
		if !tracking || c.Level == "ok" || ran[c.Fix] || !a.safe(c.Fix) {
			continue
		}
		ran[c.Fix] = true
		args, _ := argsFor(c.Fix)
		if _, err := runCLI(a.cli, args...); err != nil {
			log.Printf("fixing %s with helios %s: %v", c.Name, strings.Join(args, " "), err)
		}
	}
	if len(ran) > 0 {
		was := map[string]bool{}
		for _, c := range checks {
			if c.Level != "ok" && ran[c.Fix] {
				was[c.Name] = true
			}
		}
		out, _ = runCLI(a.cli, "doctor")
		checks = parseDoctor(out)
		for i, c := range checks {
			checks[i].Fixed = c.Level == "ok" && was[c.Name]
		}
	}
	checks = append(checks, a.updateCheck()...)
	a.mu.Lock()
	a.checked = checks
	a.mu.Unlock()
	return checks
}

// safe reports whether the app may make a fix without asking: nothing that
// needs the person, and nothing they turned off themselves.
func (a *app) safe(fix string) bool {
	s := settings()
	switch {
	case fix == "", fix == "login":
		return false
	case fix == "auto-sync-on" || fix == "auto-update-on":
		return !a.chose(strings.TrimSuffix(fix, "-on") + "-off")
	case fix == "update":
		return s["auto_update"] == true
	case fix == "sync" || fix == "relay":
		return s["auto_sync"] == true
	}
	_, ok := argsFor(fix)
	return ok
}

// chose reports whether the person made a choice in the app that repairs
// must keep, such as turning auto-sync off or stopping tracking.
func (a *app) chose(name string) bool {
	_, err := os.Stat(filepath.Join(a.appDir, "chose-"+name))
	return err == nil
}

func (a *app) choose(name string, on bool) {
	if on {
		os.WriteFile(filepath.Join(a.appDir, "chose-"+name), nil, 0o600)
	} else {
		os.Remove(filepath.Join(a.appDir, "chose-"+name))
	}
}

// tracking reports whether tracking is set up here: setup ran, or hooks
// have written anything, and the person hasn't stopped it since.
func (a *app) tracking() bool {
	if a.chose("tracking-off") {
		return false
	}
	_, err := os.Stat(filepath.Join(a.appDir, "setup-done"))
	journal, _ := filepath.Glob(filepath.Join(dataDir(), "events-*.jsonl"))
	return err == nil || len(journal) > 0
}

// argsFor is what helios runs for an action: one of actions, or setup for
// one tool ("setup:amp").
func argsFor(action string) ([]string, bool) {
	if args, ok := actions[action]; ok {
		return args, true
	}
	if tool, ok := strings.CutPrefix(action, "setup:"); ok && toolName.MatchString(tool) {
		return []string{"setup", "-yes", tool}, true
	}
	return nil, false
}

// run does one of the actions, or setup for one tool ("setup:amp"), an
// export to a file, or a problem report.
func (a *app) run(w http.ResponseWriter, r *http.Request) {
	var body struct{ Action, Message string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if body.Action == "app-update" {
		writeJSON(w, a.installUpdate())
		return
	}
	args, ok := argsFor(body.Action)
	var file string
	switch {
	case ok:
	case body.Action == "report" && strings.TrimSpace(body.Message) != "":
		args = []string{"report", "-m", body.Message}
	case body.Action == "export":
		file = exportFile()
		args = []string{"export", "-o", file}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	out, err := runCLI(a.cli, args...)
	text := summary(out)
	if args[0] == "update" && err == nil {
		// What it installed comes first; the setup it runs after, below.
		text, _, _ = strings.Cut(strings.TrimSpace(out), "\n")
		text = strings.TrimSuffix(text, " ("+a.cli+")")
	}
	if args[0] == "update" && len(args) == 1 {
		// Update updates the app too.
		if r, uerr := a.updates.check(true); uerr != nil {
			log.Printf("app update: %v", uerr)
			text += " · App update failed"
		} else if r != nil {
			text += " · App " + r.tag + " ready"
		}
	}
	res := map[string]any{"ok": err == nil, "output": strings.TrimSpace(out), "text": text}
	if file != "" && err == nil {
		res["file"] = file
	}
	if err == nil {
		switch body.Action {
		case "auto-sync-on", "auto-sync-off", "auto-update-on", "auto-update-off":
			name := strings.TrimSuffix(strings.TrimSuffix(body.Action, "-on"), "-off")
			a.choose(name+"-off", strings.HasSuffix(body.Action, "-off"))
		case "remove-hooks", "uninstall", "uninstall-delete":
			// Stopped on purpose: repairs must not put the hooks back.
			a.choose("tracking-off", true)
			os.Remove(filepath.Join(a.appDir, "setup-done"))
		case "update":
			go a.repair(true) // the new helios may find, and fix, more
		}
		if strings.HasPrefix(body.Action, "setup") {
			os.WriteFile(filepath.Join(a.appDir, "setup-done"), nil, 0o600)
			a.choose("tracking-off", false)
		}
	}
	writeJSON(w, res)
}

// summary is what the page says a command did: its last line that says
// something, without hints, links (such as sync's "Dashboard: URL"), and
// the "helios: " errors start with.
func summary(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if linkLine.MatchString(lines[i]) {
			continue
		}
		if s := plain(strings.TrimPrefix(strings.TrimSpace(lines[i]), "helios: ")); s != "" {
			return s
		}
	}
	return ""
}

var linkLine = regexp.MustCompile(`^\s*[\w ]+: https?://\S+\s*$`)

// exportFile is a new file in Downloads for a signed report.
func exportFile() string {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = home
	}
	name := filepath.Join(dir, "helios-stats.json")
	for i := 2; ; i++ {
		if _, err := os.Stat(name); err != nil {
			return name
		}
		name = filepath.Join(dir, "helios-stats-"+strconv.Itoa(i)+".json")
	}
}

// login is a `helios login` running: it shows a code to enter on the site
// and waits until someone allows this computer there.
type login struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	state  string // "waiting", "done", or "failed"
	code   string
	url    string
	text   string
}

var codeLine = regexp.MustCompile(`^\s{4}(\S+)\s*$`)

func (a *app) startLogin(w http.ResponseWriter, r *http.Request) {
	var body struct{ Server string }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body)
	server := strings.TrimSpace(body.Server)
	if server != "" && !strings.Contains(server, "://") {
		server = "https://" + server
	}
	a.mu.Lock()
	if a.signIn != nil {
		a.signIn.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	l := &login{cancel: cancel, state: "waiting"}
	a.signIn = l
	a.mu.Unlock()

	args := []string{"login"}
	if server != "" {
		args = append(args, "-server", server)
	}
	cmd := exec.CommandContext(ctx, a.cli, args...)
	hideWindow(cmd)
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		cancel()
		l.state, l.text = "failed", err.Error()
		writeJSON(w, l.view())
		return
	}
	// The CLI prints the page to open, then the code, each on a line of
	// its own, and opens the page itself.
	ready := make(chan struct{})
	go func() {
		defer cancel()
		var all []string
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			all = append(all, line)
			if m := codeLine.FindStringSubmatch(line); m != nil {
				l.mu.Lock()
				if strings.Contains(m[1], "://") {
					l.url = m[1]
				} else if l.code == "" {
					l.code = m[1]
					close(ready)
				}
				l.mu.Unlock()
			}
		}
		err := cmd.Wait()
		l.mu.Lock()
		if l.code == "" {
			close(ready)
		}
		l.state = map[bool]string{true: "done", false: "failed"}[err == nil]
		l.text = summary(strings.Join(all, "\n"))
		if err == nil {
			for _, s := range all {
				if strings.HasPrefix(s, "Connected to ") {
					l.text = strings.TrimSuffix(s, ".")
				}
			}
		}
		l.mu.Unlock()
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
	}
	writeJSON(w, l.view())
}

func (l *login) view() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return map[string]any{"state": l.state, "code": l.code, "url": l.url, "text": l.text}
}

func (a *app) loginState(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	l := a.signIn
	a.mu.Unlock()
	if l == nil {
		writeJSON(w, map[string]any{"state": ""})
		return
	}
	writeJSON(w, l.view())
}

// open shows a link from the app's pages in the default browser: a web
// page, one of the app's own pages, or for a page of the site's own, that
// page on the connected site. Only web addresses: a page can't use the app
// to start other programs. Only the app's pages can ask (localOnly).
func (a *app) open(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL string }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body)
	target, away := a.outside(body.URL)
	if !away {
		target = body.URL
	}
	if target == "" {
		http.Error(w, "nothing to open", http.StatusForbidden)
		return
	}
	openBrowser(target)
	w.WriteHeader(http.StatusNoContent)
}

// stay keeps the window on the app's pages, whatever a page does: when one
// somewhere else loads in it, the app opens that in the default browser,
// as open would, and takes the window back to the last of its own pages,
// or home.
func (a *app) stay(home string) func(loaded string) string {
	last := home
	return func(loaded string) string {
		open, away := a.outside(loaded)
		if !away {
			last = loaded
			return ""
		}
		log.Printf("the window left for %q; back to %s", loaded, last)
		if open != "" {
			openBrowser(open)
		}
		return last
	}
}

// outside reports whether an address is somewhere other than the app's own
// pages, and if so, what to show in the default browser instead: a web page
// as it is, and a page the app doesn't show from the site the CLI serves
// (such as docs.html or /review/) on the connected site, or nothing.
func (a *app) outside(addr string) (open string, away bool) {
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", true
	}
	_, port, _ := net.SplitHostPort(u.Host)
	if host := u.Hostname(); u.Scheme != "http" || port != a.port || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
		return u.String(), true
	}
	if _, ok := pages[u.Path]; ok || u.Path == "/" {
		return "", false
	}
	site, err := url.Parse(settings()["site"].(string))
	if err != nil || (site.Scheme != "http" && site.Scheme != "https") || site.Host == "" {
		return "", true
	}
	return site.ResolveReference(&url.URL{Path: u.Path, RawQuery: u.RawQuery, Fragment: u.Fragment}).String(), true
}
