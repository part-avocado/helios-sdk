// Command helios-app is the Helios desktop app. It installs the helios CLI
// that came with it, runs that CLI's local dashboard as its data source, and
// shows it in a window drawn by the system's own web view through a Neutron
// core (https://neutronfoundation.org). Without a core it opens the same
// page in the default browser.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// version is set by the release build.
var version = "dev"

// appPort is where the app serves its page, so the page's saved choices
// (theme, language) keep the same origin from one start to the next.
const appPort = "7879"

func main() {
	browser := flag.Bool("browser", false, "open in the default browser instead of a window")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("helios-app", version)
		return
	}
	appDir := filepath.Join(dataDir(), "app")
	os.MkdirAll(appDir, 0o700)
	// A GUI app has no terminal, so its messages go to a log next to its data.
	if f, err := os.OpenFile(filepath.Join(appDir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}

	ln, err := net.Listen("tcp", "127.0.0.1:"+appPort)
	if err != nil {
		// Started again while running: bring the running one forward instead.
		if focusRunning() {
			return
		}
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			fail(err)
		}
	}
	origin := "http://localhost:" + portOf(ln.Addr())

	// An update that is ready goes in now, before anything opens, unless
	// it waits for the person.
	updates := newUpdater(appDir)
	if r := updates.ready(); r != nil && !updates.needsYou(r) && autoUpdateOn() {
		if err := updates.apply(r, true); err != nil {
			log.Printf("app update %s: %v", r.tag, err)
		} else {
			return // Windows' setup starts the new app; elsewhere apply doesn't return
		}
	}

	cli, err := ensureCLI()
	if err != nil {
		fail(err)
	}
	log.Printf("helios-app %s, CLI %s", version, cli)
	dash, err := startDashboard(cli)
	if err != nil {
		fail(err)
	}

	a := &app{cli: cli, port: portOf(ln.Addr()), dash: dash, appDir: appDir, updates: updates, focus: make(chan struct{}, 1), restart: make(chan struct{}, 1)}
	go a.watchJournal()
	go func() {
		// Once the window is up, so an old laptop draws it first.
		time.Sleep(5 * time.Second)
		a.repair(false)
		a.keepUpdated()
	}()
	go http.Serve(ln, a.handler())

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	url := origin + "/app.html"
	if !*browser {
		w, err := openWindow(url, origin, a.stay(url))
		if err == nil {
			a.window = w
			go func() {
				for range a.focus {
					w.focus()
				}
			}()
			restart := false
			select {
			case <-w.done:
			case <-quit:
				w.close()
			case <-a.restart:
				w.close()
				restart = true
			}
			a.finish(restart)
			return
		}
		log.Printf("no app window (%v); opening the browser", err)
	}
	a.engine = "browser"
	openBrowser(url)
	go func() {
		for range a.focus {
			openBrowser(url)
		}
	}()
	// In the browser, the app runs until its page has been closed for a while.
	restart := false
	select {
	case <-a.idle():
	case <-quit:
	case <-a.restart:
		restart = true
	}
	a.finish(restart)
}

// focusRunning asks an app already running on appPort to show itself, and
// reports whether one answered.
func focusRunning() bool {
	c := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequest("POST", "http://127.0.0.1:"+appPort+"/app/focus", nil)
	req.Header.Set("X-Helios-App", "1")
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusNoContent
}

func portOf(a net.Addr) string {
	_, port, _ := net.SplitHostPort(a.String())
	return port
}

// dataDir is where helios keeps its records, as the CLI decides it.
func dataDir() string {
	if d := os.Getenv("HELIOS_DATA_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "helios")
		}
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "helios")
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "helios")
	}
	return filepath.Join(home, ".local", "share", "helios")
}

// fail reports an error the app can't start past. It shows in a dialog
// where there is no terminal to read it in.
func fail(err error) {
	log.Print(err)
	showError("Helios could not start: " + err.Error())
	os.Exit(1)
}

var errNoCore = errors.New("no Neutron core next to the app")

// exeDir is the folder the app's executable is in.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe)
}

func trimVersion(out []byte) string {
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "helios ")
}
