package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var exeExt = map[bool]string{true: ".exe", false: ""}[runtime.GOOS == "windows"]

// cliDir is where install.sh and install.ps1 put the helios CLI, so the app
// and those scripts install and update the same one.
func cliDir() string {
	if d := os.Getenv("HELIOS_INSTALL_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "helios")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}

// ensureCLI installs the helios CLI that ships with the app, unless the one
// installed is as new or newer, and returns the installed one's path. Hooks
// point at that path, and `helios update` keeps it current, so it lives
// where the CLI's own installers put it rather than inside the app.
func ensureCLI() (string, error) {
	target := filepath.Join(cliDir(), "helios"+exeExt)
	bundled := filepath.Join(exeDir(), "helios"+exeExt)
	if _, err := os.Stat(bundled); err != nil {
		// A development build has no CLI beside it: use the one installed.
		if _, err := os.Stat(target); err == nil {
			return target, nil
		}
		if p, err := exec.LookPath("helios"); err == nil {
			return p, nil
		}
		return "", errors.New("the helios CLI is missing; reinstall Helios")
	}
	have, err := cliVersion(target)
	if err == nil && !newer(mustVersion(bundled), have) {
		return target, nil
	}
	if err := install(bundled, target); err != nil {
		return "", fmt.Errorf("installing the helios CLI to %s: %w", target, err)
	}
	return target, nil
}

func mustVersion(exe string) string {
	v, _ := cliVersion(exe)
	return v
}

func cliVersion(exe string) (string, error) {
	out, err := command(exe, "-version").Output()
	return trimVersion(out), err
}

// newer reports whether version a is a later release than b. A development
// build is never replaced, and never replaces one.
func newer(a, b string) bool {
	pa, pb := parseVersion(a), parseVersion(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(v string) []int {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		p, _, _ = strings.Cut(p, "-")
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// install copies the CLI next to target, then renames it into place, so a
// running helios is never half-written. Windows can't overwrite a running
// .exe but can rename it, so the old one is moved aside first.
func install(from, target string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target+".new", b, 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		os.Remove(target + ".old")
		os.Rename(target, target+".old")
	}
	return os.Rename(target+".new", target)
}

// dashboard is the CLI's `helios dashboard`, which reads this computer's
// logs and adds up every number the page shows.
type dashboard struct {
	url  string
	cmd  *exec.Cmd
	life io.WriteCloser // the dashboard stops when this closes, or the app exits
}

func startDashboard(cli string) (*dashboard, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := portOf(ln.Addr())
	ln.Close()
	cmd := tied(cli, "dashboard", "-no-open", "-addr", "127.0.0.1:"+port)
	life, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tie(cmd.Process)
	d := &dashboard{url: "http://localhost:" + port, cmd: cmd, life: life}
	c := &http.Client{Timeout: time.Second}
	for range 100 {
		if res, err := c.Get(d.url + "/strings.json"); err == nil {
			res.Body.Close()
			return d, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	d.stop()
	return nil, errors.New("the helios dashboard did not start")
}

func (d *dashboard) stop() {
	d.life.Close() // on Unix, the shell around the dashboard then stops it
	if runtime.GOOS == "windows" {
		d.cmd.Process.Kill()
	}
	d.cmd.Wait()
}

// runCLI runs the CLI with args and returns what it printed. The CLI
// stops when the app does, even when the app is killed, and after two
// minutes.
func runCLI(cli string, args ...string) (string, error) {
	cmd := guarded(cli, args...)
	hideWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out // with no input, a question gets no answer instead of waiting
	life, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	defer life.Close()
	if err := cmd.Start(); err != nil {
		return "", err
	}
	tie(cmd.Process)
	timer := time.AfterFunc(2*time.Minute, func() { life.Close() })
	defer timer.Stop()
	err = cmd.Wait()
	return out.String(), err
}

// command is exec.Command without a console window flashing up on Windows.
func command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd
}
